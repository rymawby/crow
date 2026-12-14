package capture

import (
	"fmt"
	"net/url"
	"strings"

	"crow/tui/internal/linkage"
)

var knownParameters = map[string]bool{
	"title": true, "origin": true, "link": true, "body": true,
	"url": true, "newMarkdown": true, "requestId": true, "staged": true,
}

// parseQuery decodes once with PathUnescape so a literal plus stays a plus.
func parseQuery(raw string) (map[string]string, error) {
	values := map[string]string{}
	if raw == "" {
		return values, nil
	}
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		name, value, found := strings.Cut(part, "=")
		if !found {
			decodedName, _ := url.PathUnescape(name)
			return nil, &ParseError{Kind: ErrorMalformed, Message: fmt.Sprintf("The Crow capture parameter %q has no value.", decodedName)}
		}
		decodedName, err := url.PathUnescape(name)
		if err != nil {
			return nil, &ParseError{Kind: ErrorMalformed, Message: "The Crow URL contains malformed percent encoding."}
		}
		decodedValue, err := url.PathUnescape(value)
		if err != nil {
			return nil, &ParseError{Kind: ErrorMalformed, Message: "The Crow URL contains malformed percent encoding."}
		}
		if _, exists := values[decodedName]; exists {
			return nil, &ParseError{Kind: ErrorMalformed, Message: fmt.Sprintf("The Crow capture URL repeats %q.", decodedName)}
		}
		values[decodedName] = decodedValue
	}
	return values, nil
}

// ParseURL validates and decodes one crow://add-card request. It never resolves
// or opens a file.
func ParseURL(raw string, history []linkage.Entry) (Parsed, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "The Crow URL contains malformed percent encoding."}
	}
	if !strings.EqualFold(parsed.Scheme, Scheme) {
		return Parsed{}, &ParseError{Kind: ErrorBlocked, Message: "Only crow://add-card URLs are accepted."}
	}
	if !strings.EqualFold(parsed.Host, Host) {
		return Parsed{}, &ParseError{Kind: ErrorBlocked, Message: "Unsupported Crow action. Use crow://add-card."}
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "Crow capture URLs cannot contain a fragment."}
	}
	values, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return Parsed{}, err
	}
	for name := range values {
		if name == "board" || name == "column" {
			return Parsed{}, &ParseError{Kind: ErrorBlocked, Message: "Every Crow capture goes to Inbox; board and column routing is not supported."}
		}
		if !knownParameters[name] {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: fmt.Sprintf("Unsupported Crow capture parameter %q.", name)}
		}
	}
	if staged, ok := values["staged"]; ok {
		if len(values) != 1 {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "A staged capture carries its values in the manifest; do not combine it with other parameters."}
		}
		token := strings.TrimSpace(staged)
		if !validUUID(token) {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "The staged capture token is invalid."}
		}
		return Parsed{StagedToken: strings.ToLower(token)}, nil
	}
	request := &Request{
		Title:     strings.TrimSpace(values["title"]),
		Origin:    strings.TrimSpace(values["origin"]),
		RequestID: strings.TrimSpace(values["requestId"]),
	}
	switch values["newMarkdown"] {
	case "":
	case "true":
		request.NewMarkdown = true
	case "false":
	default:
		return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "newMarkdown must be true or false."}
	}
	if body, ok := values["body"]; ok {
		if strings.TrimSpace(body) == "" {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "The body must not be empty."}
		}
		if len(body) > MaxBodyBytes {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "The captured text is too large."}
		}
		request.Body = body
	}
	if rawURL := strings.TrimSpace(values["url"]); rawURL != "" {
		if len(rawURL) > MaxURLBytes || !validHTTPURL(rawURL) {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "The url must be a valid HTTP(S) address."}
		}
		request.SourceURL = rawURL
	}
	if rawLink := strings.TrimSpace(values["link"]); rawLink != "" {
		if request.SourceURL != "" {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: "Use either a web url or a Linkage link, not both."}
		}
		reference, err := linkage.ResolveURL(rawLink, history)
		if err != nil {
			return Parsed{}, &ParseError{Kind: ErrorMalformed, Message: linkErrorMessage(err)}
		}
		request.RawLink = rawLink
		request.Link = &reference
	}
	return Parsed{Request: request}, nil
}

func linkErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func validHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return (scheme == "http" || scheme == "https") && parsed.Host != ""
}

func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, r := range value {
		switch index {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}

// EffectiveTitle is an explicit title or Linkage metadata.
func (r Request) EffectiveTitle() string {
	if title := strings.TrimSpace(r.Title); title != "" {
		return title
	}
	if r.Link != nil && strings.TrimSpace(r.Link.Title) != "" {
		return strings.TrimSpace(r.Link.Title)
	}
	return ""
}

func (r Request) MissingTitle() bool { return r.EffectiveTitle() == "" }

// CanonicalPayload matches the native Crow shape byte-for-byte for legacy
// fields so request IDs saved by an earlier build keep resolving.
func (r Request) CanonicalPayload() string {
	title := strings.TrimSpace(r.Title)
	origin := strings.TrimSpace(r.Origin)
	parts := []string{title, origin, r.RawLink, boolWord(r.NewMarkdown)}
	if r.Body != "" || r.SourceURL != "" || len(r.Attachments) > 0 {
		parts = append(parts, r.Body, r.SourceURL)
		var tokens []string
		for _, attachment := range r.Attachments {
			tokens = append(tokens, attachment.Name+"\x1e"+fmt.Sprintf("%d", attachment.ByteCount)+"\x1e"+attachment.Digest)
		}
		if len(tokens) > 0 {
			parts = append(parts, strings.Join(tokens, "\x1d"))
		}
	}
	return strings.Join(parts, "\x1f")
}

func boolWord(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
