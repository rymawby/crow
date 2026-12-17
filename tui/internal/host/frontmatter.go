package host

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"crow/tui/internal/automation"
	"crow/tui/internal/frontmatter"
	"crow/tui/internal/locks"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

type hostFrontMatterSetter struct{ host *Host }

func (h *Host) frontMatterSetter() automation.FrontMatterSetter {
	return hostFrontMatterSetter{host: h}
}

func failedFrontMatter(message string) automation.FrontMatterResult {
	return automation.FrontMatterResult{Succeeded: false, Message: message}
}

func (setter hostFrontMatterSetter) SetFrontMatter(request automation.FrontMatterRequest) automation.FrontMatterResult {
	return setter.host.setFrontMatter(request)
}

var cardLinkPattern = regexp.MustCompile(`(!?)\[\[([^\]\n]+)\]\]|(!?)\[([^\]\n]*)\]\(([^)\n]+)\)`)

// maskCode removes fenced code blocks and inline code spans while preserving
// line breaks and indices enough for the link scanner to find document order.
func maskCode(text string) string {
	lines := strings.Split(text, "\n")
	var output strings.Builder
	fenceMarker := byte(0)
	fenceLength := 0
	for lineIndex, line := range lines {
		trimmed := strings.TrimSpace(line)
		if marker, count, ok := codeFence(trimmed); ok {
			if fenceMarker == 0 {
				fenceMarker, fenceLength = marker, count
			} else if marker == fenceMarker && count >= fenceLength {
				fenceMarker, fenceLength = 0, 0
			}
			output.WriteString(strings.Repeat(" ", len(line)))
			if lineIndex < len(lines)-1 {
				output.WriteByte('\n')
			}
			continue
		}
		if fenceMarker != 0 {
			output.WriteString(strings.Repeat(" ", len(line)))
			if lineIndex < len(lines)-1 {
				output.WriteByte('\n')
			}
			continue
		}
		var masked []byte
		masked = append(masked, line...)
		for index := 0; index < len(masked); {
			if masked[index] != '`' {
				index++
				continue
			}
			start := index
			for index < len(masked) && masked[index] == '`' {
				index++
			}
			run := index - start
			closing := -1
			for cursor := index; cursor < len(masked); {
				if masked[cursor] != '`' {
					cursor++
					continue
				}
				end := cursor
				for end < len(masked) && masked[end] == '`' {
					end++
				}
				if end-cursor == run {
					closing = end
					break
				}
				cursor = end
			}
			if closing < 0 {
				continue
			}
			for cursor := start; cursor < closing; cursor++ {
				masked[cursor] = ' '
			}
			index = closing
		}
		output.Write(masked)
		if lineIndex < len(lines)-1 {
			output.WriteByte('\n')
		}
	}
	return output.String()
}

