package orchestration

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Coordinator persists orchestration intents and delegates harness operations
// through the adapter boundary. It never starts a second thread for an
// existing, starting or uncertain thread.
type Coordinator struct {
	Store    *Store
	Adapters map[string]Adapter
	Now      func() time.Time
}

func NewCoordinator(store *Store, adapters map[string]Adapter) *Coordinator {
	return &Coordinator{Store: store, Adapters: adapters, Now: time.Now}
}

func (c *Coordinator) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

func (c *Coordinator) adapterFor(harness string) (Adapter, error) {
	if c.Adapters == nil {
		return nil, fmt.Errorf("no harness adapter is configured for %q", harness)
	}
	adapter, ok := c.Adapters[harness]
	if !ok || adapter == nil {
		return nil, fmt.Errorf("no harness adapter is configured for %q; configure a supported adapter instead of substituting another model", harness)
	}
	return adapter, nil
}

func snapshotIdentityMatches(snapshot, requested Identity) bool {
	return snapshot.Harness == requested.Harness && snapshot.Provider == requested.Provider && snapshot.Model == requested.Model
}

var errNoRunStateChange = errors.New("no run state change")

func (c *Coordinator) recordThreadFailure(runID string, role Role, detail string) error {
	_, err := c.Store.Update(runID, func(run *Run) error {
		thread := run.Threads[role]
		switch thread.State {
		case ThreadStarted, ThreadRunning, ThreadCompleted, ThreadStarting, ThreadUncertain:
			return errNoRunStateChange
		}
		thread.Role = role
		thread.State = ThreadFailed
		thread.Detail = detail
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	if errors.Is(err, errNoRunStateChange) {
		return nil
	}
	return err
}

// StartRole starts the role's configured harness only after persisting the
// launch intent. Missing capabilities, identity mismatches, uncertain or
// already-started threads fail closed.
func (c *Coordinator) StartRole(runID string, role Role, req ThreadRequest) (ThreadStartResult, error) {
	run, err := c.Store.Load(runID)
	if err != nil {
		return ThreadStartResult{}, err
	}
	resolved, ok := run.Roles[role]
	if !ok {
		return ThreadStartResult{}, fmt.Errorf("run %s has no %s role snapshot", runID, role)
	}
	identity := resolved.Identity
	if (req.Identity != Identity{}) {
		if err := req.Identity.Validate(); err != nil {
			return ThreadStartResult{}, fmt.Errorf("requested identity is invalid: %w", err)
		}
		if !snapshotIdentityMatches(identity, req.Identity) {
			return ThreadStartResult{}, fmt.Errorf("requested %s identity %s/%s/%s does not match the run snapshot %s/%s/%s", role, req.Identity.Harness, req.Identity.Provider, req.Identity.Model, identity.Harness, identity.Provider, identity.Model)
		}
	}
	thread := run.Threads[role]
	switch thread.State {
	case ThreadStarted, ThreadRunning, ThreadCompleted:
		if thread.ThreadID != "" || thread.State == ThreadCompleted {
			return ThreadStartResult{ThreadID: thread.ThreadID, Started: true, Existing: true, Message: "thread already started; not launching a duplicate"}, nil
		}
	case ThreadStarting, ThreadUncertain:
		return ThreadStartResult{ThreadID: thread.ThreadID, Started: false, Uncertain: true}, fmt.Errorf("the %s harness start is uncertain; inspect the harness and reconcile the run record before retrying", role)
	case ThreadCancelled:
		return ThreadStartResult{ThreadID: thread.ThreadID}, fmt.Errorf("the %s thread was cancelled; resume it or reconcile explicitly rather than starting a duplicate", role)
	}
	adapter, err := c.adapterFor(identity.Harness)
	if err != nil {
		_ = c.recordThreadFailure(runID, role, err.Error())
		return ThreadStartResult{}, err
	}
	capability := adapter.Capability()
	if !capability.Available {
		detail := capability.UnavailableReason
		if strings.TrimSpace(detail) == "" {
			detail = identity.Harness + " adapter is unavailable"
		}
		_ = c.recordThreadFailure(runID, role, detail)
		return ThreadStartResult{}, fmt.Errorf("%s role cannot start: %s", role, detail)
	}
	if !capability.SupportsStart {
		detail := identity.Harness + " adapter: starting a role thread is not supported"
		_ = c.recordThreadFailure(runID, role, detail)
		return ThreadStartResult{}, fmt.Errorf("%s role cannot start: %s", role, detail)
	}
	req.RunID = run.ID
	req.Role = role
	req.Identity = identity

	var existingResult ThreadStartResult
	var transitionErr error
	_, err = c.Store.Update(runID, func(run *Run) error {
		if run.Threads == nil {
			run.Threads = map[Role]ThreadRecord{}
		}
		current := run.Threads[role]
		switch current.State {
		case ThreadStarted, ThreadRunning, ThreadCompleted:
			if current.ThreadID != "" || current.State == ThreadCompleted {
				existingResult = ThreadStartResult{ThreadID: current.ThreadID, Started: true, Existing: true, Message: "thread already started; not launching a duplicate", OutputPath: current.OutputPath}
				return errNoRunStateChange
			}
			transitionErr = fmt.Errorf("the %s thread is recorded as %s without a thread id; reconcile before retrying", role, current.State)
			return errNoRunStateChange
		case ThreadStarting, ThreadUncertain:
			existingResult = ThreadStartResult{ThreadID: current.ThreadID, Started: false, Uncertain: true}
			transitionErr = fmt.Errorf("the %s harness start is in progress or uncertain; inspect the harness and reconcile the run record before retrying", role)
			return errNoRunStateChange
		case ThreadCancelled:
			existingResult = ThreadStartResult{ThreadID: current.ThreadID}
			transitionErr = fmt.Errorf("the %s thread was cancelled; resume it or reconcile explicitly rather than starting a duplicate", role)
			return errNoRunStateChange
		}
		thread := current
		thread.Role = role
		thread.ThreadID = ""
		thread.State = ThreadStarting
		thread.Detail = "launch intent recorded before starting the harness"
		if thread.StartedAt.IsZero() {
			thread.StartedAt = c.now()
		}
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	if errors.Is(err, errNoRunStateChange) {
		return existingResult, transitionErr
	}
	if err != nil {
		return ThreadStartResult{}, fmt.Errorf("the launch intent could not be recorded; no harness was started: %w", err)
	}

	result, startErr := adapter.Start(req)
	uncertain := result.Uncertain
	if startErr != nil {
		var uncertainErr *UncertainStartError
		if errors.As(startErr, &uncertainErr) {
			uncertain = true
		}
	}
	if startErr != nil || uncertain {
		state := ThreadFailed
		if uncertain {
			state = ThreadUncertain
		}
		detailParts := []string{}
		if strings.TrimSpace(result.Message) != "" {
			detailParts = append(detailParts, strings.TrimSpace(result.Message))
		}
		if startErr != nil {
			detailParts = append(detailParts, startErr.Error())
		}
		detail := strings.Join(detailParts, ": ")
		if detail == "" {
			detail = "the harness did not confirm the start"
		}
		_, saveErr := c.Store.Update(runID, func(run *Run) error {
			thread := run.Threads[role]
			thread.Role = role
			thread.ThreadID = result.ThreadID
			thread.OutputPath = result.OutputPath
			thread.State = state
			thread.Detail = detail
			thread.UpdatedAt = c.now()
			run.Threads[role] = thread
			run.UpdatedAt = c.now()
			return nil
		})
		if uncertain {
			wrapped := &UncertainStartError{Message: "harness start is uncertain; reconcile the actual harness state before retrying", Err: startErr}
			if saveErr != nil {
				wrapped.Message += "; the uncertain state could not be saved: " + saveErr.Error()
			}
			return result, wrapped
		}
		if startErr == nil {
			startErr = errors.New(detail)
		}
		if saveErr != nil {
			startErr = fmt.Errorf("%w; the failed state could not be saved: %v", startErr, saveErr)
		}
		return result, startErr
	}
	if !result.Started {
		detail := strings.TrimSpace(result.Message)
		if detail == "" {
			detail = "the harness adapter did not confirm a started thread"
		}
		_, _ = c.Store.Update(runID, func(run *Run) error {
			thread := run.Threads[role]
			thread.Role = role
			thread.State = ThreadFailed
			thread.Detail = detail
			thread.UpdatedAt = c.now()
			run.Threads[role] = thread
			run.UpdatedAt = c.now()
			return nil
		})
		return result, errors.New(detail)
	}
	if strings.TrimSpace(result.ThreadID) == "" {
		_, _ = c.Store.Update(runID, func(run *Run) error {
			thread := run.Threads[role]
			thread.Role = role
			thread.State = ThreadUncertain
			thread.Detail = "the harness reported a start without a thread identifier; reconcile before retrying"
			thread.UpdatedAt = c.now()
			run.Threads[role] = thread
			run.UpdatedAt = c.now()
			return nil
		})
		return result, &UncertainStartError{Message: "the harness reported a start without a usable thread identifier; reconcile before retrying"}
	}
	saved, saveErr := c.Store.Update(runID, func(run *Run) error {
		thread := run.Threads[role]
		thread.Role = role
		thread.ThreadID = result.ThreadID
		thread.OutputPath = result.OutputPath
		thread.ExitCode = nil
		thread.State = ThreadStarted
		thread.Detail = result.Message
		if thread.Detail == "" {
			thread.Detail = "thread started"
		}
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	if saveErr != nil {
		return result, fmt.Errorf("the harness thread %s started but the run record could not be updated: %w; reconcile before retrying", result.ThreadID, saveErr)
	}
	_ = saved
	return result, nil
}

// ReconcileThread records a human- or tool-confirmed actual thread state after
// an uncertain/failed start. It never contacts the harness by itself.
func (c *Coordinator) ReconcileThread(runID string, role Role, state ThreadState, threadID, detail string) error {
	switch state {
	case ThreadStarted, ThreadFailed, ThreadCancelled, ThreadUncertain:
	default:
		return fmt.Errorf("thread reconciliation state %q is not allowed; use started, failed, cancelled or uncertain", state)
	}
	if state == ThreadStarted && strings.TrimSpace(threadID) == "" {
		return errors.New("reconciling a started thread requires its verified harness thread id")
	}
	_, err := c.Store.Update(runID, func(run *Run) error {
		if _, ok := run.Roles[role]; !ok {
			return fmt.Errorf("run %s has no %s role", runID, role)
		}
		thread := run.Threads[role]
		thread.Role = role
		thread.ThreadID = strings.TrimSpace(threadID)
		thread.State = state
		thread.Detail = strings.TrimSpace(detail)
		if thread.StartedAt.IsZero() && state == ThreadStarted {
			thread.StartedAt = c.now()
		}
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	return err
}

func (c *Coordinator) ThreadStatus(runID string, role Role) (ThreadStatus, error) {
	run, err := c.Store.Load(runID)
	if err != nil {
		return ThreadStatus{}, err
	}
	thread, ok := run.Threads[role]
	if !ok || thread.ThreadID == "" {
		return ThreadStatus{}, fmt.Errorf("run %s %s role has no started thread", runID, role)
	}
	resolved, ok := run.Roles[role]
	if !ok {
		return ThreadStatus{}, fmt.Errorf("run %s has no %s role snapshot", runID, role)
	}
	adapter, err := c.adapterFor(resolved.Identity.Harness)
	if err != nil {
		return ThreadStatus{}, err
	}
	capability := adapter.Capability()
	if !capability.Available {
		return ThreadStatus{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsStatus {
		return ThreadStatus{}, fmt.Errorf("%s adapter does not support thread status", resolved.Identity.Harness)
	}
	status, err := adapter.Status(thread.ThreadID)
	if err != nil {
		return status, err
	}
	_, updateErr := c.Store.Update(runID, func(run *Run) error {
		current, ok := run.Threads[role]
		if !ok || current.ThreadID != thread.ThreadID {
			return errNoRunStateChange
		}
		changed := current.State != status.State || current.Detail != status.Detail ||
			(status.OutputPath != "" && current.OutputPath != status.OutputPath) ||
			!sameExitCode(current.ExitCode, status.ExitCode)
		if !changed {
			return errNoRunStateChange
		}
		current.State = status.State
		if status.Detail != "" {
			current.Detail = status.Detail
		}
		if status.OutputPath != "" {
			current.OutputPath = status.OutputPath
		}
		if status.ExitCode != nil {
			code := *status.ExitCode
			current.ExitCode = &code
		}
		current.UpdatedAt = c.now()
		run.Threads[role] = current
		run.UpdatedAt = c.now()
		return nil
	})
	if updateErr != nil && !errors.Is(updateErr, errNoRunStateChange) {
		return status, updateErr
	}
	return status, nil
}

func sameExitCode(first, second *int) bool {
	if first == nil || second == nil {
		return first == second
	}
	return *first == *second
}

func (c *Coordinator) ThreadOutput(runID string, role Role, maxBytes int64) (ThreadOutput, error) {
	run, err := c.Store.Load(runID)
	if err != nil {
		return ThreadOutput{}, err
	}
	thread, ok := run.Threads[role]
	if !ok || thread.ThreadID == "" {
		return ThreadOutput{}, fmt.Errorf("run %s %s role has no started thread", runID, role)
	}
	resolved, ok := run.Roles[role]
	if !ok {
		return ThreadOutput{}, fmt.Errorf("run %s has no %s role snapshot", runID, role)
	}
	adapter, err := c.adapterFor(resolved.Identity.Harness)
	if err != nil {
		return ThreadOutput{}, err
	}
	capability := adapter.Capability()
	if !capability.Available {
		return ThreadOutput{}, errors.New(capability.UnavailableReason)
	}
	provider, ok := adapter.(OutputProvider)
	if !ok {
		return ThreadOutput{}, fmt.Errorf("%s adapter does not expose captured harness output", resolved.Identity.Harness)
	}
	return provider.Output(thread.ThreadID, maxBytes)
}

func (c *Coordinator) CancelRole(runID string, role Role) error {
	run, err := c.Store.Load(runID)
	if err != nil {
		return err
	}
	thread, ok := run.Threads[role]
	if !ok || thread.ThreadID == "" || (thread.State != ThreadStarted && thread.State != ThreadRunning) {
		return fmt.Errorf("run %s %s role has no running thread to cancel", runID, role)
	}
	resolved, ok := run.Roles[role]
	if !ok {
		return fmt.Errorf("run %s has no %s role snapshot", runID, role)
	}
	adapter, err := c.adapterFor(resolved.Identity.Harness)
	if err != nil {
		return err
	}
	capability := adapter.Capability()
	if !capability.Available {
		return errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsCancel {
		return fmt.Errorf("%s adapter does not support cancellation", resolved.Identity.Harness)
	}
	if err := adapter.Cancel(thread.ThreadID); err != nil {
		return err
	}
	_, err = c.Store.Update(runID, func(run *Run) error {
		thread := run.Threads[role]
		thread.State = ThreadCancelled
		thread.Detail = "cancelled"
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	return err
}

func (c *Coordinator) ResumeRole(runID string, role Role, prompt string) (ThreadStartResult, error) {
	return c.ResumeRoleIn(runID, role, prompt, "")
}

func (c *Coordinator) ResumeRoleIn(runID string, role Role, prompt, workingDir string) (ThreadStartResult, error) {
	run, err := c.Store.Load(runID)
	if err != nil {
		return ThreadStartResult{}, err
	}
	thread, ok := run.Threads[role]
	if !ok || thread.ThreadID == "" {
		return ThreadStartResult{}, fmt.Errorf("run %s %s role has no thread to resume", runID, role)
	}
	resolved, ok := run.Roles[role]
	if !ok {
		return ThreadStartResult{}, fmt.Errorf("run %s has no %s role snapshot", runID, role)
	}
	adapter, err := c.adapterFor(resolved.Identity.Harness)
	if err != nil {
		return ThreadStartResult{}, err
	}
	capability := adapter.Capability()
	if !capability.Available {
		return ThreadStartResult{}, errors.New(capability.UnavailableReason)
	}
	if !capability.SupportsStatus {
		return ThreadStartResult{}, fmt.Errorf("%s adapter cannot verify existing thread status; refusing to resume from stale run state", resolved.Identity.Harness)
	}
	// Always refresh the actual adapter status instead of trusting a possibly
	// stale run-record ThreadStarted value.
	fresh, err := adapter.Status(thread.ThreadID)
	if err != nil {
		return ThreadStartResult{}, fmt.Errorf("could not verify %s role thread status before resuming: %w; reconcile instead of starting a duplicate", role, err)
	}
	_, refreshErr := c.Store.Update(runID, func(run *Run) error {
		current, ok := run.Threads[role]
		if !ok || current.ThreadID != thread.ThreadID || current.State != thread.State {
			// Another start/resume/cancel transition changed the record after
			// this status check began. Never let a stale status observation
			// overwrite (and reopen) a starting/started transition.
			return errNoRunStateChange
		}
		changed := current.State != fresh.State || current.Detail != fresh.Detail ||
			(fresh.OutputPath != "" && current.OutputPath != fresh.OutputPath) ||
			!sameExitCode(current.ExitCode, fresh.ExitCode)
		if !changed {
			return errNoRunStateChange
		}
		current.State = fresh.State
		if fresh.Detail != "" {
			current.Detail = fresh.Detail
		}
		if fresh.OutputPath != "" {
			current.OutputPath = fresh.OutputPath
		}
		if fresh.ExitCode != nil {
			code := *fresh.ExitCode
			current.ExitCode = &code
		}
		current.UpdatedAt = c.now()
		run.Threads[role] = current
		run.UpdatedAt = c.now()
		return nil
	})
	if refreshErr != nil && !errors.Is(refreshErr, errNoRunStateChange) {
		return ThreadStartResult{}, fmt.Errorf("could not record refreshed %s thread status: %w; not resuming", role, refreshErr)
	}
	switch fresh.State {
	case ThreadRunning, ThreadStarted:
		return ThreadStartResult{
			ThreadID: thread.ThreadID, Started: true, Existing: true,
			Message: "thread is already active; not launching a duplicate", OutputPath: fresh.OutputPath,
		}, nil
	case ThreadStarting:
		return ThreadStartResult{ThreadID: thread.ThreadID, Uncertain: true}, fmt.Errorf("the %s thread is still starting; reconcile before resuming", role)
	case ThreadUncertain:
		return ThreadStartResult{ThreadID: thread.ThreadID, Uncertain: true}, fmt.Errorf("the %s thread state is uncertain; reconcile before resuming", role)
	case ThreadUnknown:
		return ThreadStartResult{}, fmt.Errorf("the %s thread state is unknown; reconcile actual harness state before resuming", role)
	case ThreadCompleted, ThreadFailed, ThreadCancelled:
	default:
		return ThreadStartResult{}, fmt.Errorf("cannot resume %s thread in unexpected state %q; reconcile", role, fresh.State)
	}
	if !capability.SupportsResume {
		return ThreadStartResult{}, fmt.Errorf("%s adapter does not support resuming threads", resolved.Identity.Harness)
	}
	if strings.TrimSpace(workingDir) == "" {
		workingDir = run.Worktree
	}
	req := ThreadRequest{
		RunID: run.ID, Role: role, Identity: resolved.Identity, ThreadID: thread.ThreadID,
		WorkingDir: workingDir, Prompt: strings.TrimSpace(prompt),
	}
	var existingResult ThreadStartResult
	var transitionErr error
	_, err = c.Store.Update(runID, func(run *Run) error {
		current := run.Threads[role]
		if current.ThreadID == "" {
			transitionErr = fmt.Errorf("run %s %s role has no thread to resume", runID, role)
			return errNoRunStateChange
		}
		switch current.State {
		case ThreadStarted, ThreadRunning:
			existingResult = ThreadStartResult{ThreadID: current.ThreadID, Started: true, Existing: true, Message: "thread is already active; not launching a duplicate", OutputPath: current.OutputPath}
			return errNoRunStateChange
		case ThreadStarting, ThreadUncertain:
			existingResult = ThreadStartResult{ThreadID: current.ThreadID, Uncertain: true}
			transitionErr = fmt.Errorf("the %s thread state is changing or uncertain; reconcile before resuming", role)
			return errNoRunStateChange
		}
		current.State = ThreadStarting
		current.Detail = "resume intent recorded before resuming the harness"
		current.UpdatedAt = c.now()
		run.Threads[role] = current
		run.UpdatedAt = c.now()
		return nil
	})
	if errors.Is(err, errNoRunStateChange) {
		return existingResult, transitionErr
	}
	if err != nil {
		return ThreadStartResult{}, fmt.Errorf("the resume intent could not be recorded; the harness was not resumed: %w", err)
	}
	result, resumeErr := adapter.Resume(req)
	uncertain := result.Uncertain
	if resumeErr != nil {
		var uncertainErr *UncertainStartError
		if errors.As(resumeErr, &uncertainErr) {
			uncertain = true
		}
	}
	if resumeErr != nil || uncertain {
		state := ThreadFailed
		if uncertain {
			state = ThreadUncertain
		}
		detailParts := []string{}
		if strings.TrimSpace(result.Message) != "" {
			detailParts = append(detailParts, strings.TrimSpace(result.Message))
		}
		if resumeErr != nil {
			detailParts = append(detailParts, resumeErr.Error())
		}
		detail := strings.Join(detailParts, ": ")
		if detail == "" {
			detail = "the harness did not confirm the resume"
		}
		_, saveErr := c.Store.Update(runID, func(run *Run) error {
			thread := run.Threads[role]
			thread.State = state
			thread.Detail = detail
			thread.UpdatedAt = c.now()
			run.Threads[role] = thread
			run.UpdatedAt = c.now()
			return nil
		})
		if uncertain {
			wrapped := &UncertainStartError{Message: "harness resume is uncertain; reconcile the actual harness state before retrying", Err: resumeErr}
			if saveErr != nil {
				wrapped.Message += "; the uncertain state could not be saved: " + saveErr.Error()
			}
			return result, wrapped
		}
		if resumeErr == nil {
			resumeErr = errors.New(detail)
		}
		return result, resumeErr
	}
	if !result.Started || strings.TrimSpace(result.ThreadID) == "" {
		_, _ = c.Store.Update(runID, func(run *Run) error {
			thread := run.Threads[role]
			thread.State = ThreadUncertain
			thread.Detail = "the harness did not confirm the resumed thread; reconcile before retrying"
			thread.UpdatedAt = c.now()
			run.Threads[role] = thread
			run.UpdatedAt = c.now()
			return nil
		})
		return result, &UncertainStartError{Message: "the harness did not confirm the resumed thread; reconcile before retrying"}
	}
	_, err = c.Store.Update(runID, func(run *Run) error {
		thread := run.Threads[role]
		thread.ThreadID = result.ThreadID
		thread.OutputPath = result.OutputPath
		thread.ExitCode = nil
		thread.State = ThreadStarted
		thread.Detail = result.Message
		if thread.Detail == "" {
			thread.Detail = "thread resumed"
		}
		thread.UpdatedAt = c.now()
		run.Threads[role] = thread
		run.UpdatedAt = c.now()
		return nil
	})
	if err != nil {
		return result, fmt.Errorf("the harness thread %s resumed but the run record could not be updated: %w; reconcile before retrying", result.ThreadID, err)
	}
	return result, nil
}

func (c *Coordinator) AcceptEvidence(runID string, evidence Evidence) (Evidence, error) {
	evidence.Kind = strings.TrimSpace(evidence.Kind)
	evidence.Summary = strings.TrimSpace(evidence.Summary)
	if evidence.Kind == "" {
		return Evidence{}, errors.New("evidence kind is required")
	}
	if evidence.Summary == "" {
		return Evidence{}, errors.New("evidence summary is required")
	}
	if evidence.Role != "" {
		parsed, err := ParseRole(string(evidence.Role))
		if err != nil {
			return Evidence{}, err
		}
		evidence.Role = parsed
	}
	evidence.Accepted = true
	if evidence.RecordedAt.IsZero() {
		evidence.RecordedAt = c.now()
	}
	_, err := c.Store.Update(runID, func(run *Run) error {
		run.Evidence = append(run.Evidence, evidence)
		run.UpdatedAt = c.now()
		return nil
	})
	if err != nil {
		return Evidence{}, err
	}
	return evidence, nil
}

func (c *Coordinator) SetPhase(runID string, phase Phase) error {
	if !validPhase(phase) {
		return fmt.Errorf("invalid run phase %q", phase)
	}
	_, err := c.Store.Update(runID, func(run *Run) error {
		run.Phase = phase
		run.UpdatedAt = c.now()
		return nil
	})
	return err
}

func (c *Coordinator) RecordNoMerge(runID, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("a no-merge exception requires the user's explicit reason")
	}
	_, err := c.Store.Update(runID, func(run *Run) error {
		run.NoMerge = true
		run.NoMergeReason = reason
		run.Merge.Status = MergeNoMerge
		run.Merge.Detail = reason
		run.Merge.UpdatedAt = c.now()
		run.UpdatedAt = c.now()
		return nil
	})
	return err
}
