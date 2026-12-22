package orchestration

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Phase string

const (
	PhasePending Phase = "pending"
	PhaseSpec    Phase = "spec"
	PhaseDo      Phase = "do"
	PhaseVerify  Phase = "verify"
	PhaseMerge   Phase = "merge"
	PhaseDone    Phase = "done"
)

type ThreadState string

const (
	ThreadStarting  ThreadState = "starting"
	ThreadStarted   ThreadState = "started"
	ThreadRunning   ThreadState = "running"
	ThreadCompleted ThreadState = "completed"
	ThreadFailed    ThreadState = "failed"
	ThreadCancelled ThreadState = "cancelled"
	ThreadUncertain ThreadState = "uncertain"
	ThreadUnknown   ThreadState = "unknown"
)

type MergeStatus string

const (
	MergeNotRequested MergeStatus = "not-requested"
	MergePending      MergeStatus = "pending"
	MergeMerging      MergeStatus = "merging"
	MergeMerged       MergeStatus = "merged"
	MergeConflict     MergeStatus = "conflict"
	MergeFailed       MergeStatus = "failed"
	MergeUncertain    MergeStatus = "uncertain"
	MergeNoMerge      MergeStatus = "no-merge"
)

type ThreadRecord struct {
	Role       Role        `json:"role"`
	ThreadID   string      `json:"threadId,omitempty"`
	State      ThreadState `json:"state"`
	Detail     string      `json:"detail,omitempty"`
	OutputPath string      `json:"outputPath,omitempty"`
	ExitCode   *int        `json:"exitCode,omitempty"`
	StartedAt  time.Time   `json:"startedAt,omitempty"`
	UpdatedAt  time.Time   `json:"updatedAt,omitempty"`
}

type Evidence struct {
	Kind       string    `json:"kind"`
	Role       Role      `json:"role,omitempty"`
	Summary    string    `json:"summary"`
	Commit     string    `json:"commit,omitempty"`
	Accepted   bool      `json:"accepted"`
	RecordedAt time.Time `json:"recordedAt,omitempty"`
}

type MergeState struct {
	Status         MergeStatus `json:"status"`
	Commit         string      `json:"commit,omitempty"`
	MergeCommit    string      `json:"mergeCommit,omitempty"`
	MainHeadBefore string      `json:"mainHeadBefore,omitempty"`
	MainHeadAfter  string      `json:"mainHeadAfter,omitempty"`
	Detail         string      `json:"detail,omitempty"`
	UpdatedAt      time.Time   `json:"updatedAt,omitempty"`
}

// Run is the durable orchestration record. It deliberately contains only
// task identity, role snapshot, thread identifiers, phase, accepted evidence
// and merge state; prompts and full transcripts stay out of this file.
type Run struct {
	Version       int                   `json:"version"`
	ID            string                `json:"id"`
	NotePath      string                `json:"notePath"`
	BoardPath     string                `json:"boardPath"`
	Repository    string                `json:"repository,omitempty"`
	Worktree      string                `json:"worktree,omitempty"`
	Branch        string                `json:"branch,omitempty"`
	Commit        string                `json:"commit,omitempty"`
	BaseCommit    string                `json:"baseCommit,omitempty"`
	Phase         Phase                 `json:"phase"`
	Roles         map[Role]ResolvedRole `json:"roles"`
	Threads       map[Role]ThreadRecord `json:"threads,omitempty"`
	Evidence      []Evidence            `json:"evidence,omitempty"`
	Merge         MergeState            `json:"merge"`
	NoMerge       bool                  `json:"noMerge,omitempty"`
	NoMergeReason string                `json:"noMergeReason,omitempty"`
	CreatedAt     time.Time             `json:"createdAt"`
	UpdatedAt     time.Time             `json:"updatedAt"`
}

var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func DefaultRunsDir(sessionRoot string) string {
	return filepath.Join(sessionRoot, "orchestration", "runs")
}

// Store owns private JSON run records in one directory.
type Store struct {
	Dir string
}

func NewStore(dir string) *Store { return &Store{Dir: dir} }

