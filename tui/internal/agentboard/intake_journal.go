package agentboard

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crow/tui/internal/cardcreation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

const (
	intakeJournalVersion = 1
	intakeMaxRecordBytes = 1 << 20
)

var (
	// ErrIntakeUncertain means creation was started or its outcome is unknown.
	// Retrying automatically could duplicate a note or board task; the caller
	// must reconcile the journal and board instead.
	ErrIntakeUncertain = errors.New("the intake creation is uncertain; reconcile the board and journal before retrying")
	// ErrIntakeOperationConflict means an operation id is already bound to a
	// different request. Existing journal state is never overwritten.
	ErrIntakeOperationConflict = errors.New("the intake operation id is already bound to a different request")
	// ErrIntakeCorruptRecord means a journal record could not be trusted.
	ErrIntakeCorruptRecord = errors.New("the intake journal record is invalid")
	// ErrIntakePersistence means the journal could not be durably read,
	// validated or written. A failed pre-creation write prevents side effects;
	// a failed completion write returns the created result with this error and
	// leaves the durable phase non-completed, so retries fail closed.
	ErrIntakePersistence = errors.New("the intake journal could not be persisted")
)

// IntakePhase is the durable creation phase recorded before each side effect.
// planned has not started creation and may be safely retried; creating has
// started the guarded Create boundary and is treated as uncertain after a
// crash; completed holds an idempotent result; uncertain permanently refuses
// automatic retry until reconciled.
type IntakePhase string

const (
	IntakePhasePlanned   IntakePhase = "planned"
	IntakePhaseCreating  IntakePhase = "creating"
	IntakePhaseCompleted IntakePhase = "completed"
	IntakePhaseUncertain IntakePhase = "uncertain"
)

// IntakeJournal is a private directory of durable intake operation records.
// Every operation id maps to one fixed record file inside this directory.
type IntakeJournal struct {
	directory string
}

// IntakeCreateRequest is the reviewed input for one guarded intake card and
// note creation. OperationID must be stable across retries; board writes never
// expose it. Expected is the exact reviewed board revision and ColumnID is the
// exact parsed column occurrence within that revision.
type IntakeCreateRequest struct {
	OperationID string
	BoardPath   string
	ColumnID    int
	Expected    safeio.Revision
	Title       string
	Request     string
	Intent      IntakeKind
	// Project must match the board's own front matter project. Empty means
	// the board has no project metadata.
	Project string
	Now     time.Time
	Guard   Guard
}

// IntakeResult is the durable metadata of a completed intake creation. It is
// returned unchanged for repeated calls with the same operation id.
type IntakeResult struct {
	OperationID   string
	BoardPath     string
	NotePath      string
	NoteName      string
	CardKey       string
	ColumnKey     string
	ItemID        int
	ColumnID      int
	Project       string
	BoardRevision safeio.Revision
	BoardMode     fs.FileMode
}

// IntakeRecord is the durable journal state exposed for host/CLI recovery.
type IntakeRecord struct {
	OperationID   string
	BoardPath     string
	BoardRevision safeio.Revision
	ColumnID      int
	ColumnTitle   string
	Title         string
	Request       string
	Intent        IntakeKind
	Project       string
	Phase         IntakePhase
	Error         string
	Result        *IntakeResult
}

type intakeRecord struct {
	Version       int                 `json:"version"`
	OperationID   string              `json:"operation_id"`
	BoardPath     string              `json:"board_path"`
	BoardRevision string              `json:"board_revision"`
	ColumnID      int                 `json:"column_id"`
	ColumnTitle   string              `json:"column_title"`
	Title         string              `json:"title"`
	Request       string              `json:"request"`
	Intent        string              `json:"intent"`
	Project       string              `json:"project,omitempty"`
	Phase         IntakePhase         `json:"phase"`
	Error         string              `json:"error,omitempty"`
	Result        *intakeResultRecord `json:"result,omitempty"`
}

type intakeResultRecord struct {
	NotePath      string `json:"note_path"`
	NoteName      string `json:"note_name"`
	BoardPath     string `json:"board_path"`
	CardKey       string `json:"card_key"`
	ColumnKey     string `json:"column_key"`
	ItemID        int    `json:"item_id"`
	ColumnID      int    `json:"column_id"`
	BoardRevision string `json:"board_revision"`
	BoardMode     uint32 `json:"board_mode"`
}

