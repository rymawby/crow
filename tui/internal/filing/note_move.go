package filing

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"crow/tui/internal/capture"
	"crow/tui/internal/cardcreation"
	"crow/tui/internal/frontmatter"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

const (
	CollisionReplace = "replace"
	CollisionMerge   = "merge"
	CollisionNew     = "new"
)

// NoteCollisionError asks the caller to choose Replace, Merge, Create new or
// cancel before a Crow-owned Inbox note moves onto an existing destination.
type NoteCollisionError struct {
	SourcePath      string
	DestinationPath string
	ExistingContent string
	IncomingContent string
}

func (e *NoteCollisionError) Error() string {
	return "a note already exists at " + e.DestinationPath + "; choose Replace, Merge, Create new or cancel"
}

// MergeChoice is one differing front matter value requiring an explicit user
// decision during a merge collision.
type MergeChoice struct {
	Key      string
	Existing string
	Incoming string
}

type MergeResolutionError struct {
	Choices []MergeChoice
}

func (e *MergeResolutionError) Error() string {
	keys := make([]string, 0, len(e.Choices))
	for _, choice := range e.Choices {
		keys = append(keys, choice.Key)
	}
	return "resolve differing front matter values before merging: " + strings.Join(keys, ", ")
}

// MoveOptions controls collision handling and provides deterministic test
// hooks for failure/concurrency injection.
type MoveOptions struct {
	Collision       string
	MergeResolver   func(key, existing, incoming string) (string, error)
	BeforeLinkWrite func(path string)
	BeforeBoardSave func() error
}

// MoveFrontMatterDiff lists differing or one-sided keys between existing and
// incoming note content.
func MoveFrontMatterDiff(existingText, incomingText string) ([]MergeChoice, error) {
	existing, err := frontmatter.Parse(existingText)
	if err != nil {
		return nil, err
	}
	incoming, err := frontmatter.Parse(incomingText)
	if err != nil {
		return nil, err
	}
	keys := frontmatter.Diff(existing.Fields, incoming.Fields)
	existingMap := map[string]*frontmatter.Field{}
	for index := range existing.Fields {
		field := existing.Fields[index]
		existingMap[field.Key] = &field
	}
	incomingMap := map[string]*frontmatter.Field{}
	for index := range incoming.Fields {
		field := incoming.Fields[index]
		incomingMap[field.Key] = &field
	}
	choices := make([]MergeChoice, 0, len(keys))
	for _, key := range keys {
		choice := MergeChoice{Key: key}
		if field := existingMap[key]; field != nil {
			choice.Existing = frontmatter.Display(field.Node)
		}
		if field := incomingMap[key]; field != nil {
			choice.Incoming = frontmatter.Display(field.Node)
		}
		choices = append(choices, choice)
	}
	return choices, nil
}

// MergeNoteContent combines front matter resolving each differing key through
// resolver, then orders existing body, a Markdown horizontal rule and incoming
// body.
func MergeNoteContent(existingText, incomingText string, resolver func(key, existing, incoming string) (string, error)) (string, error) {
	existing, err := frontmatter.Parse(existingText)
	if err != nil {
		return "", fmt.Errorf("existing destination front matter: %w", err)
	}
	incoming, err := frontmatter.Parse(incomingText)
	if err != nil {
		return "", fmt.Errorf("incoming note front matter: %w", err)
	}
	choices, err := MoveFrontMatterDiff(existingText, incomingText)
	if err != nil {
		return "", err
	}
	if len(choices) > 0 && resolver == nil {
		return "", &MergeResolutionError{Choices: choices}
	}
	incomingByKey := map[string]*frontmatter.Field{}
	for index := range incoming.Fields {
		field := incoming.Fields[index]
		incomingByKey[field.Key] = &field
	}
	processed := map[string]bool{}
	var fields []frontmatter.Field
	for _, existingField := range existing.Fields {
		incomingField, ok := incomingByKey[existingField.Key]
		if !ok {
			fields = append(fields, existingField)
			continue
		}
		processed[existingField.Key] = true
		if frontmatter.Equal(existingField.Node, incomingField.Node) {
			fields = append(fields, existingField)
			continue
		}
		existingText := frontmatter.Display(existingField.Node)
		incomingText := frontmatter.Display(incomingField.Node)
		chosen, resolveErr := resolver(existingField.Key, existingText, incomingText)
		if resolveErr != nil {
			return "", resolveErr
		}
		switch chosen {
		case existingText:
			fields = append(fields, existingField)
		case incomingText:
			fields = append(fields, frontmatter.Field{Key: existingField.Key, Node: incomingField.Node})
		default:
			fields = append(fields, frontmatter.Field{Key: existingField.Key, Node: frontmatter.ParseValue(chosen)})
		}
	}
	for _, incomingField := range incoming.Fields {
		if processed[incomingField.Key] {
			continue
		}
		fields = append(fields, incomingField)
	}
	existingBody := strings.TrimRight(strings.ReplaceAll(existing.Body, "\r\n", "\n"), "\n")
	incomingBody := strings.TrimLeft(strings.ReplaceAll(incoming.Body, "\r\n", "\n"), "\n")
	body := existingBody + "\n\n---\n\n" + incomingBody
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return frontmatter.Encode(fields, body)
}