func validPhase(phase Phase) bool {
	switch phase {
	case PhasePending, PhaseSpec, PhaseDo, PhaseVerify, PhaseMerge, PhaseDone:
		return true
	}
	return false
}

func validThreadState(state ThreadState) bool {
	switch state {
	case ThreadStarting, ThreadStarted, ThreadRunning, ThreadCompleted, ThreadFailed, ThreadCancelled, ThreadUncertain, ThreadUnknown:
		return true
	}
	return false
}

func validMergeStatus(status MergeStatus) bool {
	switch status {
	case MergeNotRequested, MergePending, MergeMerging, MergeMerged, MergeConflict, MergeFailed, MergeUncertain, MergeNoMerge:
		return true
	}
	return false
}

func validSource(source string) bool {
	switch source {
	case SourceRunOverride, SourceCard, SourceConfig, SourceDefault:
		return true
	}
	return false
}

func validateRun(run *Run) error {
	if run == nil {
		return errors.New("run is required")
	}
	if !runIDPattern.MatchString(run.ID) {
		return fmt.Errorf("invalid run id %q; use letters, digits, dots, underscores or hyphens", run.ID)
	}
	if strings.TrimSpace(run.NotePath) == "" {
		return errors.New("run notePath is required")
	}
	if strings.TrimSpace(run.BoardPath) == "" {
		return errors.New("run boardPath is required")
	}
	if run.Commit != "" && !hexCommitPattern.MatchString(run.Commit) {
		return fmt.Errorf("run commit %q must be a hexadecimal commit id", run.Commit)
	}
	if !validPhase(run.Phase) {
		return fmt.Errorf("invalid run phase %q", run.Phase)
	}
	if len(run.Roles) == 0 {
		return errors.New("run requires a role configuration snapshot")
	}
	for role, resolved := range run.Roles {
		if _, allowed := roleKey(string(role)); !allowed {
			return fmt.Errorf("run snapshot has unknown role %q", role)
		}
		if err := resolved.Identity.Validate(); err != nil {
			return fmt.Errorf("run snapshot %s role is invalid: %w", role, err)
		}
		if !validSource(resolved.Source) {
			return fmt.Errorf("run snapshot %s role has invalid provenance %q", role, resolved.Source)
		}
	}
	for _, role := range allRoles {
		if _, ok := run.Roles[role]; !ok {
			return fmt.Errorf("run snapshot is missing %s role", role)
		}
	}
	for role, thread := range run.Threads {
		if _, allowed := roleKey(string(role)); !allowed {
			return fmt.Errorf("run thread has unknown role %q", role)
		}
		if !validThreadState(thread.State) {
			return fmt.Errorf("run %s thread has invalid state %q", role, thread.State)
		}
	}
	if !validMergeStatus(run.Merge.Status) {
		return fmt.Errorf("run has invalid merge status %q", run.Merge.Status)
	}
	for index, evidence := range run.Evidence {
		if strings.TrimSpace(evidence.Kind) == "" || strings.TrimSpace(evidence.Summary) == "" {
			return fmt.Errorf("run evidence %d requires kind and summary", index)
		}
	}
	return nil
}

func normalizeRunForStorage(run *Run) {
	if run.Version == 0 {
		run.Version = 1
	}
	if run.Merge.Status == "" {
		run.Merge.Status = MergeNotRequested
	}
	if run.Threads == nil {
		run.Threads = map[Role]ThreadRecord{}
	}
}

func normalizeLoadedRun(run *Run) {
	normalizeRunForStorage(run)
	if run.Threads == nil {
		run.Threads = map[Role]ThreadRecord{}
	}
	for role, thread := range run.Threads {
		if thread.State == ThreadStarting {
			thread.State = ThreadUncertain
			thread.Detail = appendDetail(thread.Detail, "the previous orchestration process stopped while starting this harness thread; inspect the harness before retrying and reconcile instead of launching a duplicate")
			thread.UpdatedAt = time.Now()
		}
		run.Threads[role] = thread
	}
	if run.Merge.Status == MergeMerging {
		run.Merge.Status = MergeUncertain
		run.Merge.Detail = appendDetail(run.Merge.Detail, "the previous orchestration process stopped during merge; inspect Git state and reconcile before retrying; never replay an uncertain merge")
		run.Merge.UpdatedAt = time.Now()
	}
}

