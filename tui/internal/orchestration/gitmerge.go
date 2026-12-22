package orchestration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrMainDirty       = errors.New("main worktree is dirty")
	ErrMainChanged     = errors.New("main changed since review")
	ErrMergeConflict   = errors.New("merge conflict")
	ErrMergeInProgress = errors.New("merge is in progress")
	ErrMergeVerify     = errors.New("merge verification failed")
)

type MergeRequest struct {
	Repository   string
	MainWorktree string
	Worktree     string
	Branch       string
	Commit       string
	ExpectedMain string
}

type MergeResult struct {
	Repository       string
	MainWorktree     string
	Branch           string
	Commit           string
	MainHeadBefore   string
	MergeCommit      string
	MainHeadAfter    string
	Merged           bool
	AlreadyContained bool
}

var hexCommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

func canonicalExistingDir(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("a directory path is required")
	}
	absolute, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", path)
	}
	return filepath.Clean(resolved), nil
}

func runGit(dir string, args ...string) (string, int, error) {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	output, err := command.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	return strings.TrimSpace(string(output)), code, err
}

func gitMust(dir string, args ...string) (string, error) {
	output, code, err := runGit(dir, args...)
	if err != nil || code != 0 {
		if output != "" {
			return output, fmt.Errorf("git %s failed: %s", strings.Join(args, " "), output)
		}
		return output, fmt.Errorf("git %s failed: %w", strings.Join(args, " "), err)
	}
	return output, nil
}

func gitPath(dir string, args ...string) (string, error) {
	output, err := gitMust(dir, args...)
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(output)
	if path == "" {
		return "", fmt.Errorf("git %s returned an empty path", strings.Join(args, " "))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path), nil
}

type worktreeEntry struct {
	path   string
	branch string
	head   string
}

func listWorktrees(repo string) ([]worktreeEntry, error) {
	output, err := gitMust(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var entries []worktreeEntry
	var current worktreeEntry
	flush := func() {
		if current.path != "" {
			entries = append(entries, current)
		}
		current = worktreeEntry{}
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			current.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			current.branch = strings.TrimPrefix(line, "branch ")
		case strings.HasPrefix(line, "HEAD "):
			current.head = strings.TrimPrefix(line, "HEAD ")
		case strings.TrimSpace(line) == "":
			flush()
		}
	}
	flush()
	return entries, nil
}

func validateBranchName(branch string) error {
	if branch == "" {
		return errors.New("a feature branch name is required")
	}
	if strings.TrimSpace(branch) != branch || strings.ContainsAny(branch, "\r\n\t ") || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	return nil
}

