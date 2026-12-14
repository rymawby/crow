package automation

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// FrontMatter returns scalar string bindings from a Markdown document's leading
// YAML front matter. Complex values are ignored rather than stringified, so a
// nested project object cannot silently become an executable input.
func FrontMatter(markdown string) map[string]string {
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return nil
	}
	remainder := normalized[len("---\n"):]
	end := strings.Index(remainder, "\n---")
	if end < 0 {
		return nil
	}
	block := remainder[:end]
	var values map[string]any
	if err := yaml.Unmarshal([]byte(block), &values); err != nil {
		return nil
	}
	result := map[string]string{}
	for key, value := range values {
		switch typed := value.(type) {
		case string:
			result[key] = typed
		case int, int64, uint64, float64, bool:
			result[key] = fmt.Sprint(typed)
		case nil:
			// An explicit empty value is not a present input.
		default:
			// Maps, slices and other structured values remain data-only and are
			// not exposed as scalar action bindings.
		}
	}
	return result
}