func inboxItemOwnsNote(ws *workspace.Workspace, item capture.Item) bool {
	if strings.TrimSpace(item.NotePath) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(item.NoteKind)) {
	case "crow":
		return true
	case "existing":
		return false
	}
	// Older records without noteKind are treated as existing (never moved) if
	// they look like a vault note; only paths inside the configured capture or
	// application folder are conservatively treated as Crow-owned.
	path := boardIdentityPath(item.NotePath)
	candidates := []string{}
	if ws != nil {
		if strings.TrimSpace(ws.CaptureFolder) != "" {
			candidates = append(candidates, ws.CaptureFolder)
		}
	}
	for _, folder := range candidates {
		identity := boardIdentityPath(folder)
		if strings.HasPrefix(path, identity+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func planInboxNoteMove(ws *workspace.Workspace, item capture.Item, boardPath string, options MoveOptions) (*capture.PendingNoteMove, string, error) {
	if !inboxItemOwnsNote(ws, item) {
		text, err := boardTaskText(item)
		return nil, text, err
	}
	sourcePath, err := canonicalBoardPath(item.NotePath)
	if err != nil {
		return nil, "", err
	}
	sourceSnapshot, err := safeio.Read(sourcePath)
	if err != nil {
		return nil, "", fmt.Errorf("the Inbox note could not be read: %w", err)
	}
	boardDir := filepath.Dir(boardPath)
	base := filepath.Base(sourcePath)
	destination := filepath.Join(boardDir, base)
	if boardIdentityPath(sourcePath) == boardIdentityPath(destination) {
		text, err := boardTaskText(item)
		return nil, text, err
	}
	var destinationExisted bool
	var destinationRevision string
	var destinationBefore string
	destinationContent := sourceSnapshot.Text
	if info, statErr := os.Lstat(destination); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("the destination %s is not a regular file", destination)
		}
		existing, readErr := safeio.Read(destination)
		if readErr != nil {
			return nil, "", fmt.Errorf("the existing destination note could not be read: %w", readErr)
		}
		switch strings.ToLower(strings.TrimSpace(options.Collision)) {
		case "":
			return nil, "", &NoteCollisionError{
				SourcePath: sourcePath, DestinationPath: destination,
				ExistingContent: existing.Text, IncomingContent: sourceSnapshot.Text,
			}
		case CollisionReplace:
			destinationExisted = true
			destinationRevision = existing.Revision.String()
			destinationBefore = existing.Text
			destinationContent = sourceSnapshot.Text
		case CollisionMerge:
			merged, mergeErr := MergeNoteContent(existing.Text, sourceSnapshot.Text, options.MergeResolver)
			if mergeErr != nil {
				return nil, "", mergeErr
			}
			destinationExisted = true
			destinationRevision = existing.Revision.String()
			destinationBefore = existing.Text
			destinationContent = merged
		case CollisionNew:
			ext := filepath.Ext(base)
			stem := strings.TrimSuffix(base, ext)
			available := cardcreation.AvailableName(stem, boardDir, nil)
			destination = filepath.Join(boardDir, available+ext)
		default:
			return nil, "", fmt.Errorf("unknown collision choice %q", options.Collision)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, "", statErr
	}
	links, err := planNoteLinkUpdates(ws, sourcePath, destination, boardPath)
	if err != nil {
		return nil, "", err
	}
	mode := uint32(sourceSnapshot.Mode.Perm())
	plan := &capture.PendingNoteMove{
		OldPath: sourcePath, SourcePath: sourcePath, SourceRevision: sourceSnapshot.Revision.String(),
		SourceContent: sourceSnapshot.Text, SourceMode: mode,
		DestinationPath: destination, NewPath: destination,
		DestinationExisted: destinationExisted, DestinationRevision: destinationRevision,
		DestinationBefore: destinationBefore, DestinationContent: destinationContent,
		Links: links,
	}
	taskText := "[[" + strings.TrimSuffix(filepath.Base(destination), filepath.Ext(destination)) + "]]"
	return plan, taskText, nil
}

func planNoteLinkUpdates(ws *workspace.Workspace, oldPath, newPath, boardPath string) ([]capture.PendingNoteLink, error) {
	if ws == nil {
		return nil, nil
	}
	oldIdentity := boardIdentityPath(oldPath)
	newIdentity := boardIdentityPath(newPath)
	boardIdentity := ""
	if strings.TrimSpace(boardPath) != "" {
		boardIdentity = boardIdentityPath(boardPath)
	}
	seenRoots := map[string]bool{}
	var allPaths []string
	seenPaths := map[string]bool{}
	for _, vault := range ws.Vaults {
		if strings.TrimSpace(vault.Path) == "" {
			continue
		}
		root := boardIdentityPath(vault.Path)
		if seenRoots[root] {
			continue
		}
		seenRoots[root] = true
		info, err := os.Stat(vault.Path)
		if err != nil {
			return nil, fmt.Errorf("the configured vault %s is unavailable: %w", vault.Path, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("the configured vault %s is not a directory", vault.Path)
		}
		paths, err := vaults.IndexFiles(vault.Path)
		if err != nil {
			return nil, fmt.Errorf("the configured vault %s could not be scanned: %w", vault.Path, err)
		}
		for _, path := range paths {
			identity := boardIdentityPath(path)
			if identity == oldIdentity || identity == newIdentity || identity == boardIdentity {
				continue
			}
			if seenPaths[identity] {
				continue
			}
			seenPaths[identity] = true
			allPaths = append(allPaths, path)
		}
	}
	var links []capture.PendingNoteLink
	for _, path := range allPaths {
		snapshot, err := safeio.Read(path)
		if err != nil {
			return nil, fmt.Errorf("the referenced note %s could not be read safely; nothing was moved: %w", path, err)
		}
		updated, changed := RewriteReferencesInFile(snapshot.Text, path, oldPath, newPath)
		if !changed {
			continue
		}
		links = append(links, capture.PendingNoteLink{
			Path: path, BeforeRevision: snapshot.Revision.String(), BeforeText: snapshot.Text, AfterText: updated,
		})
	}
	return links, nil
}

var (
	wikiReferencePattern = regexp.MustCompile(`(!?)\[\[([^\]\n]+)\]\]`)
	mdLinkPattern        = regexp.MustCompile(`(!?)\[([^\]]*)\]\(([^)\n]+)\)`)
)

// RewriteReferencesInFile updates supported wiki and Markdown references that
// resolve to oldPath so they point at newPath. Console-only formatting, aliases,
// fragments, embeds and link style are preserved.
func RewriteReferencesInFile(text, filePath, oldPath, newPath string) (string, bool) {
	original := text
	resolvedOld := resolvedIdentityPath(oldPath)
	resolvedNew := resolvedIdentityPath(newPath)
	resolvedFile := resolvedIdentityPath(filePath)
	oldBase := strings.TrimSuffix(filepath.Base(resolvedOld), filepath.Ext(resolvedOld))
	newBase := strings.TrimSuffix(filepath.Base(resolvedNew), filepath.Ext(resolvedNew))
	oldIdentity := resolvedOld

	text = wikiReferencePattern.ReplaceAllStringFunc(text, func(match string) string {
		groups := wikiReferencePattern.FindStringSubmatch(match)
		if len(groups) != 3 {
			return match
		}
		body := groups[2]
		address := body
		suffix := ""
		if bar := strings.Index(body, "|"); bar >= 0 {
			address = body[:bar]
			suffix = body[bar:]
		}
		target := address
		fragment := ""
		if hash := strings.Index(address, "#"); hash >= 0 {
			target = address[:hash]
			fragment = address[hash:]
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return match
		}
		decoded := target
		if unescaped, err := url.PathUnescape(target); err == nil {
			decoded = unescaped
		}
		hasExtension := strings.HasSuffix(strings.ToLower(decoded), ".md")
		withoutExt := decoded
		if hasExtension {
			withoutExt = decoded[:len(decoded)-3]
		}
		hasSlash := strings.Contains(withoutExt, "/")
		matched := false
		inferredRoot := ""
		normalized := strings.TrimPrefix(filepath.ToSlash(withoutExt), "./")
		oldSlashNoExt := strings.TrimSuffix(filepath.ToSlash(resolvedOld), filepath.Ext(resolvedOld))
		if !hasSlash {
			matched = strings.EqualFold(withoutExt, oldBase)
		} else if strings.HasSuffix(strings.ToLower(oldSlashNoExt), "/"+strings.ToLower(normalized)) {
			matched = true
			inferredRoot = oldSlashNoExt[:len(oldSlashNoExt)-(len(normalized)+1)]
		}
		if !matched {
			return match
		}
		newTarget := newBase
		if hasSlash && inferredRoot != "" {
			newSlashNoExt := strings.TrimSuffix(filepath.ToSlash(resolvedNew), filepath.Ext(resolvedNew))
			if relative, err := filepath.Rel(filepath.FromSlash(inferredRoot), filepath.FromSlash(newSlashNoExt)); err == nil {
				newTarget = filepath.ToSlash(relative)
			}
		}
		if hasExtension {
			newTarget += ".md"
		}
		if newTarget == decoded {
			return match
		}
		return groups[1] + "[[" + newTarget + fragment + suffix + "]]"
	})

	fileDir := filepath.Dir(resolvedFile)
	text = mdLinkPattern.ReplaceAllStringFunc(text, func(match string) string {
		groups := mdLinkPattern.FindStringSubmatch(match)
		if len(groups) != 4 {
			return match
		}
		inner := groups[3]
		destination := inner
		rest := ""
		wrapped := false
		if strings.HasPrefix(inner, "<") {
			if end := strings.Index(inner, ">"); end > 0 {
				destination = inner[1:end]
				rest = inner[end+1:]
				wrapped = true
			}
		} else if space := strings.IndexAny(inner, " \t"); space >= 0 {
			destination = inner[:space]
			rest = inner[space:]
		}
		fragment := ""
		pathPart := destination
		if hash := strings.Index(destination, "#"); hash >= 0 {
			pathPart = destination[:hash]
			fragment = destination[hash:]
		}
		if pathPart == "" || strings.Contains(pathPart, "://") || strings.HasPrefix(pathPart, "mailto:") {
			return match
		}
		unescaped, err := url.PathUnescape(pathPart)
		if err != nil {
			unescaped = pathPart
		}
		var resolved string
		if filepath.IsAbs(unescaped) {
			resolved = unescaped
		} else {
			resolved = filepath.Join(fileDir, filepath.FromSlash(unescaped))
		}
		if resolvedIdentityPath(resolved) != oldIdentity {
			return match
		}
		relative, relErr := filepath.Rel(fileDir, resolvedNew)
		if relErr != nil {
			return match
		}
		encoded := encodeLinkPath(filepath.ToSlash(relative))
		var newDestination string
		if wrapped {
			newDestination = "<" + encoded + ">"
		} else {
			newDestination = encoded
		}
		if newDestination == destination {
			return match
		}
		return groups[1] + "[" + groups[2] + "](" + newDestination + fragment + rest + ")"
	})
	return text, text != original
}

func resolvedIdentityPath(raw string) string {
	absolute, err := filepath.Abs(raw)
	if err == nil {
		raw = absolute
	}
	current := filepath.Clean(raw)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return filepath.Clean(raw)
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

func encodeLinkPath(path string) string {
	parts := strings.Split(path, "/")
	for index, part := range parts {
		parts[index] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

type appliedLink struct {
	path   string
	before string
	after  string
}

type appliedNoteMove struct {
	plan           *capture.PendingNoteMove
	destinationSet bool
	destinationNew bool
	links          []appliedLink
	sourceRemoved  bool
}

func applyNoteMove(plan *capture.PendingNoteMove, options MoveOptions) (*appliedNoteMove, bool, error) {
	if plan == nil {
		return nil, false, nil
	}
	applied := &appliedNoteMove{plan: plan}
	rollback := func(cause error) (*appliedNoteMove, bool, error) {
		rollbackErr := rollbackAppliedNoteMove(applied)
		if rollbackErr != nil {
			return nil, true, fmt.Errorf("%v; rollback could not complete and the pending transfer was kept for review: %w", cause, rollbackErr)
		}
		return nil, false, cause
	}
	// Verify the source note is still exactly what the plan reviewed.
	source, err := safeio.Read(plan.SourcePath)
	if err != nil {
		return nil, false, fmt.Errorf("the Inbox note is unavailable: %w", err)
	}
	if source.Revision.String() != plan.SourceRevision || source.Text != plan.SourceContent {
		return nil, false, errors.New("the Inbox note changed on disk; nothing was moved")
	}
	if plan.DestinationExisted {
		current, readErr := safeio.Read(plan.DestinationPath)
		if readErr != nil {
			return nil, false, fmt.Errorf("the destination note is unavailable: %w", readErr)
		}
		if current.Revision.String() != plan.DestinationRevision {
			return nil, false, errors.New("the destination note changed on disk; nothing was moved")
		}
		if _, err := safeio.Save(plan.DestinationPath, plan.DestinationContent, current.Revision); err != nil {
			msg := "the destination note could not be saved: " + err.Error()
			if errors.Is(err, safeio.ErrChanged) {
				msg = "the destination note changed on disk; nothing was moved"
			}
			return nil, false, errors.New(msg)
		}
		applied.destinationSet = true
	} else {
		if err := os.MkdirAll(filepath.Dir(plan.DestinationPath), 0o700); err != nil {
			return nil, false, err
		}
		handle, err := os.OpenFile(plan.DestinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, false, fmt.Errorf("the destination note could not be created: %w", err)
		}
		if _, err := handle.WriteString(plan.DestinationContent); err != nil {
			_ = handle.Close()
			_ = os.Remove(plan.DestinationPath)
			return nil, false, err
		}
		if err := handle.Sync(); err != nil {
			_ = handle.Close()
			_ = os.Remove(plan.DestinationPath)
			return nil, false, err
		}
		if err := handle.Close(); err != nil {
			_ = os.Remove(plan.DestinationPath)
			return nil, false, err
		}
		applied.destinationSet = true
		applied.destinationNew = true
	}
	for _, planned := range plan.Links {
		if options.BeforeLinkWrite != nil {
			options.BeforeLinkWrite(planned.Path)
		}
		updated, err := applyLinkUpdate(planned, plan.OldPath, plan.NewPath, &applied.links)
		if err != nil {
			return rollback(err)
		}
		_ = updated
	}
	return applied, false, nil
}

func applyLinkUpdate(planned capture.PendingNoteLink, oldPath, newPath string, applied *[]appliedLink) (bool, error) {
	for attempt := 0; attempt < 4; attempt++ {
		current, err := safeio.Read(planned.Path)
		if err != nil {
			return false, fmt.Errorf("the referenced note %s could not be read: %w", planned.Path, err)
		}
		if current.Text == planned.AfterText {
			return true, nil
		}
		var next string
		var changed bool
		if current.Text == planned.BeforeText {
			next = planned.AfterText
			changed = true
		} else {
			next, changed = RewriteReferencesInFile(current.Text, planned.Path, oldPath, newPath)
			if !changed {
				// A concurrent writer (for example Obsidian) already updated
				// the reference or removed it; do not overwrite their change.
				return true, nil
			}
		}
		if next == current.Text {
			return true, nil
		}
		if _, err := safeio.Save(planned.Path, next, current.Revision); err != nil {
			if errors.Is(err, safeio.ErrChanged) {
				continue
			}
			return false, fmt.Errorf("the reference in %s could not be updated: %w", planned.Path, err)
		}
		*applied = append(*applied, appliedLink{path: planned.Path, before: current.Text, after: next})
		return true, nil
	}
	return false, fmt.Errorf("the reference in %s kept changing concurrently; nothing was overwritten", planned.Path)
}

func rollbackAppliedNoteMove(applied *appliedNoteMove) error {
	if applied == nil {
		return nil
	}
	var failures []string
	for index := len(applied.links) - 1; index >= 0; index-- {
		link := applied.links[index]
		current, err := safeio.Read(link.path)
		if err != nil {
			failures = append(failures, link.path+": "+err.Error())
			continue
		}
		if current.Text == link.before {
			continue
		}
		if current.Text != link.after {
			failures = append(failures, link.path+": changed externally after update")
			continue
		}
		if _, err := safeio.Save(link.path, link.before, current.Revision); err != nil {
			failures = append(failures, link.path+": "+err.Error())
		}
	}
	if applied.destinationSet {
		if applied.destinationNew {
			current, err := safeio.Read(applied.plan.DestinationPath)
			if err == nil && current.Text == applied.plan.DestinationContent {
				if removeErr := os.Remove(applied.plan.DestinationPath); removeErr != nil {
					failures = append(failures, applied.plan.DestinationPath+": "+removeErr.Error())
				}
			} else if err == nil {
				failures = append(failures, applied.plan.DestinationPath+": changed externally")
			} else if !errors.Is(err, os.ErrNotExist) {
				failures = append(failures, applied.plan.DestinationPath+": "+err.Error())
			}
		} else if applied.plan.DestinationExisted {
			current, err := safeio.Read(applied.plan.DestinationPath)
			if err == nil {
				if current.Text == applied.plan.DestinationBefore {
					// Already restored.
				} else if current.Text != applied.plan.DestinationContent {
					failures = append(failures, applied.plan.DestinationPath+": changed externally")
				} else if _, saveErr := safeio.Save(applied.plan.DestinationPath, applied.plan.DestinationBefore, current.Revision); saveErr != nil {
					failures = append(failures, applied.plan.DestinationPath+": "+saveErr.Error())
				}
			} else {
				failures = append(failures, applied.plan.DestinationPath+": "+err.Error())
			}
		}
	}
	if applied.sourceRemoved {
		if _, err := os.Stat(applied.plan.SourcePath); errors.Is(err, os.ErrNotExist) {
			if createErr := restoreSourceNote(applied.plan); createErr != nil {
				failures = append(failures, applied.plan.SourcePath+": "+createErr.Error())
			}
		} else if err == nil {
			// Source still present; ensure it was not lost.
		} else {
			failures = append(failures, applied.plan.SourcePath+": "+err.Error())
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func restoreSourceNote(plan *capture.PendingNoteMove) error {
	if plan == nil {
		return nil
	}
	mode := os.FileMode(plan.SourceMode)
	if mode == 0 {
		mode = 0o600
	}
	if err := os.MkdirAll(filepath.Dir(plan.SourcePath), 0o700); err != nil {
		return err
	}
	handle, err := os.OpenFile(plan.SourcePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := handle.WriteString(plan.SourceContent); err != nil {
		_ = handle.Close()
		_ = os.Remove(plan.SourcePath)
		return err
	}
	if err := handle.Sync(); err != nil {
		_ = handle.Close()
		_ = os.Remove(plan.SourcePath)
		return err
	}
	if err := handle.Close(); err != nil {
		_ = os.Remove(plan.SourcePath)
		return err
	}
	return nil
}

func removeMovedSource(applied *appliedNoteMove) error {
	if applied == nil || applied.plan == nil {
		return nil
	}
	current, err := safeio.Read(applied.plan.SourcePath)
	if errors.Is(err, os.ErrNotExist) {
		applied.sourceRemoved = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("the source note could not be rechecked: %w", err)
	}
	if current.Revision.String() != applied.plan.SourceRevision || current.Text != applied.plan.SourceContent {
		return errors.New("the source note changed on disk before removal; both sides were kept for review")
	}
	if err := os.Remove(applied.plan.SourcePath); err != nil {
		return fmt.Errorf("the source note could not be removed: %w", err)
	}
	applied.sourceRemoved = true
	return nil
}

// rollbackPlannedNoteMove recovers an uncommitted journaled plan after an
// interruption. It never overwrites a file that changed unexpectedly.
func rollbackPlannedNoteMove(plan *capture.PendingNoteMove) error {
	if plan == nil {
		return nil
	}
	applied := &appliedNoteMove{plan: plan, destinationSet: true, destinationNew: !plan.DestinationExisted}
	for _, planned := range plan.Links {
		applied.links = append(applied.links, appliedLink{path: planned.Path, before: planned.BeforeText, after: planned.AfterText})
	}
	return rollbackAppliedNoteMove(applied)
}

func finalizePlannedNoteMoveCommitted(plan *capture.PendingNoteMove) error {
	if plan == nil {
		return nil
	}
	if _, err := os.Stat(plan.DestinationPath); err != nil {
		return fmt.Errorf("the committed destination note is missing: %w", err)
	}
	current, err := safeio.Read(plan.SourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the source note could not be rechecked: %w", err)
	}
	if current.Revision.String() != plan.SourceRevision || current.Text != plan.SourceContent {
		return errors.New("the source note changed after the interrupted move; both files were kept for review")
	}
	if err := os.Remove(plan.SourcePath); err != nil {
		return fmt.Errorf("the moved source note could not be removed: %w", err)
	}
	return nil
}