func appendDetail(existing, message string) string {
	existing = strings.TrimSpace(existing)
	if existing == "" {
		return message
	}
	if strings.Contains(existing, message) {
		return existing
	}
	return existing + "; " + message
}

func (s *Store) path(id string) (string, error) {
	if !runIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid run id %q", id)
	}
	return filepath.Join(s.Dir, id+".json"), nil
}

func (s *Store) lockPath(id string) (string, error) {
	if !runIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid run id %q", id)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", fmt.Errorf("create run record directory: %w", err)
	}
	return filepath.Join(s.Dir, "."+id+".lock"), nil
}

type storeLock struct {
	file *os.File
}

func acquireStoreLock(path string) (*storeLock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &storeLock{file: file}, nil
}

func (l *storeLock) Close() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}

// Save validates and atomically replaces one private run record.
func (s *Store) Save(run *Run) error {
	if run == nil {
		return errors.New("run is required")
	}
	lockPath, err := s.lockPath(run.ID)
	if err != nil {
		return err
	}
	lock, err := acquireStoreLock(lockPath)
	if err != nil {
		return fmt.Errorf("lock run record: %w", err)
	}
	defer lock.Close()
	return s.saveUnlocked(run)
}

func (s *Store) saveUnlocked(run *Run) error {
	if run == nil {
		return errors.New("run is required")
	}
	stored := *run
	normalizeRunForStorage(&stored)
	if err := validateRun(&stored); err != nil {
		return err
	}
	path, err := s.path(stored.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("create run record directory: %w", err)
	}
	data, err := json.MarshalIndent(&stored, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(s.Dir, ".run-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary run record: %w", err)
	}
	name := temp.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(name)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace run record: %w", err)
	}
	remove = false
	return nil
}

// Load reads and validates one run record, normalizing interrupted starts and
// merges to uncertain states instead of claiming they finished.
func (s *Store) Load(id string) (*Run, error) {
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, fmt.Errorf("run record %s is not valid JSON: %w", id, err)
	}
	if run.ID != id {
		return nil, fmt.Errorf("run record %s contains mismatched id %q", id, run.ID)
	}
	normalizeLoadedRun(&run)
	if err := validateRun(&run); err != nil {
		return nil, fmt.Errorf("run record %s is invalid: %w", id, err)
	}
	return &run, nil
}

// List returns all valid records in deterministic id order.
func (s *Store) List() ([]*Run, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(entry.Name(), ".json"))
	}
	sort.Strings(ids)
	runs := make([]*Run, 0, len(ids))
	for _, id := range ids {
		run, err := s.Load(id)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// Update serializes load-modify-save across goroutines and processes using an
// advisory lock, then validates and saves the latest record. Callers use this
// for state transitions such as evidence, phase, target binding and thread
// transitions so concurrent writers cannot lose or duplicate changes.
func (s *Store) Update(id string, fn func(*Run) error) (*Run, error) {
	lockPath, err := s.lockPath(id)
	if err != nil {
		return nil, err
	}
	lock, err := acquireStoreLock(lockPath)
	if err != nil {
		return nil, fmt.Errorf("lock run record: %w", err)
	}
	defer lock.Close()
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, fmt.Errorf("run record %s is not valid JSON: %w", id, err)
	}
	if run.ID != id {
		return nil, fmt.Errorf("run record %s contains mismatched id %q", id, run.ID)
	}
	normalizeLoadedRun(&run)
	if err := validateRun(&run); err != nil {
		return nil, fmt.Errorf("run record %s is invalid: %w", id, err)
	}
	if err := fn(&run); err != nil {
		return &run, err
	}
	if err := s.saveUnlocked(&run); err != nil {
		return nil, err
	}
	return &run, nil
}