// NewIntakeJournal prepares a private journal directory. Relative paths are
// resolved once; records are only ever written below the resolved directory.
func NewIntakeJournal(directory string) (*IntakeJournal, error) {
	if strings.TrimSpace(directory) == "" {
		return nil, errors.New("an intake journal directory is required")
	}
	if strings.ContainsRune(directory, '\x00') {
		return nil, errors.New("the intake journal directory contains an invalid character")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	absolute = filepath.Clean(absolute)
	if info, statErr := os.Stat(absolute); statErr == nil {
		if !info.IsDir() {
			return nil, fmt.Errorf("the intake journal path %s is not a directory", absolute)
		}
	} else if errors.Is(statErr, fs.ErrNotExist) {
		if mkdirErr := os.MkdirAll(absolute, 0o700); mkdirErr != nil {
			return nil, mkdirErr
		}
	} else {
		return nil, statErr
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, err
	}
	return &IntakeJournal{directory: filepath.Clean(resolved)}, nil
}

// NewIntakeOperationID returns a fresh private operation identifier that is
// safe as a journal filename component.
func NewIntakeOperationID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}

func validateIntakeOperationID(raw string) error {
	if raw == "" {
		return errors.New("an intake operation id is required")
	}
	if len(raw) > 128 {
		return errors.New("an intake operation id must not exceed 128 characters")
	}
	for index := 0; index < len(raw); index++ {
		char := raw[index]
		alphanumeric := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')
		if alphanumeric {
			continue
		}
		if index > 0 && (char == '-' || char == '_' || char == '.') {
			continue
		}
		return fmt.Errorf("intake operation id %q contains unsupported characters", raw)
	}
	return nil
}

func (j *IntakeJournal) recordPath(operationID string) (string, error) {
	if j == nil || j.directory == "" {
		return "", errors.New("the intake journal is not initialized")
	}
	if err := validateIntakeOperationID(operationID); err != nil {
		return "", err
	}
	name := "intake-" + operationID + ".json"
	path := filepath.Join(j.directory, name)
	if filepath.Dir(path) != j.directory || filepath.Base(path) != name {
		return "", errors.New("the intake operation id escapes the journal directory")
	}
	return path, nil
}

func intakeIntentLabel(kind IntakeKind) (string, error) {
	switch kind {
	case IntakeOther:
		return "other", nil
	case IntakeSpecification:
		return "specification", nil
	case IntakeImplementation:
		return "implementation", nil
	default:
		return "", fmt.Errorf("unknown intake intent %d", kind)
	}
}

func parseIntakeIntent(label string) (IntakeKind, error) {
	switch label {
	case "other":
		return IntakeOther, nil
	case "specification":
		return IntakeSpecification, nil
	case "implementation":
		return IntakeImplementation, nil
	default:
		return 0, fmt.Errorf("unknown persisted intake intent %q", label)
	}
}

func parseIntakeRevision(raw string) (safeio.Revision, error) {
	if len(raw) != 64 {
		return safeio.Revision{}, errors.New("board revision is not a SHA-256 digest")
	}
	decoded, err := hex.DecodeString(raw)
	if err != nil {
		return safeio.Revision{}, errors.New("board revision is not valid hex")
	}
	var revision safeio.Revision
	copy(revision[:], decoded)
	if revision.String() != raw {
		return safeio.Revision{}, errors.New("board revision is not in canonical form")
	}
	return revision, nil
}

func validIntakePhase(phase IntakePhase) bool {
	switch phase {
	case IntakePhasePlanned, IntakePhaseCreating, IntakePhaseCompleted, IntakePhaseUncertain:
		return true
	default:
		return false
	}
}

func corruptRecordf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrIntakeCorruptRecord, fmt.Sprintf(format, args...))
}

