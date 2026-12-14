package linkage

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// validUUID accepts the canonical hyphenated form used by Linkage IDs.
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

// parseQuery keeps literal plus characters as plus, matching Linkage's URL
// contract rather than HTML form encoding.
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
			return nil, fmt.Errorf("the Linkage URL parameter %q has no value", name)
		}
		decodedName, err := url.PathUnescape(name)
		if err != nil {
			return nil, errors.New("the Linkage URL contains malformed percent encoding")
		}
		decodedValue, err := url.PathUnescape(value)
		if err != nil {
			return nil, errors.New("the Linkage URL contains malformed percent encoding")
		}
		if _, exists := values[decodedName]; exists {
			return nil, errors.New("the Linkage URL repeats a parameter")
		}
		values[decodedName] = decodedValue
	}
	return values, nil
}

// ParseOpenURL parses exactly one id, path or url parameter.
func ParseOpenURL(rawURL string) (Lookup, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return Lookup{}, errors.New("the Linkage URL is malformed")
	}
	if !strings.EqualFold(parsed.Scheme, Scheme) || !strings.EqualFold(parsed.Host, "open") {
		return Lookup{}, ErrUnsupportedURL
	}
	if parsed.Fragment != "" || strings.Contains(rawURL, "#") {
		return Lookup{}, errors.New("Linkage references cannot contain a fragment")
	}
	values, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return Lookup{}, err
	}
	for name := range values {
		if name != "id" && name != "path" && name != "url" {
			return Lookup{}, errors.New("the Linkage URL contains an unsupported parameter")
		}
	}
	if len(values) != 1 {
		return Lookup{}, errors.New("a Linkage open URL needs one id, path, or url parameter")
	}
	for name, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return Lookup{}, errors.New("a Linkage open URL needs one id, path, or url parameter")
		}
		switch name {
		case "id":
			if !validUUID(value) {
				return Lookup{}, errors.New("that Linkage identifier is not a UUID")
			}
			return Lookup{Kind: "id", ID: value}, nil
		case "path":
			return Lookup{Kind: "path", Path: expandTilde(value)}, nil
		default:
			parsedURL, err := url.Parse(value)
			if err != nil || parsedURL.Scheme == "" {
				return Lookup{}, errors.New("that Linkage URL target is not a valid URL")
			}
			return Lookup{Kind: "url", URL: value}, nil
		}
	}
	return Lookup{}, ErrUnsupportedURL
}

func expandTilde(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(value, "~"))
		}
	}
	return value
}

// MakeOpenURL builds the canonical id form.
func MakeOpenURL(id string) string {
	return Scheme + "://open?id=" + url.QueryEscape(id)
}

// ResolveURL parses and resolves a linkage://open URL against imported history.
// A syntactically valid unknown id is a valid unavailable reference, distinct
// from a malformed URL.
func ResolveURL(rawURL string, history []Entry) (OpenReference, error) {
	lookup, err := ParseOpenURL(rawURL)
	if err != nil {
		return OpenReference{}, err
	}
	switch lookup.Kind {
	case "id":
		if entry := findEntry(history, lookup.ID); entry != nil {
			reference := Describe(entry.Reference)
			reference.Lookup = lookup
			reference.EntryID = entry.ID
			reference.RawURL = rawURL
			return reference, nil
		}
		reference := Describe(Reference{PluginID: "unknown", Payload: map[string]string{"id": lookup.ID}})
		reference.Lookup = lookup
		reference.EntryID = lookup.ID
		reference.RawURL = rawURL
		reference.Available = false
		reference.Problem = "This Linkage entry is not in the imported history."
		return reference, nil
	case "path":
		reference := Describe(Reference{PluginID: "finder", Payload: map[string]string{"path": lookup.Path}})
		reference.Lookup = lookup
		reference.RawURL = rawURL
		return reference, nil
	default:
		reference := Describe(ReferenceForURL(lookup.URL, ""))
		reference.Lookup = lookup
		reference.RawURL = rawURL
		return reference, nil
	}
}

// ReferenceForURL applies Linkage's plugin routing for an imported URL.
func ReferenceForURL(value, title string) Reference {
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "outlook://") || strings.HasPrefix(lower, "ms-outlook://") {
		payload := map[string]string{"url": value}
		if title != "" {
			payload["subject"] = title
		}
		return Reference{PluginID: "outlook", Payload: payload}
	}
	if strings.HasPrefix(lower, "obsidian://") {
		payload := map[string]string{"url": value}
		if parsed, err := url.Parse(value); err == nil {
			for _, item := range strings.Split(parsed.RawQuery, "&") {
				name, content, _ := strings.Cut(item, "=")
				if decoded, err := url.PathUnescape(name); err == nil {
					name = decoded
				}
				if decoded, err := url.PathUnescape(content); err == nil {
					content = decoded
				}
				switch name {
				case "vault":
					if content != "" {
						payload["vault"] = content
					}
				case "file", "filepath":
					if content != "" {
						payload["file"] = content
					}
				}
			}
		}
		if title != "" && payload["file"] == "" {
			payload["file"] = title
		}
		return Reference{PluginID: "obsidian", Payload: payload}
	}
	payload := map[string]string{"url": value}
	if title != "" {
		payload["title"] = title
	}
	return Reference{PluginID: "url", Payload: payload}
}

