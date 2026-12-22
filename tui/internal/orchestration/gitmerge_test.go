package orchestration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=Crow Test", "-c", "user.email=crow@example.invalid"}, args...)
	command := exec.Command("git", full...)
	command.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func gitOutputMaybe(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=Crow Test", "-c", "user.email=crow@example.invalid"}, args...)
	command := exec.Command("git", full...)
	command.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

type gitFixture struct {
	dir           string
	mainHead      string
	featureCommit string
	featureBranch string
}

func newGitFixture(t *testing.T) gitFixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, dir, "init", "-b", "main")
	gitCommand(t, dir, "config", "user.name", "Crow Test")
	gitCommand(t, dir, "config", "user.email", "crow@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, dir, "add", "base.txt")
	gitCommand(t, dir, "commit", "-m", "base")
	mainHead := gitCommand(t, dir, "rev-parse", "HEAD")
	branch := "feature/board-orchestration"
	gitCommand(t, dir, "checkout", "-b", branch)
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, dir, "add", "feature.txt")
	gitCommand(t, dir, "commit", "-m", "implement feature")
	commit := gitCommand(t, dir, "rev-parse", "HEAD")
	gitCommand(t, dir, "checkout", "main")
	return gitFixture{dir: dir, mainHead: mainHead, featureCommit: commit, featureBranch: branch}
}