func validateIntakeRecord(record intakeRecord, expectedID string) error {
	if record.Version != intakeJournalVersion {
		return corruptRecordf("unsupported version %d", record.Version)
	}
	if record.OperationID != expectedID {
		return corruptRecordf("operation id does not match its journal file")
	}
	if err := validateIntakeOperationID(record.OperationID); err != nil {
		return corruptRecordf("operation id is invalid: %v", err)
	}
	boardPath, err := canonicalFilePath(record.BoardPath, "board")
	if err != nil || boardPath != record.BoardPath {
		return corruptRecordf("board path is not canonical")
	}
	if _, err := parseIntakeRevision(record.BoardRevision); err != nil {
		return corruptRecordf("%v", err)
	}
	if record.ColumnID < 0 {
		return corruptRecordf("column id is negative")
	}
	title, err := cardcreation.ValidateTitle(record.Title)
	if err != nil || title != record.Title {
		return corruptRecordf("title is invalid")
	}
	if strings.TrimSpace(record.Request) == "" {
		return corruptRecordf("request is empty")
	}
	if _, err := parseIntakeIntent(record.Intent); err != nil {
		return corruptRecordf("%v", err)
	}
	if record.Project != "" {
		project, err := NormalizeProject(record.Project)
		if err != nil || project != record.Project {
			return corruptRecordf("project is invalid")
		}
	}
	if !validIntakePhase(record.Phase) {
		return corruptRecordf("unknown phase %q", record.Phase)
	}
	switch record.Phase {
	case IntakePhaseCompleted:
		if record.Result == nil {
			return corruptRecordf("completed record has no result")
		}
		if record.Error != "" {
			return corruptRecordf("completed record has an error")
		}
		result := record.Result
		notePath, err := canonicalFilePath(result.NotePath, "note")
		if err != nil || notePath != result.NotePath {
			return corruptRecordf("result note path is not canonical")
		}
		if result.NoteName == "" || filepath.Base(result.NotePath) != result.NoteName+".md" {
			return corruptRecordf("result note name does not match its path")
		}
		if result.BoardPath != record.BoardPath {
			return corruptRecordf("result board path does not match")
		}
		if result.ColumnID != record.ColumnID {
			return corruptRecordf("result column id does not match")
		}
		if result.ItemID < 0 {
			return corruptRecordf("result item id is negative")
		}
		if result.CardKey == "" || result.ColumnKey == "" {
			return corruptRecordf("result keys are missing")
		}
		if _, err := parseIntakeRevision(result.BoardRevision); err != nil {
			return corruptRecordf("result %v", err)
		}
		if result.BoardMode&^uint32(0o7777) != 0 {
			return corruptRecordf("result board mode is invalid")
		}
	case IntakePhasePlanned, IntakePhaseCreating:
		if record.Result != nil {
			return corruptRecordf("%s record has an unexpected result", record.Phase)
		}
		if record.Error != "" {
			return corruptRecordf("%s record has an unexpected error", record.Phase)
		}
	case IntakePhaseUncertain:
		if record.Result != nil {
			return corruptRecordf("uncertain record has an unexpected result")
		}
	}
	return nil
}

