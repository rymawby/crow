package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/cardcreation"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

func intakeSessionLockKey(view sessions.SessionView) string {
	if view.Intake != nil && strings.TrimSpace(view.Intake.ProvisionalKey) != "" {
		return strings.TrimSpace(view.Intake.ProvisionalKey)
	}
	return strings.TrimSpace(view.Key)
}

// intakeSessionLockPath returns a deterministic path keyed by the canonical
// host root and session identity. safeio.LockFile maps it into the process-wide
// temporary lock directory, so no sidecar is written beside notes or journal
// records.
func intakeSessionLockPath(hostRoot, sessionKey string) (string, error) {
	directory := strings.TrimSpace(hostRoot)
	if directory == "" {
		return "", errors.New("a session host root is required to lock intake creation")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", fmt.Errorf("the intake session lock path could not be resolved: %w", err)
	}
	absolute = filepath.Clean(absolute)
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return "", errors.New("a provisional session identity is required to lock intake creation")
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(absolute, fmt.Sprintf("session-%x.lock", sum[:16])), nil
}

func pickIntakeFlag(values ...struct{ name, value string }) (string, error) {
	chosen, chosenName := "", ""
	for _, item := range values {
		trimmed := strings.TrimSpace(item.value)
		if trimmed == "" {
			continue
		}
		if chosen != "" && trimmed != chosen {
			return "", fmt.Errorf("%s and %s disagree", chosenName, item.name)
		}
		if chosen == "" {
			chosen, chosenName = trimmed, item.name
		}
	}
	return chosen, nil
}

func parseIntakeIntent(raw string) (agentboard.IntakeKind, string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", "other":
		return agentboard.IntakeOther, "other", nil
	case "specification", "spec":
		return agentboard.IntakeSpecification, "specification", nil
	case "implementation", "implement":
		return agentboard.IntakeImplementation, "implementation", nil
	default:
		return 0, "", fmt.Errorf("unknown intake intent %q; choose other, specification or implementation", raw)
	}
}

func parseIntakeRevision(raw string) (safeio.Revision, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return safeio.Revision{}, errors.New("the reviewed board revision is required")
	}
	if len(value) != 64 {
		return safeio.Revision{}, errors.New("the reviewed board revision must be a SHA-256 hex digest")
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return safeio.Revision{}, errors.New("the reviewed board revision is not valid hex")
	}
	var revision safeio.Revision
	copy(revision[:], decoded)
	if revision.String() != value {
		return safeio.Revision{}, errors.New("the reviewed board revision is not in canonical form")
	}
	if revision == (safeio.Revision{}) {
		return safeio.Revision{}, errors.New("the reviewed board revision is required")
	}
	return revision, nil
}

func validateIntakeBoardProject(text, expectedProject string) error {
	boardProject, err := agentboard.BoardProject(text)
	if err != nil {
		return fmt.Errorf("the authenticated session board project metadata is invalid: %w", err)
	}
	if boardProject != expectedProject {
		return fmt.Errorf("the board project %q does not match the intake session project %q; review the board and retry", boardProject, expectedProject)
	}
	return nil
}

