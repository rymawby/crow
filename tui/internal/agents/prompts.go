package agents

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// PromptTemplate is one row in the joined-prompt chooser. The built-in spec
// prompt keeps the reserved `s` key; custom Markdown prompts use numeric keys.
type PromptTemplate struct {
	ID   string
	Name string
	Text string
	Key  string
}

const SpecName = "Write a spec"

const SpecText = "Write or revise this Markdown as a complete feature specification. " +
	"State the problem and outcome, scope and constraints, observable acceptance " +
	"criteria, design decisions, test plan, and remaining evidence gaps. Keep every " +
	"claim tied to behaviour that can be verified."

// Prompts always returns the built-in prompt. A non-empty folder adds readable
// Markdown files by filename order; unreadable files are skipped so the
// built-in prompt remains available.
func Prompts(folder string) []PromptTemplate {
	result := []PromptTemplate{{ID: NewID(), Name: SpecName, Text: SpecText, Key: "s"}}
	if strings.TrimSpace(folder) == "" {
		return result
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return result
	}
	var files []os.DirEntry
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		files = append(files, entry)
	}
	sort.SliceStable(files, func(i, j int) bool {
		left, right := strings.ToLower(files[i].Name()), strings.ToLower(files[j].Name())
		if left == right {
			return files[i].Name() < files[j].Name()
		}
		return left < right
	})
	for index, entry := range files {
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		result = append(result, PromptTemplate{
			ID:   NewID(),
			Name: name,
			Text: string(data),
			Key:  strconv.Itoa(index%9 + 1),
		})
	}
	return result
}

type PromptMenuResultKind int

const (
	PromptSelected PromptMenuResultKind = iota
	PromptPage
	PromptCancel
)

type PromptMenuResult struct {
	Kind     PromptMenuResultKind
	PromptID string
}

// PromptMenu pages custom prompts without changing the stored catalog. The
// built-in prompt stays visible on every page and keeps `s`.
type PromptMenu struct {
	Prompts []PromptTemplate
	page    int
}

func NewPromptMenu(prompts []PromptTemplate) *PromptMenu {
	return &PromptMenu{Prompts: prompts}
}

func (m *PromptMenu) Page() int { return m.page }

func (m *PromptMenu) Visible() []PromptTemplate {
	if m == nil || len(m.Prompts) == 0 {
		return nil
	}
	builtIn := []PromptTemplate{}
	customStart := 0
	if m.Prompts[0].Key == "s" {
		builtIn = []PromptTemplate{m.Prompts[0]}
		customStart = 1
	}
	start := customStart
	if m.page > 0 {
		start = customStart + 8 + (m.page-1)*9
	}
	end := 0
	if m.page == 0 {
		end = min(len(m.Prompts), customStart+8)
	} else {
		end = min(len(m.Prompts), start+9)
	}
	if start >= end {
		return builtIn
	}
	return append(builtIn, m.Prompts[start:end]...)
}

func (m *PromptMenu) HasMorePages() bool {
	if m == nil {
		return false
	}
	builtInCount := 0
	if len(m.Prompts) > 0 && m.Prompts[0].Key == "s" {
		builtInCount = 1
	}
	return len(m.Prompts) > builtInCount+8+m.page*9
}

func (m *PromptMenu) Back() bool {
	if m == nil || m.page == 0 {
		return false
	}
	m.page--
	return true
}

func (m *PromptMenu) Select(key string) PromptMenuResult {
	if m == nil {
		return PromptMenuResult{Kind: PromptCancel}
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "s" {
		for _, prompt := range m.Prompts {
			if prompt.Key == "s" {
				return PromptMenuResult{Kind: PromptSelected, PromptID: prompt.ID}
			}
		}
		return PromptMenuResult{Kind: PromptCancel}
	}
	if key == "0" {
		if !m.HasMorePages() {
			return PromptMenuResult{Kind: PromptCancel}
		}
		m.page++
		return PromptMenuResult{Kind: PromptPage}
	}
	rows := m.Visible()
	var custom []PromptTemplate
	for _, prompt := range rows {
		if prompt.Key != "s" {
			custom = append(custom, prompt)
		}
	}
	if number, err := strconv.Atoi(key); err == nil {
		if number < 1 || number > 9 || number > len(custom) {
			return PromptMenuResult{Kind: PromptCancel}
		}
		return PromptMenuResult{Kind: PromptSelected, PromptID: custom[number-1].ID}
	}
	for _, prompt := range custom {
		if strings.HasPrefix(strings.ToLower(prompt.Name), key) {
			return PromptMenuResult{Kind: PromptSelected, PromptID: prompt.ID}
		}
	}
	return PromptMenuResult{Kind: PromptCancel}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