func TestMergeToMainCleanAndIdempotent(t *testing.T) {
	fixture := newGitFixture(t)
	result, err := MergeToMain(MergeRequest{
		Repository: fixture.dir, Branch: fixture.featureBranch,
		Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Merged || result.AlreadyContained || result.MergeCommit == "" || result.MainHeadBefore != fixture.mainHead || result.MainHeadAfter != result.MergeCommit {
		t.Fatalf("merge result = %+v", result)
	}
	if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != result.MergeCommit {
		t.Fatalf("main head = %s, want %s", got, result.MergeCommit)
	}
	if got := gitCommand(t, fixture.dir, "branch", "--show-current"); got != "main" {
		t.Fatalf("checked out branch = %q", got)
	}
	if status := gitCommand(t, fixture.dir, "status", "--porcelain"); status != "" {
		t.Fatalf("main became dirty:\n%s", status)
	}
	parents := strings.Fields(gitCommand(t, fixture.dir, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(parents) != 3 || parents[1] != fixture.mainHead || parents[2] != fixture.featureCommit {
		t.Fatalf("merge commit parents = %v", parents)
	}

	before := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
	repeat, err := MergeToMain(MergeRequest{
		Repository: fixture.dir, Branch: fixture.featureBranch,
		Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
	})
	if err != nil {
		t.Fatal(err)
	}
	if repeat.Merged || !repeat.AlreadyContained || repeat.MainHeadAfter != before || repeat.MainHeadBefore != before {
		t.Fatalf("idempotent result = %+v", repeat)
	}
	if got := gitCommand(t, fixture.dir, "rev-parse", "HEAD"); got != before {
		t.Fatalf("idempotent retry changed main: %s -> %s", before, got)
	}
}

func TestMergeToMainFailsClosedOnDirtyChangedWorktreeAndProtectedCases(t *testing.T) {
	t.Run("dirty main", func(t *testing.T) {
		fixture := newGitFixture(t)
		if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("dirty\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Branch: fixture.featureBranch, Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "dirty") {
			t.Fatalf("dirty main error = %v", err)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "HEAD"); got != fixture.mainHead {
			t.Fatalf("dirty main head changed to %s", got)
		}
	})

	t.Run("dirty feature worktree", func(t *testing.T) {
		fixture := newGitFixture(t)
		worktree := filepath.Join(filepath.Dir(fixture.dir), "worktree")
		gitCommand(t, fixture.dir, "worktree", "add", worktree, fixture.featureBranch)
		if err := os.WriteFile(filepath.Join(worktree, "uncommitted.txt"), []byte("wip\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Worktree: worktree, Branch: fixture.featureBranch,
			Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "dirty") {
			t.Fatalf("dirty feature error = %v", err)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != fixture.mainHead {
			t.Fatalf("dirty feature main changed to %s", got)
		}
	})

	t.Run("changed main", func(t *testing.T) {
		fixture := newGitFixture(t)
		if err := os.WriteFile(filepath.Join(fixture.dir, "other.txt"), []byte("other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "other.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "main moved")
		changedHead := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
		_, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Branch: fixture.featureBranch, Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "changed") {
			t.Fatalf("changed main error = %v", err)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "HEAD"); got != changedHead {
			t.Fatalf("changed main head moved to %s", got)
		}
	})

	t.Run("branch moved beyond verified commit", func(t *testing.T) {
		fixture := newGitFixture(t)
		gitCommand(t, fixture.dir, "checkout", fixture.featureBranch)
		if err := os.WriteFile(filepath.Join(fixture.dir, "later.txt"), []byte("later\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "later.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "later")
		gitCommand(t, fixture.dir, "checkout", "main")
		_, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Branch: fixture.featureBranch, Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "branch") {
			t.Fatalf("moved branch error = %v", err)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "HEAD"); got != fixture.mainHead {
			t.Fatalf("main changed to %s", got)
		}
	})

	t.Run("main branch cannot merge into itself and missing main checkout", func(t *testing.T) {
		fixture := newGitFixture(t)
		if _, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Branch: "main", Commit: fixture.mainHead, ExpectedMain: fixture.mainHead,
		}); err == nil {
			t.Fatal("main merged into itself")
		}
		gitCommand(t, fixture.dir, "checkout", fixture.featureBranch)
		if _, err := MergeToMain(MergeRequest{
			Repository: fixture.dir, Branch: fixture.featureBranch, Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
		}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "main") {
			t.Fatalf("missing main checkout error = %v", err)
		}
		gitCommand(t, fixture.dir, "checkout", "main")
	})
}

func TestMergeToMainReportsConflictAndRestoresCleanMain(t *testing.T) {
	fixture := newGitFixture(t)
	// Create a conflicting change on main and on the feature branch.
	gitCommand(t, fixture.dir, "checkout", "-b", "conflict-feature", fixture.featureBranch)
	if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("feature change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, fixture.dir, "add", "base.txt")
	gitCommand(t, fixture.dir, "commit", "-m", "feature conflict")
	featureCommit := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
	gitCommand(t, fixture.dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("main change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, fixture.dir, "add", "base.txt")
	gitCommand(t, fixture.dir, "commit", "-m", "main conflict")
	changedHead := gitCommand(t, fixture.dir, "rev-parse", "HEAD")

	result, err := MergeToMain(MergeRequest{
		Repository: fixture.dir, Branch: "conflict-feature", Commit: featureCommit, ExpectedMain: changedHead,
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "conflict") {
		t.Fatalf("conflict error = %v result=%+v", err, result)
	}
	if got := gitCommand(t, fixture.dir, "rev-parse", "HEAD"); got != changedHead {
		t.Fatalf("conflicted main head = %s, want %s", got, changedHead)
	}
	if status := gitCommand(t, fixture.dir, "status", "--porcelain"); status != "" {
		t.Fatalf("conflict left dirty main:\n%s", status)
	}
	if got := gitCommand(t, fixture.dir, "branch", "--show-current"); got != "main" {
		t.Fatalf("branch after abort = %q", got)
	}
}

func TestMergeToMainUsesCleanMainCheckedOutInAnotherWorktree(t *testing.T) {
	fixture := newGitFixture(t)
	primary := fixture.dir
	mainWorktree := filepath.Join(filepath.Dir(primary), "main-worktree")
	gitCommand(t, primary, "checkout", fixture.featureBranch)
	gitCommand(t, primary, "worktree", "add", mainWorktree, "main")
	result, err := MergeToMain(MergeRequest{
		Repository: primary, Worktree: primary, Branch: fixture.featureBranch,
		Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Merged || !sameCanonicalPath(result.MainWorktree, mainWorktree) {
		t.Fatalf("result = %+v mainWorktree=%s", result, mainWorktree)
	}
	if got := gitCommand(t, mainWorktree, "rev-parse", "main"); got != result.MergeCommit {
		t.Fatalf("linked main worktree head = %s, want %s", got, result.MergeCommit)
	}
	if got := gitCommand(t, primary, "rev-parse", "HEAD"); got != fixture.featureCommit {
		t.Fatalf("primary feature checkout changed: %s", got)
	}
}

func TestCoordinatorMergeRunRecordsOutcomesAndRecoversIdempotently(t *testing.T) {
	fixture := newGitFixture(t)
	dir := t.TempDir()
	store := NewStore(dir)
	run := sampleRun(t, "run-merge")
	run.Repository = fixture.dir
	run.Worktree = ""
	run.Branch = fixture.featureBranch
	run.Commit = fixture.featureCommit
	run.BaseCommit = fixture.featureCommit
	run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: fixture.featureCommit, Accepted: true}}
	if err := store.Save(run); err != nil {
		t.Fatal(err)
	}
	coordinator := NewCoordinator(store, nil)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	coordinator.Now = func() time.Time { return now }

	result, err := coordinator.MergeRun(run.ID, MergeRequest{Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Merged {
		t.Fatalf("result = %+v", result)
	}
	loaded, err := store.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Merge.Status != MergeMerged || loaded.Merge.Commit != fixture.featureCommit ||
		loaded.Merge.MergeCommit != result.MergeCommit || loaded.Merge.MainHeadBefore != fixture.mainHead ||
		loaded.Merge.MainHeadAfter != result.MergeCommit {
		t.Fatalf("merge record = %+v", loaded.Merge)
	}

	// Simulate a crash after the Git merge but before the record was updated.
	crashRun := sampleRun(t, "run-crash-after")
	crashRun.Repository = fixture.dir
	crashRun.Worktree = ""
	crashRun.Branch = fixture.featureBranch
	crashRun.Commit = fixture.featureCommit
	crashRun.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: fixture.featureCommit, Accepted: true}}
	crashRun.Merge = MergeState{Status: MergeMerging, Commit: fixture.featureCommit}
	if err := store.Save(crashRun); err != nil {
		t.Fatal(err)
	}
	before := gitCommand(t, fixture.dir, "rev-parse", "main")
	recovered, err := coordinator.MergeRun(crashRun.ID, MergeRequest{Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead})
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Merged || !recovered.AlreadyContained || recovered.MainHeadAfter != before {
		t.Fatalf("crash recovery result = %+v", recovered)
	}
	loaded, err = store.Load(crashRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Merge.Status != MergeMerged || loaded.Merge.MainHeadAfter != before {
		t.Fatalf("recovered merge record = %+v", loaded.Merge)
	}
	if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != before {
		t.Fatalf("crash recovery created another merge: %s -> %s", before, got)
	}
}

func TestCoordinatorMergeRunRecordsConflictUncertainChangedMainAndNoMerge(t *testing.T) {
	t.Run("conflict", func(t *testing.T) {
		fixture := newGitFixture(t)
		gitCommand(t, fixture.dir, "checkout", "-b", "conflict-feature", fixture.featureBranch)
		if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("feature\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "base.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "feature conflict")
		commit := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
		gitCommand(t, fixture.dir, "checkout", "main")
		if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "base.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "main conflict")
		mainHead := gitCommand(t, fixture.dir, "rev-parse", "HEAD")

		store := NewStore(t.TempDir())
		run := sampleRun(t, "run-conflict")
		run.Repository = fixture.dir
		run.Worktree = ""
		run.Branch = "conflict-feature"
		run.Commit = commit
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: commit, Accepted: true}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		coordinator := NewCoordinator(store, nil)
		_, err := coordinator.MergeRun(run.ID, MergeRequest{Commit: commit, ExpectedMain: mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "conflict") {
			t.Fatalf("error = %v", err)
		}
		loaded, _ := store.Load(run.ID)
		if loaded.Merge.Status != MergeConflict || loaded.Merge.Commit != commit {
			t.Fatalf("conflict merge record = %+v", loaded.Merge)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != mainHead {
			t.Fatalf("conflict changed main to %s", got)
		}
	})

	t.Run("manual merge in progress stays uncertain", func(t *testing.T) {
		fixture := newGitFixture(t)
		gitCommand(t, fixture.dir, "checkout", "-b", "conflict-feature", fixture.featureBranch)
		if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("feature\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "base.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "feature conflict")
		commit := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
		gitCommand(t, fixture.dir, "checkout", "main")
		if err := os.WriteFile(filepath.Join(fixture.dir, "base.txt"), []byte("main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "base.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "main conflict")
		mainHead := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
		if _, mergeErr := gitOutputMaybe(t, fixture.dir, "merge", "--no-commit", "--no-ff", commit); mergeErr == nil {
			t.Fatal("deliberate conflict merge unexpectedly succeeded")
		}

		store := NewStore(t.TempDir())
		run := sampleRun(t, "run-uncertain")
		run.Repository = fixture.dir
		run.Worktree = ""
		run.Branch = "conflict-feature"
		run.Commit = commit
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: commit, Accepted: true}}
		run.Merge = MergeState{Status: MergeMerging, Commit: commit}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		coordinator := NewCoordinator(store, nil)
		_, err := coordinator.MergeRun(run.ID, MergeRequest{Commit: commit, ExpectedMain: mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "merge") {
			t.Fatalf("uncertain merge error = %v", err)
		}
		loaded, _ := store.Load(run.ID)
		if loaded.Merge.Status != MergeUncertain || !strings.Contains(loaded.Merge.Detail, "reconcile") {
			t.Fatalf("uncertain record = %+v", loaded.Merge)
		}
		if _, statErr := os.Stat(filepath.Join(fixture.dir, ".git", "MERGE_HEAD")); statErr != nil {
			t.Fatalf("implementation aborted a pre-existing merge: %v", statErr)
		}
	})

	t.Run("changed main and no-merge exception", func(t *testing.T) {
		fixture := newGitFixture(t)
		if err := os.WriteFile(filepath.Join(fixture.dir, "other.txt"), []byte("other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitCommand(t, fixture.dir, "add", "other.txt")
		gitCommand(t, fixture.dir, "commit", "-m", "other")
		changed := gitCommand(t, fixture.dir, "rev-parse", "HEAD")
		store := NewStore(t.TempDir())
		run := sampleRun(t, "run-changed")
		run.Repository = fixture.dir
		run.Worktree = ""
		run.Branch = fixture.featureBranch
		run.Commit = fixture.featureCommit
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: fixture.featureCommit, Accepted: true}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		coordinator := NewCoordinator(store, nil)
		if _, err := coordinator.MergeRun(run.ID, MergeRequest{Commit: fixture.featureCommit, ExpectedMain: fixture.mainHead}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "changed") {
			t.Fatalf("changed main error = %v", err)
		}
		loaded, _ := store.Load(run.ID)
		if loaded.Merge.Status != MergeFailed {
			t.Fatalf("changed merge status = %+v", loaded.Merge)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != changed {
			t.Fatalf("changed main moved to %s", got)
		}

		noMergeRun := sampleRun(t, "run-nomerge")
		noMergeRun.Repository = fixture.dir
		noMergeRun.Worktree = ""
		noMergeRun.Branch = fixture.featureBranch
		if err := store.Save(noMergeRun); err != nil {
			t.Fatal(err)
		}
		if err := coordinator.RecordNoMerge(noMergeRun.ID, "user explicitly said not to merge"); err != nil {
			t.Fatal(err)
		}
		if _, err := coordinator.MergeRun(noMergeRun.ID, MergeRequest{Commit: fixture.featureCommit, ExpectedMain: changed}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "no-merge") {
			t.Fatalf("no-merge error = %v", err)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != changed {
			t.Fatalf("no-merge changed main to %s", got)
		}
	})
}

func TestMergeRunRequiresVerificationEvidenceAndImmutableRunTarget(t *testing.T) {
	setup := func(t *testing.T) (gitFixture, *Store, *Run, *Coordinator) {
		t.Helper()
		fixture := newGitFixture(t)
		store := NewStore(t.TempDir())
		run := sampleRun(t, "run-gated")
		run.Repository = fixture.dir
		run.Worktree = ""
		run.Branch = fixture.featureBranch
		run.Commit = fixture.featureCommit
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		return fixture, store, run, NewCoordinator(store, nil)
	}
	assertMainUnchanged := func(t *testing.T, fixture gitFixture) {
		t.Helper()
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != fixture.mainHead {
			t.Fatalf("main moved to %s, want untouched %s", got, fixture.mainHead)
		}
		if status := gitCommand(t, fixture.dir, "status", "--porcelain"); status != "" {
			t.Fatalf("main left dirty:\n%s", status)
		}
	}

	t.Run("missing evidence", func(t *testing.T) {
		fixture, store, run, coordinator := setup(t)
		_, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "verification evidence") {
			t.Fatalf("merge without evidence error = %v", err)
		}
		assertMainUnchanged(t, fixture)
		loaded, _ := store.Load(run.ID)
		if loaded.Merge.Status != MergeNotRequested {
			t.Fatalf("merge state after gate refusal = %+v, want not-requested", loaded.Merge)
		}
	})

	t.Run("implementer evidence is not independent verification", func(t *testing.T) {
		fixture, store, run, coordinator := setup(t)
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleImplementer, Summary: "self reviewed", Commit: fixture.featureCommit, Accepted: true}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		_, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "verification evidence") {
			t.Fatalf("implementer evidence error = %v", err)
		}
		assertMainUnchanged(t, fixture)
	})

	t.Run("unaccepted verifier evidence", func(t *testing.T) {
		fixture, store, run, coordinator := setup(t)
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "pending review", Commit: fixture.featureCommit, Accepted: false}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		_, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "verification evidence") {
			t.Fatalf("unaccepted evidence error = %v", err)
		}
		assertMainUnchanged(t, fixture)
	})

	t.Run("verification evidence for another commit", func(t *testing.T) {
		fixture, store, run, coordinator := setup(t)
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "reviewed other", Commit: "deadbeef", Accepted: true}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		_, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "verification evidence") {
			t.Fatalf("wrong-commit evidence error = %v", err)
		}
		assertMainUnchanged(t, fixture)
	})

	t.Run("caller cannot retarget repository branch or commit", func(t *testing.T) {
		fixture, store, run, coordinator := setup(t)
		run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: fixture.featureCommit, Accepted: true}}
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		otherRepo := filepath.Join(filepath.Dir(fixture.dir), "other-repo")
		if err := os.MkdirAll(otherRepo, 0o700); err != nil {
			t.Fatal(err)
		}
		cases := []MergeRequest{
			{ExpectedMain: fixture.mainHead, Commit: fixture.mainHead},
			{ExpectedMain: fixture.mainHead, Branch: "main"},
			{ExpectedMain: fixture.mainHead, Repository: otherRepo},
			{ExpectedMain: fixture.mainHead, Worktree: otherRepo},
		}
		for _, request := range cases {
			_, err := coordinator.MergeRun(run.ID, request)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "immutable") && !strings.Contains(strings.ToLower(err.Error()), "does not match") {
				t.Fatalf("retarget request %+v error = %v", request, err)
			}
			assertMainUnchanged(t, fixture)
		}
	})

	t.Run("run target fields are required", func(t *testing.T) {
		for _, field := range []string{"repository", "branch", "commit"} {
			fixture, store, run, coordinator := setup(t)
			switch field {
			case "repository":
				run.Repository = ""
			case "branch":
				run.Branch = ""
			case "commit":
				run.Commit = ""
			}
			run.Evidence = []Evidence{{Kind: "verification", Role: RoleVerifier, Summary: "ok", Commit: fixture.featureCommit, Accepted: true}}
			if err := store.Save(run); err != nil {
				t.Fatal(err)
			}
			_, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
			if err == nil {
				t.Fatalf("missing %s did not fail closed", field)
			}
			assertMainUnchanged(t, fixture)
		}
	})

	t.Run("bind target once then verified merge", func(t *testing.T) {
		fixture := newGitFixture(t)
		store := NewStore(t.TempDir())
		run := sampleRun(t, "run-bind")
		run.Repository = ""
		run.Worktree = ""
		run.Branch = ""
		run.Commit = ""
		if err := store.Save(run); err != nil {
			t.Fatal(err)
		}
		coordinator := NewCoordinator(store, nil)
		target := RunTarget{Repository: fixture.dir, Branch: fixture.featureBranch, Commit: fixture.featureCommit}
		if err := coordinator.BindRunTarget(run.ID, target); err != nil {
			t.Fatal(err)
		}
		if err := coordinator.BindRunTarget(run.ID, RunTarget{Repository: fixture.dir, Branch: "feature/other", Commit: fixture.featureCommit}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "immutable") {
			t.Fatalf("changing bound branch error = %v", err)
		}
		if _, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "verification evidence") {
			t.Fatalf("merge before binding verifier evidence error = %v", err)
		}
		if _, err := coordinator.AcceptEvidence(run.ID, Evidence{Kind: "verification", Role: RoleVerifier, Summary: "independent review passed", Commit: fixture.featureCommit}); err != nil {
			t.Fatal(err)
		}
		result, err := coordinator.MergeRun(run.ID, MergeRequest{ExpectedMain: fixture.mainHead})
		if err != nil {
			t.Fatal(err)
		}
		if !result.Merged || result.Commit != fixture.featureCommit {
			t.Fatalf("verified merge result = %+v", result)
		}
		if got := gitCommand(t, fixture.dir, "rev-parse", "main"); got != result.MergeCommit {
			t.Fatalf("main = %s, want %s", got, result.MergeCommit)
		}
	})
}

func sameCanonicalPath(first, second string) bool {
	a, errA := filepath.Abs(first)
	b, errB := filepath.Abs(second)
	if errA != nil || errB != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = resolved
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
