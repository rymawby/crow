package markdown

import "testing"

func TestKanbanMarkerRequiresFrontMatter(t *testing.T) {
	cases := []struct {
		name     string
		markdown string
		want     bool
	}{
		{"board", "---\nkanban-plugin: board\n---\n## To do\n", true},
		{"basic", "\uFEFF---\r\nkanban-plugin: basic\r\n---\r\n## To do\r\n", true},
		{"headings only", "## To do\n- [ ] Card\n", false},
		{"other plugin value", "---\nkanban-plugin: list\n---\n## To do\n", false},
		{"marker after body", "## To do\n---\nkanban-plugin: board\n---\n", false},
		{"complex key does not panic", "---\n? [complex, key]\n: ignored\nkanban-plugin: board\n---\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsKanbanBoard(tc.markdown); got != tc.want {
				t.Errorf("IsKanbanBoard = %v, want %v", got, tc.want)
			}
		})
	}
}
