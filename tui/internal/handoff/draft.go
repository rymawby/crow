package handoff

import (
	"net/url"
	"strings"
	"unicode/utf16"

	"crow/tui/internal/agents"
)

const MaximumDraftTextLength = 8000

type DraftErrorKind string

const (
	DraftEmpty             DraftErrorKind = "empty"
	DraftTooLong           DraftErrorKind = "too-long"
	DraftInvalidRepository DraftErrorKind = "invalid-repository"
)

type DraftError struct {
	Kind   DraftErrorKind
	Reason string
}

func (e *DraftError) Error() string {
	switch e.Kind {
	case DraftEmpty:
		return "The T3 draft is empty."
	case DraftTooLong:
		return "The T3 draft exceeds the 8,000 UTF-16-unit link limit. Choose a smaller payload; joined prompts were kept."
	case DraftInvalidRepository:
		return "The T3 project has no valid owner/name repository for a draft."
	default:
		return e.Reason
	}
}

type Draft struct {
	URL             string
	Text            string
	IncludedJoinIDs []string
}

// PrepareDraft builds a non-submitting T3 draft link. It expands the exact
// {title} token in joined prompts, keeps joins attached on failure and never
// truncates the payload.
func PrepareDraft(joins agents.JoinStack, payload, title, repository string) (Draft, error) {
	text := agents.HandoffText(joins, payload, title)
	if strings.TrimSpace(text) == "" {
		return Draft{}, &DraftError{Kind: DraftEmpty}
	}
	if utf16Length(text) > MaximumDraftTextLength {
		return Draft{}, &DraftError{Kind: DraftTooLong}
	}
	if !ValidRepository(repository) {
		return Draft{}, &DraftError{Kind: DraftInvalidRepository}
	}
	ids := make([]string, len(joins.Items))
	for index, item := range joins.Items {
		ids[index] = item.ID
	}
	url := "t3code://new?prompt=" + escapeQuery(text) + "&repo=" + escapeQuery(repository)
	return Draft{URL: url, Text: text, IncludedJoinIDs: ids}, nil
}

func utf16Length(text string) int {
	return len(utf16.Encode([]rune(text)))
}

func escapeQuery(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// ValidRepository matches T3 Code's owner/name prompt-link identity.
func ValidRepository(repository string) bool {
	pieces := strings.Split(repository, "/")
	if len(pieces) != 2 {
		return false
	}
	owner, name := pieces[0], pieces[1]
	if len(owner) < 1 || len(owner) > 39 || !isAlphanumeric(owner[0]) {
		return false
	}
	for index := 0; index < len(owner); index++ {
		if !isAlphanumeric(owner[index]) && owner[index] != '-' {
			return false
		}
	}
	if len(name) < 1 || len(name) > 100 {
		return false
	}
	hasAlphanumeric := false
	for index := 0; index < len(name); index++ {
		value := name[index]
		if isAlphanumeric(value) {
			hasAlphanumeric = true
			continue
		}
		if value != '-' && value != '.' && value != '_' {
			return false
		}
	}
	return hasAlphanumeric
}

func isAlphanumeric(value byte) bool {
	return (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z') || (value >= '0' && value <= '9')
}