func resolveIntakeColumn(opID, boardPath string, expected safeio.Revision, title, request string, intent agentboard.IntakeKind, project, columnTitle string, ordinal int, record *agentboard.IntakeRecord) (int, error) {
	if record != nil {
		if record.Project != project {
			return 0, fmt.Errorf("%w: operation %s was created with project %q and cannot be reused with project %q", agentboard.ErrIntakeOperationConflict, opID, record.Project, project)
		}
		if record.Phase == agentboard.IntakePhaseCompleted {
			// Completed creation is idempotent. Retrying association must not
			// depend on the current board revision or column ordinal, which may
			// have changed or become unreadable after the card was created.
			return record.ColumnID, nil
		}
		matches := record.OperationID == opID &&
			sameIntakePath(record.BoardPath, boardPath) &&
			record.BoardRevision == expected &&
			record.Title == title &&
			record.Request == request &&
			record.Intent == intent &&
			record.Project == project &&
			record.ColumnTitle == columnTitle
		if !matches {
			return 0, fmt.Errorf("%w: operation %s is bound to a different intake request", agentboard.ErrIntakeOperationConflict, opID)
		}
		switch record.Phase {
		case agentboard.IntakePhaseCreating, agentboard.IntakePhaseUncertain:
			// Journal.Create fails closed on these phases without reviewing or
			// mutating disk; no ordinal lookup can make them safe to retry.
			return record.ColumnID, nil
		}
		snapshot, err := safeio.Read(boardPath)
		if err != nil {
			return 0, fmt.Errorf("the authenticated session board could not be read: %w", err)
		}
		if snapshot.Revision != expected {
			return 0, fmt.Errorf("the board changed since revision %s was reviewed: %w", expected.String(), safeio.ErrChanged)
		}
		if err := validateIntakeBoardProject(snapshot.Text, record.Project); err != nil {
			return 0, err
		}
		if !markdown.IsKanbanBoard(snapshot.Text) {
			return 0, errors.New("the authenticated session board lacks an Obsidian Kanban board marker")
		}
		board := markdown.ParseBoard(snapshot.Text)
		if ordinal < 1 || ordinal > len(board.Columns) {
			return 0, fmt.Errorf("column %d no longer exists in the recorded board (the board has %d column(s))", ordinal, len(board.Columns))
		}
		column := board.Columns[ordinal-1]
		if column.ID != record.ColumnID || column.Title != record.ColumnTitle {
			return 0, fmt.Errorf("column %d %q does not match the recorded intake column", ordinal, column.Title)
		}
		return record.ColumnID, nil
	}

	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return 0, fmt.Errorf("the authenticated session board could not be read: %w", err)
	}
	if snapshot.Revision != expected {
		return 0, fmt.Errorf("the board changed since revision %s was reviewed: %w", expected.String(), safeio.ErrChanged)
	}
	if err := validateIntakeBoardProject(snapshot.Text, project); err != nil {
		return 0, err
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return 0, errors.New("the authenticated session board lacks an Obsidian Kanban board marker")
	}
	board := markdown.ParseBoard(snapshot.Text)
	if ordinal < 1 || ordinal > len(board.Columns) {
		return 0, fmt.Errorf("column %d does not exist; the board has %d column(s)", ordinal, len(board.Columns))
	}
	column := board.Columns[ordinal-1]
	if column.Title != columnTitle {
		return 0, fmt.Errorf("column %d is %q, not %q", ordinal, column.Title, columnTitle)
	}
	return column.ID, nil
}

func associateIntakeSession(client *sessions.Client, requestedKey string, result agentboard.IntakeResult, title string, ordinal int, boardPath, project string) (string, error) {
	response, err := client.Do(sessions.Request{
		Op:          "associate-note",
		Key:         requestedKey,
		NotePath:    result.NotePath,
		CardKey:     result.CardKey,
		ColumnKey:   result.ColumnKey,
		BoardColumn: ordinal,
		Title:       title,
		Project:     project,
		BoardPath:   boardPath,
	})
	if err != nil {
		return "", fmt.Errorf("the card and note were created, but association with the session host failed: %w", err)
	}
	if response.Error != "" {
		return "", fmt.Errorf("the card and note were created, but association with the session host failed: %s", response.Error)
	}
	noteKey := sessions.NoteKey(result.NotePath)
	lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: noteKey})
	if err != nil {
		return "", fmt.Errorf("the card and note were created, but confirming association with the session host failed: %w", err)
	}
	if lookup.Error != "" {
		return "", fmt.Errorf("the card and note were created, but confirming association with the session host failed: %s", lookup.Error)
	}
	if lookup.Session == nil || lookup.Session.Intake == nil || !lookup.Session.Intake.Associated ||
		!sameIntakePath(lookup.Session.NotePath, result.NotePath) {
		return "", errors.New("the card and note were created, but the session host did not confirm association with the new note")
	}
	if strings.TrimSpace(lookup.Session.Project) != strings.TrimSpace(project) {
		return "", fmt.Errorf("the card and note were created, but the session host project %q does not match project %q", lookup.Session.Project, project)
	}
	if strings.TrimSpace(lookup.Session.Key) != "" {
		return lookup.Session.Key, nil
	}
	return noteKey, nil
}

