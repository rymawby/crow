package orchestration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testRoles(t *testing.T) map[Role]ResolvedRole {
	t.Helper()
	resolution, err := ResolveRoles(RoleRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return resolution.Roles
}

func sampleRun(t *testing.T, id string) *Run {
	t.Helper()
	dir := t.TempDir()
	return &Run{
		ID: id, NotePath: filepath.Join(dir, "Plan.md"), BoardPath: filepath.Join(dir, "Board.md"),
		Repository: filepath.Join(dir, "repo"), Worktree: filepath.Join(dir, "worktree"), Branch: "feature/board",
		BaseCommit: "abc123", Phase: PhaseDo, Roles: testRoles(t),
		Threads:   map[Role]ThreadRecord{},
		CreatedAt: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
	}
}

func TestRunStorePersistsPrivateRecordAndNormalizesInterruptedOperations(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	run := sampleRun(t, "run-001")
	run.Threads[RoleImplementer] = ThreadRecord{
		Role: RoleImplementer, ThreadID: "thread-1", State: ThreadStarting,
		Detail: "start recorded", StartedAt: run.CreatedAt, UpdatedAt: run.CreatedAt,
	}
	run.Merge = MergeState{Status: MergeMerging, Detail: "merge in progress"}
	run.Evidence = []Evidence{{Kind: "tests", Summary: "go test ./...", Accepted: true, RecordedAt: run.CreatedAt}}
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "run-001.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("run file mode = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"transcript", "prompt", "credential", "token", "secret"} {
		if strings.Contains(strings.ToLower(string(raw)), forbidden) && forbidden != "token" {
			t.Errorf("run record unexpectedly contains %q:\n%s", forbidden, raw)
		}
	}

	loaded, err := store.Load("run-001")
	if err != nil {
		t.Fatal(err)
	}
	thread := loaded.Threads[RoleImplementer]
	if thread.State != ThreadUncertain || !strings.Contains(thread.Detail, "reconcile") {
		t.Fatalf("interrupted thread = %+v, want uncertain requiring reconciliation", thread)
	}
	if loaded.Merge.Status != MergeUncertain || !strings.Contains(loaded.Merge.Detail, "reconcile") {
		t.Fatalf("interrupted merge = %+v, want uncertain requiring reconciliation", loaded.Merge)
	}
	if len(loaded.Evidence) != 1 || loaded.Evidence[0].Kind != "tests" {
		t.Fatalf("evidence = %+v", loaded.Evidence)
	}
	if loaded.Roles[RoleImplementer].Identity.Model != "deepseek-v4.1-flash" || loaded.Roles[RoleImplementer].Source != SourceDefault {
		t.Fatalf("role snapshot = %+v", loaded.Roles[RoleImplementer])
	}

	runs, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != "run-001" {
		t.Fatalf("list = %+v", runs)
	}
}

func TestRunStoreValidatesIdentityAndMalformedData(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	for _, id := range []string{"", "../escape", "a/b", ".hidden", "has space"} {
		run := sampleRun(t, id)
		if err := store.Save(run); err == nil {
			t.Errorf("invalid id %q saved", id)
		}
	}
	run := sampleRun(t, "valid")
	run.Phase = "invented"
	if err := store.Save(run); err == nil {
		t.Fatal("invalid phase saved")
	}
	run = sampleRun(t, "valid")
	run.Threads[RoleImplementer] = ThreadRecord{State: "invented"}
	if err := store.Save(run); err == nil {
		t.Fatal("invalid thread state saved")
	}
	run = sampleRun(t, "valid")
	run.Roles = map[Role]ResolvedRole{}
	if err := store.Save(run); err == nil {
		t.Fatal("run without role snapshot saved")
	}
	run = sampleRun(t, "valid")
	run.Merge.Status = "invented"
	if err := store.Save(run); err == nil {
		t.Fatal("invalid merge status saved")
	}

	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("broken"); err == nil {
		t.Fatal("malformed run record loaded")
	}
	if _, err := store.Load("missing"); err == nil {
		t.Fatal("missing run record loaded")
	}
}

func TestRunStorePersistsPhasesEvidenceAndMergeException(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	run := sampleRun(t, "run-002")
	run.NoMerge = true
	run.NoMergeReason = "user explicitly asked not to merge"
	run.Merge = MergeState{Status: MergeNoMerge, Detail: run.NoMergeReason}
	run.Phase = PhaseVerify
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	run.Phase = PhaseDone
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load("run-002")
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.NoMerge || loaded.NoMergeReason != "user explicitly asked not to merge" || loaded.Merge.Status != MergeNoMerge {
		t.Fatalf("no-merge exception lost: %+v", loaded)
	}
	if loaded.Phase != PhaseDone {
		t.Fatalf("phase = %q", loaded.Phase)
	}
}