func codeFence(trimmed string) (byte, int, bool) {
	if trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	marker := trimmed[0]
	count := 0
	for count < len(trimmed) && trimmed[count] == marker {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	return marker, count, true
}

type cardNoteLink struct {
	wikiTarget     string
	wikiFragment   string
	markdownTarget string
	wiki           bool
}

func firstCardNoteLink(text string) (cardNoteLink, bool) {
	masked := maskCode(strings.ReplaceAll(text, "\r\n", "\n"))
	match := cardLinkPattern.FindStringSubmatch(masked)
	if match == nil {
		return cardNoteLink{}, false
	}
	if strings.HasPrefix(match[0], "![[") || strings.HasPrefix(match[0], "[[") {
		body := match[2]
		pieces := strings.SplitN(body, "|", 2)
		address := strings.SplitN(pieces[0], "#", 2)
		fragment := ""
		if len(address) > 1 {
			fragment = address[1]
		}
		return cardNoteLink{wiki: true, wikiTarget: strings.TrimSpace(address[0]), wikiFragment: fragment}, true
	}
	destination := strings.TrimSpace(match[5])
	if strings.HasPrefix(destination, "<") {
		if end := strings.Index(destination, ">"); end > 0 {
			destination = destination[1:end]
		}
	} else if space := strings.IndexAny(destination, " \t"); space >= 0 {
		destination = destination[:space]
	}
	return cardNoteLink{markdownTarget: strings.TrimSpace(destination)}, true
}

func (h *Host) setFrontMatter(request automation.FrontMatterRequest) automation.FrontMatterResult {
	if strings.TrimSpace(request.Property) == "" {
		return failedFrontMatter("The front matter automation has no configured property; nothing was written.")
	}
	if strings.TrimSpace(request.SourcePath) == "" {
		return failedFrontMatter("The card has no source board path, so its linked note could not be resolved; nothing was written.")
	}
	link, ok := firstCardNoteLink(request.CardText)
	if !ok {
		return failedFrontMatter("The card has no Markdown or wiki note link; nothing was written.")
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return failedFrontMatter("The workspace could not be read before resolving the linked note: " + err.Error())
	}
	target, message := resolveCardNoteLink(ws, request.SourcePath, link)
	if message != "" {
		return failedFrontMatter(message)
	}
	targetCanonical := automation.CanonicalPath(target)
	sourceCanonical := automation.CanonicalPath(request.SourcePath)
	if targetCanonical == sourceCanonical {
		return failedFrontMatter("The card link points at the board file itself; the board is not modified by this action.")
	}
	info, statErr := os.Stat(targetCanonical)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return failedFrontMatter(fmt.Sprintf("The first linked note is missing: %s.", target))
		}
		return failedFrontMatter(fmt.Sprintf("The first linked note is inaccessible: %s.", statErr.Error()))
	}
	if !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(targetCanonical), ".md") {
		return failedFrontMatter(fmt.Sprintf("The first linked target is not a Markdown note file: %s.", target))
	}
	if lock, err := h.frontMatterLock(targetCanonical); err != nil {
		return failedFrontMatter("The linked note's lock state could not be checked; nothing was written: " + err.Error())
	} else if lock != nil {
		return failedFrontMatter(fmt.Sprintf("The linked note is locked by %s; nothing was written.", lock.Owner))
	}
	if draft := matchingDraft(ws, targetCanonical); draft != "" {
		return failedFrontMatter(fmt.Sprintf("The linked note has an unsaved %s draft; save or discard it before the automation updates the note.", draft))
	}
	if reason, err := h.detachedNeovimDraft(targetCanonical); err != nil {
		return failedFrontMatter(err.Error())
	} else if reason != "" {
		return failedFrontMatter(reason)
	}
	snapshot, err := safeio.Read(targetCanonical)
	if err != nil {
		return failedFrontMatter(fmt.Sprintf("The first linked note is missing or inaccessible: %s.", err.Error()))
	}
	updated, changed, err := frontmatter.SetScalar(snapshot.Text, request.Property, request.Value)
	if err != nil {
		return failedFrontMatter(fmt.Sprintf("The linked note's front matter could not be updated: %s. Nothing was written.", err.Error()))
	}
	name := filepath.Base(targetCanonical)
	if !changed {
		return automation.FrontMatterResult{
			Succeeded: true, Changed: false,
			Message:    fmt.Sprintf("%s already has %s: %s.", name, request.Property, request.Value),
			TargetPath: targetCanonical,
		}
	}
	if lock, err := h.frontMatterLock(targetCanonical); err != nil {
		return failedFrontMatter("The linked note's lock state could not be checked before saving; nothing was written: " + err.Error())
	} else if lock != nil {
		return failedFrontMatter(fmt.Sprintf("The linked note is locked by %s; nothing was written.", lock.Owner))
	}
	if draft := matchingDraft(ws, targetCanonical); draft != "" {
		return failedFrontMatter(fmt.Sprintf("The linked note has an unsaved %s draft; save or discard it before the automation updates the note.", draft))
	}
	if reason, err := h.detachedNeovimDraft(targetCanonical); err != nil {
		return failedFrontMatter(err.Error())
	} else if reason != "" {
		return failedFrontMatter(reason)
	}
	if _, err := safeio.Save(targetCanonical, updated, snapshot.Revision); err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			return failedFrontMatter("The linked note changed on disk; nothing was overwritten.")
		}
		return failedFrontMatter("The linked note could not be saved: " + err.Error())
	}
	return automation.FrontMatterResult{
		Succeeded: true, Changed: true,
		Message:    fmt.Sprintf("Updated %s in %s.", request.Property, name),
		TargetPath: targetCanonical,
	}
}

func (h *Host) frontMatterLock(path string) (*locks.Lock, error) {
	fixture := ""
	if h != nil && h.getenv != nil {
		fixture = strings.TrimSpace(h.getenv("CROW_LOCK_FIXTURE"))
	}
	if fixture == "" {
		return nil, nil
	}
	current, err := (locks.Fixture{Path: fixture}).Locks()
	if err != nil {
		return nil, err
	}
	return locks.Match(current, path), nil
}

func (h *Host) detachedNeovimDraft(target string) (string, error) {
	state, err := sessions.QueryNoteEditorState(h.sessionRoot, target)
	if err != nil {
		return "", fmt.Errorf("the linked note's detached Neovim buffer state could not be verified; nothing was written: %w", err)
	}
	if state.Conflict {
		return "The linked note has an unresolved Neovim conflict in the detached session; resolve it before the automation updates the note.", nil
	}
	if state.Live && state.Modified {
		return "The linked note has unsaved Neovim edits in the detached session; save or discard them before the automation updates the note.", nil
	}
	return "", nil
}

func matchingDraft(ws *workspace.Workspace, target string) string {
	if ws == nil {
		return ""
	}
	for _, draft := range ws.Drafts {
		if automation.CanonicalPath(draft.TargetPath) == target {
			return "editor"
		}
	}
	for _, draft := range ws.AgentState.Drafts() {
		if automation.CanonicalPath(draft.TargetPath) == target {
			return "agent"
		}
	}
	return ""
}