func cardIntakeCreate(args []string, env Env, h *host.Host) int {
	flags := flag.NewFlagSet("card intake-create", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	session := flags.String("session", strings.TrimSpace(env.Getenv("CROW_SESSION_KEY")), "authenticated provisional intake session key")
	board := flags.String("board", strings.TrimSpace(env.Getenv("CROW_BOARD_PATH")), "expected board path (must match the session board)")
	operationKey := flags.String("operation-key", "", "stable idempotency key for this intake creation")
	operationAlias := flags.String("operation-id", "", "alias for --operation-key")
	operationAlias2 := flags.String("operation", "", "alias for --operation-key")
	revision := flags.String("revision", "", "explicit reviewed board revision")
	revisionAlias := flags.String("board-revision", "", "alias for --revision")
	column := flags.String("column", "", "one-based reviewed column ordinal")
	columnAlias := flags.String("column-ordinal", "", "alias for --column")
	columnTitle := flags.String("column-title", "", "explicit reviewed column heading title")
	title := flags.String("title", "", "card and note title")
	intentFlag := flags.String("intent", "other", "intake classification: other, specification or implementation")
	requestFlag := flags.String("request", "", "optional initial request confirmation (must match the authenticated session)")
	_ = flags.String("journal", "", "accepted for compatibility; the host-root per-session journal is authoritative")
	asJSON := flags.Bool("json", false, "print JSON")
	flagArgs, positionals := splitArgs(flags, args)
	if err := flags.Parse(flagArgs); err != nil {
		return fail(env, err)
	}
	if len(positionals) != 0 {
		return fail(env, errors.New("card intake-create accepts flags only"))
	}
	opKey, err := pickIntakeFlag(
		struct{ name, value string }{"--operation-key", *operationKey},
		struct{ name, value string }{"--operation-id", *operationAlias},
		struct{ name, value string }{"--operation", *operationAlias2},
	)
	if err != nil {
		return fail(env, err)
	}
	if opKey == "" {
		return fail(env, errors.New("a stable --operation-key is required so retries are idempotent"))
	}
	if err := validateIntakeOperationKey(opKey); err != nil {
		return fail(env, err)
	}
	revisionValue, err := pickIntakeFlag(
		struct{ name, value string }{"--revision", *revision},
		struct{ name, value string }{"--board-revision", *revisionAlias},
	)
	if err != nil {
		return fail(env, err)
	}
	expected, err := parseIntakeRevision(revisionValue)
	if err != nil {
		return fail(env, err)
	}
	if strings.TrimSpace(*session) == "" {
		return fail(env, errors.New("a session key is required (use --session or CROW_SESSION_KEY)"))
	}
	columnValue, err := pickIntakeFlag(
		struct{ name, value string }{"--column", *column},
		struct{ name, value string }{"--column-ordinal", *columnAlias},
	)
	if err != nil {
		return fail(env, err)
	}
	if columnValue == "" {
		return fail(env, errors.New("an explicit reviewed --column ordinal is required"))
	}
	ordinal, err := strconv.Atoi(columnValue)
	if err != nil || ordinal < 1 {
		return fail(env, errors.New("--column must be a one-based column ordinal"))
	}
	columnHeading := strings.TrimSpace(*columnTitle)
	if columnHeading == "" {
		return fail(env, errors.New("an explicit reviewed --column-title is required"))
	}
	normalizedTitle, err := cardcreation.ValidateTitle(*title)
	if err != nil {
		return fail(env, err)
	}
	intent, intentLabel, err := parseIntakeIntent(*intentFlag)
	if err != nil {
		return fail(env, err)
	}

	context, err := lookupIntakeSession(env, *session, *board)
	if err != nil {
		return fail(env, err)
	}
	if *requestFlag != "" && *requestFlag != context.request {
		return fail(env, errors.New("--request does not match the initial request recorded in the authenticated session"))
	}
	lockKey := intakeSessionLockKey(context.view)
	if lockKey == "" {
		lockKey = strings.TrimSpace(*session)
	}
	// Lock by canonical host identity, not by caller-selectable journal
	// directory or operation key: every invocation for one provisional session
	// shares the same host-root claim and lock.
	lockRoot, err := canonicalIntakeHostRoot(env)
	if err != nil {
		return fail(env, err)
	}
	lockPath, err := intakeSessionLockPath(lockRoot, lockKey)
	if err != nil {
		return fail(env, err)
	}
	unlock, err := safeio.LockFile(lockPath)
	if err != nil {
		return fail(env, fmt.Errorf("the intake session lock is unavailable: %w", err))
	}
	defer unlock()

	// Another invocation for the same provisional session may have created or
	// associated a note while this one waited. Recheck host state under the
	// lock before deciding whether creation is still allowed.
	context, err = lookupIntakeSession(env, *session, *board)
	if err != nil {
		return fail(env, fmt.Errorf("the authenticated intake session could not be rechecked under the lock: %w", err))
	}
	if *requestFlag != "" && *requestFlag != context.request {
		return fail(env, errors.New("--request does not match the initial request recorded in the authenticated session"))
	}
	lockedKey := intakeSessionLockKey(context.view)
	if lockedKey == "" {
		lockedKey = strings.TrimSpace(*session)
	}
	if lockedKey != lockKey {
		return fail(env, errors.New("the provisional intake session identity changed while acquiring its ownership lock"))
	}
	sessionHash, err := intakeSessionHash(lockKey)
	if err != nil {
		return fail(env, err)
	}
	if err := ensureIntakeHostRoot(lockRoot); err != nil {
		return fail(env, err)
	}
	claimPath, journalDir, err := intakeOwnedSessionPaths(lockRoot, sessionHash)
	if err != nil {
		return fail(env, err)
	}
	requestHash, err := intakeClaimRequestHash(context.boardPath, expected, ordinal, columnHeading, normalizedTitle, context.request, intentLabel)
	if err != nil {
		return fail(env, err)
	}
	claim, claimExists, err := readIntakeSessionClaim(claimPath)
	if err != nil {
		return fail(env, err)
	}
	if claimExists {
		if err := verifyIntakeSessionClaim(claim, sessionHash, opKey, journalDir, requestHash, context.view.Intake.Associated); err != nil {
			return fail(env, err)
		}
	} else {
		if context.view.Intake.Associated {
			return fail(env, fmt.Errorf("the intake session is already associated with note %s but has no durable host-root ownership claim; refusing to create another card", context.view.NotePath))
		}
		// Validate the reviewed board, its project and exact column before
		// claiming, but do not create any journal directory or record until
		// the claim is durable.
		if _, err := resolveIntakeColumn(opKey, context.boardPath, expected, normalizedTitle, context.request, intent, context.project, columnHeading, ordinal, nil); err != nil {
			return fail(env, err)
		}
		claim = intakeSessionClaim{
			Version:     intakeSessionClaimVersion,
			SessionHash: sessionHash,
			OperationID: opKey,
			JournalDir:  journalDir,
			RequestHash: requestHash,
		}
		if err := writeIntakeSessionClaim(claimPath, claim); err != nil {
			existing, exists, rereadErr := readIntakeSessionClaim(claimPath)
			if rereadErr == nil && exists {
				if verifyErr := verifyIntakeSessionClaim(existing, sessionHash, opKey, journalDir, requestHash, context.view.Intake.Associated); verifyErr != nil {
					return fail(env, verifyErr)
				}
			} else {
				return fail(env, fmt.Errorf("the intake session ownership claim could not be persisted: %w", err))
			}
		}
	}
	// The host-root claim is durable before any journal path is created. The
	// journal is namespaced by session hash under that fixed host root; caller
	// --journal/CROW_INTAKE_JOURNAL values cannot redirect or split it.
	if err := ensurePrivateIntakeDirectory(filepath.Join(lockRoot, "intake-journal")); err != nil {
		return fail(env, fmt.Errorf("the intake journal is unavailable: %w", err))
	}
	if err := ensurePrivateIntakeDirectory(journalDir); err != nil {
		return fail(env, fmt.Errorf("the intake journal is unavailable: %w", err))
	}
	journal, err := agentboard.NewIntakeJournal(journalDir)
	if err != nil {
		return fail(env, fmt.Errorf("the intake journal is unavailable: %w", err))
	}
	contextRequest := context.request
	var existingRecord *agentboard.IntakeRecord
	record, lookupErr := journal.Lookup(opKey)
	if lookupErr == nil {
		existingRecord = &record
	} else if !errors.Is(lookupErr, os.ErrNotExist) {
		return fail(env, fmt.Errorf("the intake journal could not be read: %w", lookupErr))
	}
	if context.view.Intake.Associated {
		if existingRecord == nil || existingRecord.Phase != agentboard.IntakePhaseCompleted ||
			existingRecord.Result == nil || !sameIntakePath(existingRecord.Result.NotePath, context.view.NotePath) {
			return fail(env, fmt.Errorf("the intake session is already associated with note %s; refusing to create another card", context.view.NotePath))
		}
	}
	columnID, err := resolveIntakeColumn(opKey, context.boardPath, expected, normalizedTitle, contextRequest, intent, context.project, columnHeading, ordinal, existingRecord)
	if err != nil {
		return fail(env, err)
	}
	result, createErr := journal.Create(agentboard.IntakeCreateRequest{
		OperationID: opKey,
		BoardPath:   context.boardPath,
		ColumnID:    columnID,
		Expected:    expected,
		Title:       normalizedTitle,
		Request:     contextRequest,
		Intent:      intent,
		Project:     context.project,
		Now:         env.Now(),
		Guard:       h.GuardAgentBoard,
	})
	if createErr != nil {
		if *asJSON {
			payload := map[string]any{"operationID": opKey, "boardPath": context.boardPath, "error": createErr.Error()}
			if result.OperationID != "" {
				payload["notePath"] = result.NotePath
				payload["cardKey"] = result.CardKey
				payload["columnKey"] = result.ColumnKey
				payload["associated"] = false
			}
			output(env, payload)
		}
		return fail(env, fmt.Errorf("intake creation failed: %w", createErr))
	}

	associatedKey := context.view.Key
	associated := false
	associationErr := error(nil)
	if sessionKey, err := associateIntakeSession(context.client, context.key, result, normalizedTitle, ordinal, context.boardPath, context.project); err != nil {
		associationErr = err
	} else {
		associated = true
		if strings.TrimSpace(sessionKey) != "" {
			associatedKey = sessionKey
		}
	}

	payload := map[string]any{
		"operationID":   result.OperationID,
		"boardPath":     result.BoardPath,
		"boardRevision": result.BoardRevision.String(),
		"columnID":      result.ColumnID,
		"columnOrdinal": ordinal,
		"columnTitle":   columnHeading,
		"columnKey":     result.ColumnKey,
		"cardKey":       result.CardKey,
		"itemID":        result.ItemID,
		"title":         normalizedTitle,
		"notePath":      result.NotePath,
		"noteName":      result.NoteName,
		"intent":        intentLabel,
		"sessionKey":    associatedKey,
		"associated":    associated,
	}
	if result.Project != "" {
		payload["project"] = result.Project
	}
	if associationErr != nil {
		payload["error"] = associationErr.Error()
		if *asJSON {
			output(env, payload)
		}
		return fail(env, fmt.Errorf("%w; the card and note are journaled as operation %q, retry with the same --operation-key to retry association", associationErr, opKey))
	}
	if *asJSON {
		output(env, payload)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Created %s in column %d (%s) on %s and associated session %s.\n", result.NotePath, ordinal, columnHeading, result.BoardPath, associatedKey)
	return 0
}
