package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Keybindings are the configurable session-view keys. Defaults do not collide
// with the terminal's reserved ctrl+s/ctrl+c/q/edit keys or Neovim's normal
// input, because session chords are intercepted before pane routing.
type Keybindings struct {
	Leader      string `json:"leader"`
	EditCard    string `json:"editCard"`
	AgentEntry  string `json:"agentEntry"`
	PaneSwitch  string `json:"paneSwitch"`
	ReturnBoard string `json:"returnBoard"`
	ReturnSplit string `json:"returnSplit"`
	ResetEditor string `json:"resetEditor"`
	ResetAgent  string `json:"resetAgent"`
	ResetBoth   string `json:"resetBoth"`
	History     string `json:"history"`
	// Active-tab navigation alternatives work in every Crow screen. They do
	// not replace the unambiguous Super+Shift shortcuts; they make every tab
	// reachable on terminals that cannot transmit Command/Super chords.
	PreviousTab string `json:"previousTab"`
	NextTab     string `json:"nextTab"`
	TabList     string `json:"tabList"`
}

func DefaultKeybindings() Keybindings {
	return Keybindings{
		Leader:      "space",
		EditCard:    "leader leader",
		AgentEntry:  "leader A",
		PaneSwitch:  "ctrl+g",
		ReturnBoard: "ctrl+b",
		ReturnSplit: "ctrl+o",
		ResetEditor: "ctrl+r",
		ResetAgent:  "ctrl+n",
		ResetBoth:   "ctrl+shift+r",
		History:     "ctrl+t",
		PreviousTab: "ctrl+alt+p",
		NextTab:     "ctrl+alt+n",
		TabList:     "ctrl+alt+a",
	}
}

func DefaultKeybindingsPath(workspacePath string, getenv func(string) string) string {
	if getenv != nil {
		if value := strings.TrimSpace(getenv("CROW_KEYBINDINGS_PATH")); value != "" {
			return value
		}
	}
	return filepath.Join(filepath.Dir(workspacePath), "keybindings.json")
}

// LoadKeybindings reads a JSON object overriding any subset of the defaults.
// Unknown keys and empty values are rejected so a typo is visible instead of
// silently disabling a shortcut. Missing files use defaults.
func LoadKeybindings(path string) (Keybindings, error) {
	bindings := DefaultKeybindings()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && strings.TrimSpace(string(data)) == "") {
		return bindings, nil
	}
	if err != nil {
		return bindings, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return bindings, fmt.Errorf("keybindings.json is not valid JSON: %w", err)
	}
	known := map[string]*string{
		"leader": &bindings.Leader, "editCard": &bindings.EditCard,
		"agentEntry": &bindings.AgentEntry, "paneSwitch": &bindings.PaneSwitch,
		"returnBoard": &bindings.ReturnBoard, "returnSplit": &bindings.ReturnSplit,
		"resetEditor": &bindings.ResetEditor, "resetAgent": &bindings.ResetAgent,
		"resetBoth": &bindings.ResetBoth, "history": &bindings.History,
		"previousTab": &bindings.PreviousTab, "prevTab": &bindings.PreviousTab,
		"previousActiveTab": &bindings.PreviousTab, "activePrevious": &bindings.PreviousTab,
		"nextTab": &bindings.NextTab, "activeNext": &bindings.NextTab,
		"nextActiveTab": &bindings.NextTab, "activeNextTab": &bindings.NextTab,
		"tabList": &bindings.TabList, "activeTabList": &bindings.TabList,
		"activeTabs": &bindings.TabList, "activeList": &bindings.TabList,
	}
	for name, target := range known {
		rawValue, ok := raw[name]
		if !ok {
			continue
		}
		var value string
		if err := json.Unmarshal(rawValue, &value); err != nil {
			return bindings, fmt.Errorf("keybinding %q must be a string", name)
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return bindings, fmt.Errorf("keybinding %q cannot be empty", name)
		}
		*target = value
	}
	return bindings, nil
}

// SplitBinding turns "ctrl+shift+r" or "leader leader" into normalized tokens.
func SplitBinding(binding string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(binding)))
	if len(fields) == 0 {
		return nil
	}
	var tokens []string
	for _, field := range fields {
		if field == "leader" {
			tokens = append(tokens, field)
			continue
		}
		parts := strings.Split(field, "+")
		if len(parts) > 1 {
			valid := true
			for _, part := range parts {
				if strings.TrimSpace(part) == "" {
					valid = false
				}
			}
			if valid {
				tokens = append(tokens, field)
				continue
			}
		}
		tokens = append(tokens, field)
	}
	return tokens
}