func resolveCardNoteLink(ws *workspace.Workspace, sourcePath string, link cardNoteLink) (string, string) {
	roots := make([]string, 0, len(ws.Vaults))
	for _, vault := range ws.Vaults {
		if strings.TrimSpace(vault.Path) != "" {
			roots = append(roots, vault.Path)
		}
	}
	exclusions := vaults.LoadExclusions(roots)
	seen := map[string]bool{}
	var candidates []string
	add := func(path string) {
		if strings.TrimSpace(path) == "" {
			return
		}
		canonical := automation.CanonicalPath(path)
		if exclusions.Excludes(canonical) || seen[canonical] {
			return
		}
		info, err := os.Stat(canonical)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		seen[canonical] = true
		candidates = append(candidates, canonical)
	}
	for _, vault := range roots {
		files, err := vaults.IndexFiles(vault)
		if err != nil {
			continue
		}
		for _, file := range files {
			add(file)
		}
	}
	for _, file := range ws.Files {
		add(file.Path)
	}
	for _, board := range ws.OpenBoards {
		add(board.Path)
	}
	if strings.TrimSpace(ws.CurrentBoardPath) != "" {
		add(ws.CurrentBoardPath)
	}
	add(sourcePath)

	if link.wiki {
		rawTarget := link.wikiTarget
		decoded := rawTarget
		if unescaped, err := url.PathUnescape(rawTarget); err == nil {
			decoded = unescaped
		}
		if rawTarget == "" {
			return "", "The card's wiki link points at the board file itself; the board is not modified by this action."
		}
		if ext := filepath.Ext(strings.SplitN(decoded, "#", 2)[0]); ext != "" && !strings.EqualFold(ext, ".md") {
			return "", fmt.Sprintf("The first linked target is non-Markdown: [[%s]].", rawTarget)
		}
		index := vaults.NewIndex(candidates, roots)
		resolution := index.Resolve(vaults.Reference{
			Target: rawTarget, Fragment: link.wikiFragment, Label: rawTarget, Embedded: false,
		}, sourcePath)
		switch resolution.Status {
		case vaults.Found:
			if resolution.Path == "" {
				return "", fmt.Sprintf("The first linked note could not be resolved: [[%s]].", rawTarget)
			}
			return resolution.Path, ""
		case vaults.Ambiguous:
			return "", fmt.Sprintf("The first linked note is ambiguous: [[%s]]. Use a path-qualified link or resolve the duplicate.", rawTarget)
		default:
			return "", fmt.Sprintf("The first linked note is missing: [[%s]].", rawTarget)
		}
	}

	rawTarget := strings.TrimSpace(link.markdownTarget)
	if rawTarget == "" {
		return "", "The card's Markdown link has no target; nothing was written."
	}
	if strings.Contains(rawTarget, "://") || strings.HasPrefix(strings.ToLower(rawTarget), "mailto:") || strings.HasPrefix(rawTarget, "obsidian:") {
		lowerScheme := strings.ToLower(rawTarget)
		if strings.HasPrefix(lowerScheme, "file:") {
			parsed, err := url.Parse(rawTarget)
			if err != nil || parsed.Path == "" {
				return "", fmt.Sprintf("The first linked target is a non-Markdown external URL: %s.", rawTarget)
			}
			rawTarget = parsed.Path
		} else {
			return "", fmt.Sprintf("The first linked target is non-Markdown: %s.", rawTarget)
		}
	}
	pathPart := rawTarget
	if hash := strings.Index(pathPart, "#"); hash >= 0 {
		pathPart = pathPart[:hash]
	}
	if pathPart == "" {
		return "", "The card's Markdown link points at the board file itself; the board is not modified by this action."
	}
	if unescaped, err := url.PathUnescape(pathPart); err == nil {
		pathPart = unescaped
	}
	if !strings.EqualFold(filepath.Ext(pathPart), ".md") {
		return "", fmt.Sprintf("The first linked target is non-Markdown: %s.", link.markdownTarget)
	}
	sourceAbsolute, err := filepath.Abs(sourcePath)
	if err != nil {
		sourceAbsolute = filepath.Clean(sourcePath)
	}
	var resolved string
	if filepath.IsAbs(pathPart) {
		resolved = filepath.Clean(pathPart)
	} else {
		resolved = filepath.Join(filepath.Dir(sourceAbsolute), filepath.FromSlash(pathPart))
	}
	canonical := automation.CanonicalPath(resolved)
	authorized := seen[canonical]
	if !authorized {
		for _, root := range roots {
			rootCanonical := automation.CanonicalPath(root)
			if canonical == rootCanonical || strings.HasPrefix(canonical, rootCanonical+string(filepath.Separator)) {
				authorized = true
				break
			}
		}
	}
	if !authorized {
		return "", fmt.Sprintf("The first linked note is outside Crow's authorized vaults: %s.", link.markdownTarget)
	}
	if _, err := os.Stat(canonical); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Sprintf("The first linked note is missing: %s.", link.markdownTarget)
		}
		return "", fmt.Sprintf("The first linked note is inaccessible: %s.", err.Error())
	}
	return canonical, ""
}