func (j *IntakeJournal) readRecord(operationID string) (intakeRecord, bool, error) {
	path, err := j.recordPath(operationID)
	if err != nil {
		return intakeRecord{}, false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return intakeRecord{}, false, nil
	}
	if err != nil {
		return intakeRecord{}, false, fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if !info.Mode().IsRegular() {
		return intakeRecord{}, false, corruptRecordf("journal record is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return intakeRecord{}, false, fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, intakeMaxRecordBytes+1))
	if err != nil {
		return intakeRecord{}, false, fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if len(data) > intakeMaxRecordBytes {
		return intakeRecord{}, false, corruptRecordf("journal record is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var record intakeRecord
	if err := decoder.Decode(&record); err != nil {
		return intakeRecord{}, false, corruptRecordf("decode: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return intakeRecord{}, false, corruptRecordf("journal record has trailing data")
	}
	if err := validateIntakeRecord(record, operationID); err != nil {
		return intakeRecord{}, false, err
	}
	return record, true, nil
}

func (j *IntakeJournal) saveRecord(record intakeRecord) error {
	if err := validateIntakeRecord(record, record.OperationID); err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	path, err := j.recordPath(record.OperationID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: journal record path is not a regular file", ErrIntakePersistence)
		}
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, statErr)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(j.directory, ".intake-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	if directory, err := os.Open(j.directory); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}

func (j *IntakeJournal) recordResult(record intakeRecord) (IntakeResult, error) {
	if record.Result == nil {
		return IntakeResult{}, corruptRecordf("completed record has no result")
	}
	revision, err := parseIntakeRevision(record.Result.BoardRevision)
	if err != nil {
		return IntakeResult{}, corruptRecordf("result %v", err)
	}
	return IntakeResult{
		OperationID:   record.OperationID,
		BoardPath:     record.Result.BoardPath,
		NotePath:      record.Result.NotePath,
		NoteName:      record.Result.NoteName,
		CardKey:       record.Result.CardKey,
		ColumnKey:     record.Result.ColumnKey,
		ItemID:        record.Result.ItemID,
		ColumnID:      record.Result.ColumnID,
		Project:       record.Project,
		BoardRevision: revision,
		BoardMode:     fs.FileMode(record.Result.BoardMode),
	}, nil
}

func (j *IntakeJournal) publicRecord(record intakeRecord) (IntakeRecord, error) {
	revision, err := parseIntakeRevision(record.BoardRevision)
	if err != nil {
		return IntakeRecord{}, corruptRecordf("%v", err)
	}
	intent, err := parseIntakeIntent(record.Intent)
	if err != nil {
		return IntakeRecord{}, corruptRecordf("%v", err)
	}
	public := IntakeRecord{
		OperationID:   record.OperationID,
		BoardPath:     record.BoardPath,
		BoardRevision: revision,
		ColumnID:      record.ColumnID,
		ColumnTitle:   record.ColumnTitle,
		Title:         record.Title,
		Request:       record.Request,
		Intent:        intent,
		Project:       record.Project,
		Phase:         record.Phase,
		Error:         record.Error,
	}
	if record.Result != nil {
		result, err := j.recordResult(record)
		if err != nil {
			return IntakeRecord{}, err
		}
		public.Result = &result
	}
	return public, nil
}

// Lookup returns the durable journal state for one operation id. It never
// modifies the journal, board or notes. Missing records wrap os.ErrNotExist.
func (j *IntakeJournal) Lookup(operationID string) (IntakeRecord, error) {
	path, err := j.recordPath(operationID)
	if err != nil {
		return IntakeRecord{}, err
	}
	unlock, err := safeio.LockFile(path)
	if err != nil {
		return IntakeRecord{}, fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	defer unlock()
	record, exists, err := j.readRecord(operationID)
	if err != nil {
		return IntakeRecord{}, err
	}
	if !exists {
		return IntakeRecord{}, fmt.Errorf("%w: intake operation %s", os.ErrNotExist, operationID)
	}
	return j.publicRecord(record)
}

const intakeWorkingDetail = "Working on the received intake request."

// intakeSessionKeyForNote mirrors the session host's canonical note identity
// without importing the sessions package (which depends on agentboard). The
// note file may not exist yet, so a symlinked parent directory is resolved
// locally to match the host's post-creation identity.
func intakeSessionKeyForNote(notePath string) string {
	absolute, err := filepath.Abs(strings.TrimSpace(notePath))
	if err != nil {
		absolute = filepath.Clean(strings.TrimSpace(notePath))
	}
	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		absolute = resolved
	} else if resolvedDir, dirErr := filepath.EvalSymlinks(filepath.Dir(absolute)); dirErr == nil {
		absolute = filepath.Join(resolvedDir, filepath.Base(absolute))
	}
	return "note:" + filepath.Clean(absolute)
}

func intakeBriefHeadings(kind IntakeKind) ([]string, error) {
	switch kind {
	case IntakeSpecification:
		return []string{
			"## Problem and outcome",
			"## Scope and constraints",
			"## Behavior and acceptance criteria",
			"## Design decisions and alternatives",
			"## Test plan",
			"## Open questions",
			"## Status",
		}, nil
	case IntakeImplementation:
		return []string{
			"## Desired outcome",
			"## Context and reproduction",
			"## Proposed scope and approach",
			"## Verification",
			"## Open questions",
			"## Result and limitations",
		}, nil
	case IntakeOther:
		return []string{
			"## Context",
			"## Open questions",
			"## Status",
		}, nil
	default:
		return nil, fmt.Errorf("unknown intake intent %d", kind)
	}
}

// fencedRawRequest preserves the submitted request verbatim while fencing any
// Markdown it contains so headings inside the request cannot read as brief
// headings. The fence is longer than any run of backticks in the request.
func fencedRawRequest(raw string) string {
	longest, current := 0, 0
	for _, r := range raw {
		if r == '`' {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	var body strings.Builder
	body.WriteString(fence)
	body.WriteString("\n")
	body.WriteString(raw)
	if !strings.HasSuffix(raw, "\n") {
		body.WriteString("\n")
	}
	body.WriteString(fence)
	body.WriteString("\n")
	return body.String()
}

func intakeInitialBody(title, rawRequest string, intent IntakeKind, now time.Time) (string, error) {
	headings, err := intakeBriefHeadings(intent)
	if err != nil {
		return "", err
	}
	var body strings.Builder
	body.WriteString("# ")
	body.WriteString(title)
	body.WriteString("\n\n## Request\n\n")
	body.WriteString(fencedRawRequest(rawRequest))
	for _, heading := range headings {
		body.WriteString("\n")
		body.WriteString(heading)
		body.WriteString("\n")
	}
	body.WriteString("\n## Activity\n\n- ")
	body.WriteString(timestamp(now))
	body.WriteString(" · ")
	body.WriteString(string(StatusWorking))
	body.WriteString(" · ")
	body.WriteString(intakeWorkingDetail)
	body.WriteString("\n")
	return body.String(), nil
}

func reviewIntakeBoard(boardPath string, expected safeio.Revision, columnID int) (string, string, error) {
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return "", "", err
	}
	if snapshot.Revision != expected {
		return "", "", safeio.ErrChanged
	}
	project, err := BoardProject(snapshot.Text)
	if err != nil {
		return "", "", fmt.Errorf("the board project metadata is invalid: %w", err)
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return "", "", errors.New("the destination lacks an Obsidian Kanban board marker")
	}
	board := markdown.ParseBoard(snapshot.Text)
	title := ""
	matches := 0
	for _, column := range board.Columns {
		if column.ID == columnID {
			matches++
			title = column.Title
		}
	}
	if matches != 1 {
		return "", "", fmt.Errorf("the exact intake column %d is no longer present: %w", columnID, markdown.ErrInvalidTarget)
	}
	return title, project, nil
}

func intakeProjectError(boardProject, requestProject string) error {
	return fmt.Errorf("the board project %q does not match the requested intake project %q; review the board and retry", boardProject, requestProject)
}

func intakeRequestMatches(record intakeRecord, boardPath, title, request string, intent string, project string, columnID int, expected safeio.Revision) bool {
	return record.BoardPath == boardPath &&
		record.BoardRevision == expected.String() &&
		record.ColumnID == columnID &&
		record.Title == title &&
		record.Request == request &&
		record.Intent == intent &&
		record.Project == project
}

// Create runs one durable, guarded intake creation. The reviewed request,
// exact column and phases are persisted before Create's note/board side
// effects. A completed operation returns its stored result idempotently.
// A creating, uncertain or corrupt state fails closed without duplicating
// side effects; only a planned record (no creation started) is retried.
func (j *IntakeJournal) Create(request IntakeCreateRequest) (IntakeResult, error) {
	if j == nil || j.directory == "" {
		return IntakeResult{}, errors.New("the intake journal is not initialized")
	}
	if err := validateIntakeOperationID(request.OperationID); err != nil {
		return IntakeResult{}, err
	}
	boardPath, err := canonicalFilePath(request.BoardPath, "board")
	if err != nil {
		return IntakeResult{}, err
	}
	title, err := cardcreation.ValidateTitle(request.Title)
	if err != nil {
		return IntakeResult{}, err
	}
	if strings.TrimSpace(request.Request) == "" {
		return IntakeResult{}, errors.New("an intake request is required")
	}
	intent, err := intakeIntentLabel(request.Intent)
	if err != nil {
		return IntakeResult{}, err
	}
	project, err := NormalizeProject(request.Project)
	if err != nil {
		return IntakeResult{}, fmt.Errorf("the intake project is invalid: %w", err)
	}
	if request.Expected == (safeio.Revision{}) {
		return IntakeResult{}, errors.New("the reviewed board revision is required")
	}
	if request.ColumnID < 0 {
		return IntakeResult{}, errors.New("the exact intake column is required")
	}
	recordPath, err := j.recordPath(request.OperationID)
	if err != nil {
		return IntakeResult{}, err
	}
	unlock, err := safeio.LockFile(recordPath)
	if err != nil {
		return IntakeResult{}, fmt.Errorf("%w: %v", ErrIntakePersistence, err)
	}
	defer unlock()

	record, exists, err := j.readRecord(request.OperationID)
	if err != nil {
		return IntakeResult{}, err
	}
	if exists {
		if !intakeRequestMatches(record, boardPath, title, request.Request, intent, project, request.ColumnID, request.Expected) {
			return IntakeResult{}, ErrIntakeOperationConflict
		}
		switch record.Phase {
		case IntakePhaseCompleted:
			return j.recordResult(record)
		case IntakePhaseCreating, IntakePhaseUncertain:
			return IntakeResult{}, fmt.Errorf("%w: operation %s is %s", ErrIntakeUncertain, request.OperationID, record.Phase)
		case IntakePhasePlanned:
			if request.Guard != nil {
				if err := request.Guard(boardPath); err != nil {
					return IntakeResult{}, err
				}
			}
			columnTitle, boardProject, err := reviewIntakeBoard(boardPath, request.Expected, request.ColumnID)
			if err != nil {
				return IntakeResult{}, err
			}
			if boardProject != record.Project {
				return IntakeResult{}, intakeProjectError(boardProject, record.Project)
			}
			if columnTitle != record.ColumnTitle {
				return IntakeResult{}, corruptRecordf("persisted column title does not match the reviewed revision")
			}
		default:
			return IntakeResult{}, corruptRecordf("unknown phase %q", record.Phase)
		}
	} else {
		if request.Guard != nil {
			if err := request.Guard(boardPath); err != nil {
				return IntakeResult{}, err
			}
		}
		columnTitle, boardProject, err := reviewIntakeBoard(boardPath, request.Expected, request.ColumnID)
		if err != nil {
			return IntakeResult{}, err
		}
		if boardProject != project {
			return IntakeResult{}, intakeProjectError(boardProject, project)
		}
		record = intakeRecord{
			Version:       intakeJournalVersion,
			OperationID:   request.OperationID,
			BoardPath:     boardPath,
			BoardRevision: request.Expected.String(),
			ColumnID:      request.ColumnID,
			ColumnTitle:   columnTitle,
			Title:         title,
			Request:       request.Request,
			Intent:        intent,
			Project:       project,
			Phase:         IntakePhasePlanned,
		}
		if err := j.saveRecord(record); err != nil {
			return IntakeResult{}, err
		}
	}

	now := request.Now
	if now.IsZero() {
		now = time.Now()
	}
	intentKind, err := parseIntakeIntent(record.Intent)
	if err != nil {
		return IntakeResult{}, corruptRecordf("%v", err)
	}
	initialBody, err := intakeInitialBody(record.Title, record.Request, intentKind, now)
	if err != nil {
		return IntakeResult{}, err
	}

	record.Phase = IntakePhaseCreating
	if err := j.saveRecord(record); err != nil {
		return IntakeResult{}, err
	}

	created, createErr := Create(CreateRequest{
		BoardPath:         record.BoardPath,
		Title:             record.Title,
		ColumnID:          record.ColumnID,
		Expected:          request.Expected,
		Project:           record.Project,
		Now:               now,
		Guard:             request.Guard,
		SessionKeyForNote: intakeSessionKeyForNote,
		InitialBody:       initialBody,
		Status:            StatusWorking,
		StatusDetail:      intakeWorkingDetail,
	})
	if createErr != nil {
		record.Phase = IntakePhaseUncertain
		record.Error = createErr.Error()
		persistErr := j.saveRecord(record)
		joined := errors.Join(ErrIntakeUncertain, fmt.Errorf("intake creation failed: %w", createErr))
		if persistErr != nil {
			joined = errors.Join(joined, persistErr)
		}
		return IntakeResult{}, joined
	}

	result := IntakeResult{
		OperationID:   record.OperationID,
		BoardPath:     record.BoardPath,
		NotePath:      created.NotePath,
		NoteName:      created.NoteName,
		CardKey:       created.CardKey,
		ColumnKey:     created.ColumnKey,
		ItemID:        created.ItemID,
		ColumnID:      created.ColumnID,
		Project:       record.Project,
		BoardRevision: created.BoardSnapshot.Revision,
		BoardMode:     created.BoardSnapshot.Mode,
	}
	record.Phase = IntakePhaseCompleted
	record.Error = ""
	record.Result = &intakeResultRecord{
		NotePath:      result.NotePath,
		NoteName:      result.NoteName,
		BoardPath:     result.BoardPath,
		CardKey:       result.CardKey,
		ColumnKey:     result.ColumnKey,
		ItemID:        result.ItemID,
		ColumnID:      result.ColumnID,
		BoardRevision: result.BoardRevision.String(),
		BoardMode:     uint32(result.BoardMode),
	}
	if err := j.saveRecord(record); err != nil {
		return result, fmt.Errorf("%w: the card and note were created but completion could not be recorded: %v", ErrIntakePersistence, err)
	}
	return result, nil
}
