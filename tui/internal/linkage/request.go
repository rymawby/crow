package linkage

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// URLKind names one of the four standalone Linkage URL operations.
type URLKind string

const (
	KindOpen    URLKind = "open"
	KindCapture URLKind = "capture"
	KindStore   URLKind = "store"
	KindHistory URLKind = "history"
)

// URLRequest is a parsed, not yet executed, linkage:// request.
type URLRequest struct {
	Kind      URLKind
	Lookup    Lookup
	Action    Action
	HasAction bool
	Reference *Reference
	Title     string
	Raw       string
}

// ParseURL parses every linkage:// operation. Parsing never opens, captures or
// stores anything.
func ParseURL(raw string) (URLRequest, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return URLRequest{}, errors.New("the Linkage URL is malformed")
	}
	if !strings.EqualFold(parsed.Scheme, Scheme) {
		return URLRequest{}, ErrUnsupportedURL
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return URLRequest{}, errors.New("Linkage URLs cannot contain a fragment")
	}
	request := URLRequest{Raw: raw}
	switch strings.ToLower(parsed.Host) {
	case "open":
		lookup, err := ParseOpenURL(raw)
		if err != nil {
			return URLRequest{}, err
		}
		request.Kind = KindOpen
		request.Lookup = lookup
		return request, nil
	case "history":
		if parsed.RawQuery != "" {
			return URLRequest{}, errors.New("a Linkage history URL takes no parameters")
		}
		request.Kind = KindHistory
		return request, nil
	case "capture", "store":
		values, err := parseQuery(parsed.RawQuery)
		if err != nil {
			return URLRequest{}, err
		}
		request.Kind = URLKind(strings.ToLower(parsed.Host))
		if rawAction, ok := values["action"]; ok {
			action, ok := ParseAction(rawAction)
			if !ok {
				return URLRequest{}, fmt.Errorf("the Linkage action %q is not supported", rawAction)
			}
			request.Action = action
			request.HasAction = true
		}
		if request.Kind == KindCapture {
			for name := range values {
				if name != "action" {
					return URLRequest{}, errors.New("a Linkage capture URL only accepts an action parameter")
				}
			}
			return request, nil
		}
		return parseStore(request, values)
	default:
		return URLRequest{}, ErrUnsupportedURL
	}
}

func parseStore(request URLRequest, values map[string]string) (URLRequest, error) {
	for name := range values {
		switch name {
		case "url", "path", "title", "action":
		default:
			return URLRequest{}, errors.New("the Linkage store URL contains an unsupported parameter")
		}
	}
	rawURL := strings.TrimSpace(values["url"])
	rawPath := strings.TrimSpace(values["path"])
	if (rawURL == "") == (rawPath == "") {
		return URLRequest{}, errors.New("a Linkage store URL needs exactly one url or path parameter")
	}
	request.Title = strings.TrimSpace(values["title"])
	var reference Reference
	if rawURL != "" {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme == "" {
			return URLRequest{}, errors.New("that Linkage URL target is not a valid URL")
		}
		reference = ReferenceForURL(rawURL, request.Title)
	} else {
		reference = Reference{PluginID: "finder", Payload: map[string]string{"path": expandTilde(rawPath)}}
	}
	if request.HasAction && !request.Action.Supported(reference) {
		return URLRequest{}, fmt.Errorf("the Linkage action %q does not apply to this reference", request.Action)
	}
	request.Reference = &reference
	return request, nil
}

// MakeCaptureURL builds a canonical capture URL.
func MakeCaptureURL(action Action, hasAction bool) string {
	if !hasAction {
		return Scheme + "://capture"
	}
	return Scheme + "://capture?action=" + url.QueryEscape(string(action))
}

// MakeStoreURL builds a canonical store URL for an explicit reference.
func MakeStoreURL(reference Reference, title string, action Action, hasAction bool) string {
	parts := []string{}
	if path := strings.TrimSpace(reference.Payload["path"]); path != "" {
		parts = append(parts, "path="+escapeParameter(path))
	} else if raw := strings.TrimSpace(reference.Payload["url"]); raw != "" {
		parts = append(parts, "url="+escapeParameter(raw))
	}
	if title != "" {
		parts = append(parts, "title="+escapeParameter(title))
	}
	if hasAction {
		parts = append(parts, "action="+escapeParameter(string(action)))
	}
	return Scheme + "://store?" + strings.Join(parts, "&")
}

// MakeHistoryURL builds the canonical history URL.
func MakeHistoryURL() string {
	return Scheme + "://history"
}

// escapeParameter keeps a space as %20 rather than a plus, matching Linkage's
// literal-plus query contract.
func escapeParameter(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}