// Describe projects title and availability without opening anything.
func Describe(reference Reference) OpenReference {
	if reference.PluginID == "finder" {
		return DescribeWith(reference, nil)
	}
	return describePlain(reference)
}

func describePlain(reference Reference) OpenReference {
	result := OpenReference{Reference: reference, Available: true}
	if bookmark := reference.Payload["bookmark"]; bookmark != "" {
		result.Bookmark = bookmark
	}
	switch reference.PluginID {
	case "finder":
		path := ResolvedFilePath(reference)
		if path == "" {
			result.Available = false
			result.Problem = "The linked file reference is unavailable."
			return result
		}
		result.Title = filepath.Base(path)
		if _, err := os.Stat(path); err != nil {
			result.Available = false
			if errors.Is(err, os.ErrNotExist) {
				result.Problem = "The linked file could not be found."
			} else {
				result.Problem = "The linked file is unavailable: " + err.Error()
			}
		}
	case "url", "outlook":
		if raw := reference.Payload["url"]; raw != "" {
			if parsed, err := url.Parse(raw); err == nil && parsed.Scheme != "" {
				result.Available = true
			} else {
				result.Available = false
				result.Problem = "The linked URL is unavailable."
			}
			switch reference.PluginID {
			case "url":
				result.Title = firstNonEmpty(reference.Payload["title"], hostOf(raw))
			default:
				result.Title = firstNonEmpty(reference.Payload["subject"], raw)
			}
		} else {
			result.Available = false
			result.Problem = "The linked URL is unavailable."
		}
	case "obsidian":
		result.Available = reference.Payload["file"] != "" || reference.Payload["url"] != ""
		result.Title = firstNonEmpty(reference.Payload["file"], reference.Payload["url"])
		if !result.Available {
			result.Problem = "The linked Obsidian note is unavailable."
		}
	default:
		result.Available = false
		result.Problem = "No importer can open this reference."
	}
	return result
}

// ResolvedFilePath returns a stored Finder path. macOS security-scoped bookmark
// data cannot be resolved by the portable runtime; the path is retained and
// unresolved bookmark records stay visible in migration reports.
func ResolvedFilePath(reference Reference) string {
	if path := strings.TrimSpace(reference.Payload["path"]); path != "" {
		return expandTilde(path)
	}
	return ""
}

// Open dispatches through the device-local adapter. It never writes or reads
// the target beyond the availability check.
func Open(reference OpenReference, opener Opener) error {
	if !reference.Available {
		if reference.Problem != "" {
			return fmt.Errorf("%w: %s", ErrUnavailable, reference.Problem)
		}
		return ErrUnavailable
	}
	if opener == nil {
		return errors.New("no Linkage opener is configured")
	}
	switch reference.Reference.PluginID {
	case "finder":
		path := ResolvedFilePath(reference.Reference)
		if path == "" {
			return fmt.Errorf("%w: the linked file reference is unavailable", ErrUnavailable)
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%w: the linked file could not be found", ErrUnavailable)
		}
		return opener.OpenPath(path)
	case "url", "outlook", "obsidian":
		raw := reference.Reference.Payload["url"]
		if raw == "" {
			return fmt.Errorf("%w: the reference has no openable target", ErrUnavailable)
		}
		return opener.OpenURL(raw)
	default:
		if raw := reference.Reference.Payload["url"]; raw != "" {
			return opener.OpenURL(raw)
		}
		return fmt.Errorf("%w: no importer can open this reference", ErrUnavailable)
	}
}

func findEntry(history []Entry, id string) *Entry {
	for index := range history {
		if strings.EqualFold(history[index].ID, id) {
			return &history[index]
		}
	}
	return nil
}

func hostOf(raw string) string {
	if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return raw
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// Entry decoding accepts both the current reference shape and Linkage v2
// entries that stored a Finder path/bookmark directly.
func (e *Entry) UnmarshalJSON(data []byte) error {
	var shape struct {
		ID           string     `json:"id"`
		Reference    *Reference `json:"reference"`
		LastCopiedAt Time       `json:"lastCopiedAt"`
		LinkedIDs    []string   `json:"linkedIDs"`
		Path         *string    `json:"path"`
		Bookmark     *string    `json:"bookmark"`
	}
	if err := json.Unmarshal(data, &shape); err != nil {
		return err
	}
	e.ID = shape.ID
	e.LastCopiedAt = shape.LastCopiedAt
	e.LinkedIDs = shape.LinkedIDs
	if shape.Reference != nil {
		e.Reference = *shape.Reference
		return nil
	}
	if shape.Path == nil {
		return errors.New("Linkage history entry has no reference")
	}
	payload := map[string]string{"path": *shape.Path}
	if shape.Bookmark != nil && *shape.Bookmark != "" {
		payload["bookmark"] = *shape.Bookmark
	}
	e.Reference = Reference{PluginID: "finder", Payload: payload}
	return nil
}