// MergeToMain verifies the branch, worktree and main checkout, then merges the
// exact verified commit into local main with --no-ff. It never pushes, forces,
// resets, aborts a pre-existing merge or touches a dirty/foreign checkout.
func MergeToMain(request MergeRequest) (MergeResult, error) {
	var result MergeResult
	if strings.TrimSpace(request.Repository) == "" {
		return result, errors.New("a repository path is required")
	}
	if err := validateBranchName(request.Branch); err != nil {
		return result, err
	}
	if request.Branch == "main" {
		return result, errors.New("refusing to merge main into itself")
	}
	if !hexCommitPattern.MatchString(request.Commit) {
		return result, fmt.Errorf("invalid commit %q; provide the verified hexadecimal commit id", request.Commit)
	}
	if !hexCommitPattern.MatchString(request.ExpectedMain) {
		return result, fmt.Errorf("invalid expected main commit %q; provide the reviewed hexadecimal main commit", request.ExpectedMain)
	}
	repo, err := canonicalExistingDir(request.Repository)
	if err != nil {
		return result, fmt.Errorf("repository is unavailable: %w", err)
	}
	topLevel, err := gitMust(repo, "rev-parse", "--show-toplevel")
	if err != nil {
		return result, fmt.Errorf("repository is not a usable Git checkout: %w", err)
	}
	repo, err = canonicalExistingDir(topLevel)
	if err != nil {
		return result, err
	}
	result.Repository = repo
	result.Branch = request.Branch
	if _, err := gitMust(repo, "check-ref-format", "--branch", request.Branch); err != nil {
		return result, fmt.Errorf("invalid branch name %q: %w", request.Branch, err)
	}
	branchRef := "refs/heads/" + request.Branch
	branchCommit, err := gitMust(repo, "rev-parse", "--verify", branchRef+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("branch %q does not exist in the repository: %w", request.Branch, err)
	}
	commit, err := gitMust(repo, "rev-parse", "--verify", request.Commit+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("verified commit %q is not present in the repository: %w", request.Commit, err)
	}
	result.Commit = commit
	if branchCommit != commit {
		return result, fmt.Errorf("branch %q points to %s, not the verified commit %s; merge the reviewed commit or re-verify the branch first", request.Branch, branchCommit, commit)
	}
	expectedMain, err := gitMust(repo, "rev-parse", "--verify", request.ExpectedMain+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("expected main commit %q is not present in the repository: %w", request.ExpectedMain, err)
	}
	if request.Worktree != "" {
		worktree, err := canonicalExistingDir(request.Worktree)
		if err != nil {
			return result, fmt.Errorf("feature worktree is unavailable: %w", err)
		}
		worktreeTop, err := gitMust(worktree, "rev-parse", "--show-toplevel")
		if err != nil {
			return result, fmt.Errorf("feature worktree is not a Git checkout: %w", err)
		}
		worktree, err = canonicalExistingDir(worktreeTop)
		if err != nil {
			return result, err
		}
		branchName, _, _ := runGit(worktree, "symbolic-ref", "--short", "HEAD")
		if branchName != request.Branch {
			return result, fmt.Errorf("feature worktree %s is on %q, not %q", worktree, branchName, request.Branch)
		}
		worktreeHead, err := gitMust(worktree, "rev-parse", "HEAD")
		if err != nil {
			return result, err
		}
		if worktreeHead != commit {
			return result, fmt.Errorf("feature worktree %s is at %s, not the verified commit %s", worktree, worktreeHead, commit)
		}
		status, err := gitMust(worktree, "status", "--porcelain=v1", "--untracked-files=normal")
		if err != nil {
			return result, err
		}
		if status != "" {
			return result, fmt.Errorf("the feature worktree %s is dirty; commit or remove its local changes before merging:\n%s", worktree, status)
		}
	}
	entries, err := listWorktrees(repo)
	if err != nil {
		return result, fmt.Errorf("worktrees could not be inspected: %w", err)
	}
	var mainEntries []worktreeEntry
	for _, entry := range entries {
		if entry.branch == "refs/heads/main" {
			mainEntries = append(mainEntries, entry)
		}
	}
	switch len(mainEntries) {
	case 0:
		return result, errors.New("main is not checked out in any worktree; check out main in a clean worktree before merging")
	case 1:
	default:
		return result, errors.New("main is checked out in more than one worktree; resolve this ambiguity before merging")
	}
	mainWorktree, err := canonicalExistingDir(mainEntries[0].path)
	if err != nil {
		return result, fmt.Errorf("main worktree is unavailable: %w", err)
	}
	if request.MainWorktree != "" {
		requestedMain, err := canonicalExistingDir(request.MainWorktree)
		if err != nil {
			return result, err
		}
		if requestedMain != mainWorktree {
			return result, fmt.Errorf("requested main worktree %s is not the worktree where main is checked out (%s)", requestedMain, mainWorktree)
		}
	}
	result.MainWorktree = mainWorktree

	mergeHeadPath, err := gitPath(mainWorktree, "rev-parse", "--git-path", "MERGE_HEAD")
	if err != nil {
		return result, err
	}
	if _, statErr := os.Stat(mergeHeadPath); statErr == nil {
		return result, fmt.Errorf("%w in the main worktree %s; reconcile or resolve it manually; this operation never replays an uncertain merge", ErrMergeInProgress, mainWorktree)
	}
	status, err := gitMust(mainWorktree, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		return result, err
	}
	if status != "" {
		return result, fmt.Errorf("%w: %s has local changes; leave them untouched and finish or stash them before merging:\n%s", ErrMainDirty, mainWorktree, status)
	}
	mainHead, err := gitMust(mainWorktree, "rev-parse", "HEAD")
	if err != nil {
		return result, err
	}
	result.MainHeadBefore = mainHead
	result.MainHeadAfter = mainHead
	contains, err := commitContained(mainWorktree, commit, mainHead)
	if err != nil {
		return result, err
	}
	if contains {
		result.AlreadyContained = true
		return result, nil
	}
	if mainHead != expectedMain {
		return result, fmt.Errorf("%w: main is at %s but the reviewed main commit was %s; review the new main state before merging", ErrMainChanged, mainHead, expectedMain)
	}
	mergeOutput, code, mergeErr := runGit(mainWorktree, "merge", "--no-ff", "--no-edit", commit)
	if mergeErr != nil || code != 0 {
		// If this operation started a conflicted merge, restore the previously
		// clean main. A merge that predates this call was rejected above.
		mergeHeadPath, pathErr := gitPath(mainWorktree, "rev-parse", "--git-path", "MERGE_HEAD")
		inProgress := pathErr == nil && fileExists(mergeHeadPath)
		if inProgress {
			abortOutput, abortCode, abortErr := runGit(mainWorktree, "merge", "--abort")
			if abortErr != nil || abortCode != 0 {
				return result, fmt.Errorf("%w: merge did not complete and could not be aborted cleanly; reconcile main manually: %s %s", ErrMergeInProgress, mergeOutput, abortOutput)
			}
			return result, fmt.Errorf("%w merging %s into main; main was restored to %s: %s", ErrMergeConflict, commit, mainHead, mergeOutput)
		}
		status, _ := gitMust(mainWorktree, "status", "--porcelain=v1", "--untracked-files=normal")
		if status != "" {
			return result, fmt.Errorf("%w: merge did not complete and left local state; reconcile main manually: %s", ErrMergeInProgress, mergeOutput)
		}
		return result, fmt.Errorf("merge failed without changing main: %s", mergeOutput)
	}
	newHead, err := gitMust(mainWorktree, "rev-parse", "HEAD")
	if err != nil {
		return result, fmt.Errorf("%w: merge command returned success but HEAD could not be read: %v", ErrMergeVerify, err)
	}
	result.MainHeadAfter = newHead
	result.MergeCommit = newHead
	verifiedCommit, err := commitContained(mainWorktree, commit, newHead)
	if err != nil || !verifiedCommit {
		return result, fmt.Errorf("%w: main HEAD %s does not contain the verified commit %s: %v", ErrMergeVerify, newHead, commit, err)
	}
	verifiedBase, err := commitContained(mainWorktree, mainHead, newHead)
	if err != nil || !verifiedBase {
		return result, fmt.Errorf("%w: main HEAD %s does not contain the previous main commit %s: %v", ErrMergeVerify, newHead, mainHead, err)
	}
	postStatus, err := gitMust(mainWorktree, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		return result, err
	}
	if postStatus != "" {
		return result, fmt.Errorf("%w: main became dirty after merge:\n%s", ErrMergeVerify, postStatus)
	}
	result.Merged = true
	return result, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func commitContained(dir, ancestor, descendant string) (bool, error) {
	_, code, err := runGit(dir, "merge-base", "--is-ancestor", ancestor, descendant)
	if code == 0 && err == nil {
		return true, nil
	}
	if code == 1 {
		return false, nil
	}
	output, _, _ := runGit(dir, "merge-base", "--is-ancestor", ancestor, descendant)
	return false, fmt.Errorf("could not check whether %s contains %s: %s", descendant, ancestor, output)
}

// MergeRun persists merge intent before touching Git and records the verified
// outcome or failure. On restart it inspects actual Git state and treats an
// already-contained commit as success without creating a second merge.
func (c *Coordinator) MergeRun(runID string, request MergeRequest) (MergeResult, error) {
	run, err := c.Store.Load(runID)
	if err != nil {
		return MergeResult{}, err
	}
	if run.NoMerge {
		return MergeResult{}, fmt.Errorf("no-merge exception is recorded for this run (%s); main was not changed", run.NoMergeReason)
	}
	if run.Merge.Status == MergeMerged {
		if strings.TrimSpace(request.Commit) != "" && strings.TrimSpace(request.Commit) != strings.TrimSpace(run.Merge.Commit) {
			return MergeResult{}, fmt.Errorf("run is already recorded as merged with commit %s, not %s; refusing to merge again", run.Merge.Commit, request.Commit)
		}
		return MergeResult{
			Repository: run.Repository, MainWorktree: request.MainWorktree,
			Branch: run.Branch, Commit: run.Merge.Commit,
			MainHeadAfter: run.Merge.MainHeadAfter, MergeCommit: run.Merge.MergeCommit,
			AlreadyContained: true,
		}, nil
	}
	if strings.TrimSpace(request.Repository) == "" {
		request.Repository = run.Repository
	}
	if strings.TrimSpace(request.Worktree) == "" {
		request.Worktree = run.Worktree
	}
	if strings.TrimSpace(request.Branch) == "" {
		request.Branch = run.Branch
	}
	if strings.TrimSpace(request.Commit) == "" {
		request.Commit = run.Merge.Commit
	}
	if strings.TrimSpace(request.Commit) == "" {
		return MergeResult{}, errors.New("a verified commit id is required to merge")
	}
	if strings.TrimSpace(request.Repository) == "" {
		return MergeResult{}, errors.New("the run has no repository path; pass --repository or record it on the run")
	}
	if strings.TrimSpace(request.Branch) == "" {
		return MergeResult{}, errors.New("the run has no branch; record it before merging")
	}
	_, err = c.Store.Update(runID, func(run *Run) error {
		run.Merge.Status = MergeMerging
		run.Merge.Commit = request.Commit
		run.Merge.Detail = "merge intent recorded before updating Git"
		run.Merge.UpdatedAt = c.now()
		run.UpdatedAt = c.now()
		return nil
	})
	if err != nil {
		return MergeResult{}, fmt.Errorf("merge intent could not be recorded; Git was not changed: %w", err)
	}
	result, mergeErr := MergeToMain(request)
	status := MergeMerged
	detail := ""
	if mergeErr != nil {
		switch {
		case errors.Is(mergeErr, ErrMergeInProgress), errors.Is(mergeErr, ErrMergeVerify):
			status = MergeUncertain
		case errors.Is(mergeErr, ErrMergeConflict):
			status = MergeConflict
		default:
			status = MergeFailed
		}
		detail = mergeErr.Error()
	} else if result.Merged {
		detail = "merged verified commit into local main; main contains the commit"
	} else if result.AlreadyContained {
		detail = "main already contains the verified commit; no second merge was created"
	}
	_, saveErr := c.Store.Update(runID, func(run *Run) error {
		run.Merge.Status = status
		run.Merge.Commit = result.Commit
		if run.Merge.Commit == "" {
			run.Merge.Commit = request.Commit
		}
		run.Merge.MergeCommit = result.MergeCommit
		run.Merge.MainHeadBefore = result.MainHeadBefore
		run.Merge.MainHeadAfter = result.MainHeadAfter
		run.Merge.Detail = detail
		run.Merge.UpdatedAt = c.now()
		if mergeErr == nil {
			run.Phase = PhaseMerge
		}
		run.UpdatedAt = c.now()
		return nil
	})
	if saveErr != nil {
		if mergeErr != nil {
			return result, fmt.Errorf("%w (and the merge state could not be saved: %v)", mergeErr, saveErr)
		}
		return result, fmt.Errorf("merge completed but the run record could not be updated: %w; do not merge again", saveErr)
	}
	return result, mergeErr
}
