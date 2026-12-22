// Package host is the TUI-only orchestration boundary for column automations
// and manual T3 Code handoff. It joins the portable domain packages to one
// revision-checked workspace, persists committed-event claims before dispatch,
// and keeps every process or provider behind an injected boundary.
package host

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/handoff"
	"crow/tui/internal/orchestration"
	"crow/tui/internal/workspace"
)

// Options builds one host session. Tests inject ScriptExecutor, T3Launcher and
// T3CLI/T3Runner with Projects so no live process, service or agent is started.
type Options struct {
	WorkspacePath    string
	SessionRoot      string
	AutomationFolder string
	T3ProjectsPath   string
	T3CLIPath        string
	Getenv           func(string) string
	GOOS             string
	Now              func() time.Time
	ScriptExecutor   automation.ScriptExecutor
	T3Launcher       automation.T3Launcher
	T3Runner         handoff.Runner
	T3CLI            *handoff.CLI
	Projects         []handoff.Project
	ExecutableExists func(string) bool
}

type Host struct {
	workspacePath   string
	sessionRoot     string
	folder          string
	catalogPath     string
	cliPath         string
	projects        []handoff.Project
	scripts         automation.ScriptExecutor
	launcher        automation.T3Launcher
	runner          handoff.Runner
	t3cli           *handoff.CLI
	now             func() time.Time
	getenv          func(string) string
	goos            string
	executableCheck func(string) bool
}

type Settings struct {
	WorkspacePath        string
	AutomationFolder     string
	T3ProjectsPath       string
	T3CLIPath            string
	RulesPath            string
	ScriptRevisions      map[string]string
	Projects             []handoff.Project
	CLIAvailable         bool
	AgentDefaultProvider agents.ProviderID
	RolesConfigPath      string
}

type SettingsUpdate struct {
	AutomationFolder     *string
	T3ProjectsPath       *string
	T3CLIPath            *string
	AgentDefaultProvider *string
}

// AgentDefaultProvider resolves the configured default without probing the
// host. An empty setting uses Pi.
func AgentDefaultProvider(configured agents.ProviderID) agents.ProviderID {
	if configured == "" {
		return agents.ProviderPi
	}
	return configured
}

// ValidateAgentProvider accepts the adapters the terminal can name. An
// unavailable adapter can still be configured; the session then reports its
// specific reason instead of switching silently.
func ValidateAgentProvider(value string) (agents.ProviderID, error) {
	provider := agents.ProviderID(strings.TrimSpace(value))
	switch provider {
	case "", agents.ProviderPi, agents.ProviderCodex, agents.ProviderClaude, agents.ProviderOpenCode:
		return provider, nil
	default:
		return "", fmt.Errorf("unknown agent provider %q; choose pi, codex, claude or opencode", value)
	}
}

func Open(options Options) (*Host, error) {
	if options.Getenv == nil {
		options.Getenv = os.Getenv
	}
	if options.GOOS == "" {
		options.GOOS = runtime.GOOS
	}
	if options.WorkspacePath == "" {
		path, err := workspace.DefaultPath(options.Getenv, options.GOOS)
		if err != nil {
			return nil, err
		}
		options.WorkspacePath = path
	}
	ws, err := workspace.Load(options.WorkspacePath)
	if err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	sessionRoot, err := resolveSessionRoot(options, options.WorkspacePath)
	if err != nil {
		return nil, err
	}
	h := &Host{
		workspacePath:   options.WorkspacePath,
		sessionRoot:     sessionRoot,
		folder:          resolveFolder(options, ws),
		catalogPath:     resolveCatalogPath(options, ws),
		projects:        options.Projects,
		scripts:         options.ScriptExecutor,
		launcher:        options.T3Launcher,
		runner:          options.T3Runner,
		t3cli:           options.T3CLI,
		now:             options.Now,
		getenv:          options.Getenv,
		goos:            options.GOOS,
		executableCheck: options.ExecutableExists,
	}
	h.cliPath = resolveCLIPath(options, ws, h.executableCheck)
	return h, nil
}

func resolveSessionRoot(options Options, workspacePath string) (string, error) {
	candidate := strings.TrimSpace(options.SessionRoot)
	if candidate == "" && options.Getenv != nil {
		candidate = strings.TrimSpace(options.Getenv("CROW_SESSION_ROOT"))
	}
	if candidate == "" {
		candidate = filepath.Join(filepath.Dir(workspacePath), "sessions")
	}
	return filepath.Abs(candidate)
}

func (h *Host) nowTime() time.Time {
	if h.now == nil {
		return time.Now()
	}
	return h.now()
}

// Workspace reloads the latest durable terminal workspace.
func (h *Host) Workspace() (*workspace.Workspace, error) {
	return workspace.Load(h.workspacePath)
}

func (h *Host) Settings() (Settings, error) {
	folder := h.automationFolder()
	scripts := automation.ScriptRevisionsFromFolder(folder)
	provider := agents.ProviderID("")
	if ws, err := workspace.Load(h.workspacePath); err == nil {
		provider = AgentDefaultProvider(ws.AgentDefaultProvider)
	} else {
		return Settings{}, err
	}
	return Settings{
		WorkspacePath:        h.workspacePath,
		AutomationFolder:     folder,
		T3ProjectsPath:       h.catalogPath,
		T3CLIPath:            h.cliPath,
		RulesPath:            filepath.Join(folder, "rules.yaml"),
		ScriptRevisions:      scripts,
		Projects:             h.loadProjects(),
		CLIAvailable:         strings.TrimSpace(h.cliPath) != "",
		AgentDefaultProvider: provider,
		RolesConfigPath:      orchestration.DefaultRolesPath(h.workspacePath, h.getenv),
	}, nil
}

// SaveSettings persists user-configured automation and T3 locations. It never
// grants automation permission; AcknowledgeAutomation does that explicitly.
func (h *Host) SaveSettings(update SettingsUpdate) (Settings, error) {
	if update.AutomationFolder != nil {
		folder := strings.TrimSpace(*update.AutomationFolder)
		if folder != "" {
			absolute, err := filepath.Abs(folder)
			if err != nil {
				return Settings{}, err
			}
			if err := os.MkdirAll(absolute, 0o700); err != nil {
				return Settings{}, err
			}
			folder = absolute
		}
		h.folder = folder
	}
	if update.T3ProjectsPath != nil {
		h.catalogPath = strings.TrimSpace(*update.T3ProjectsPath)
	}
	if update.T3CLIPath != nil {
		h.cliPath = strings.TrimSpace(*update.T3CLIPath)
	}
	var provider agents.ProviderID
	if update.AgentDefaultProvider != nil {
		validated, err := ValidateAgentProvider(*update.AgentDefaultProvider)
		if err != nil {
			return Settings{}, err
		}
		provider = validated
	}
	if err := workspace.Mutate(h.workspacePath, func(ws *workspace.Workspace) error {
		if update.AutomationFolder != nil {
			ws.AutomationFolder = h.folder
		}
		if update.T3ProjectsPath != nil {
			ws.T3ProjectsPath = h.catalogPath
		}
		if update.T3CLIPath != nil {
			ws.T3CLIPath = h.cliPath
		}
		if update.AgentDefaultProvider != nil {
			ws.AgentDefaultProvider = provider
		}
		return nil
	}); err != nil {
		return Settings{}, err
	}
	return h.Settings()
}

func (h *Host) automationFolder() string {
	if strings.TrimSpace(h.folder) != "" {
		return h.folder
	}
	home, _ := os.UserHomeDir()
	if h.goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "CrowTerminal", "automation")
	}
	if config := strings.TrimSpace(h.getenv("XDG_CONFIG_HOME")); config != "" {
		return filepath.Join(config, "crow", "automation")
	}
	return filepath.Join(home, ".config", "crow", "automation")
}

func (h *Host) rulesPath() string {
	return filepath.Join(h.automationFolder(), "rules.yaml")
}

func resolveFolder(options Options, ws *workspace.Workspace) string {
	if value := strings.TrimSpace(options.AutomationFolder); value != "" {
		return cleanAbsolute(value)
	}
	if value := strings.TrimSpace(ws.AutomationFolder); value != "" {
		return cleanAbsolute(value)
	}
	if options.Getenv != nil {
		if value := strings.TrimSpace(options.Getenv("CROW_AUTOMATION_FOLDER")); value != "" {
			return cleanAbsolute(value)
		}
	}
	home, _ := os.UserHomeDir()
	switch goos(options.GOOS) {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "CrowTerminal", "automation")
	default:
		if options.Getenv != nil {
			if config := strings.TrimSpace(options.Getenv("XDG_CONFIG_HOME")); config != "" {
				return filepath.Join(config, "crow", "automation")
			}
		}
		return filepath.Join(home, ".config", "crow", "automation")
	}
}

func resolveCatalogPath(options Options, ws *workspace.Workspace) string {
	if value := strings.TrimSpace(options.T3ProjectsPath); value != "" {
		return cleanAbsolute(value)
	}
	if value := strings.TrimSpace(ws.T3ProjectsPath); value != "" {
		return cleanAbsolute(value)
	}
	if options.Getenv != nil {
		if value := strings.TrimSpace(options.Getenv("CROW_T3_PROJECTS_PATH")); value != "" {
			return cleanAbsolute(value)
		}
	}
	return handoff.DefaultCatalogPath(options.Getenv, goos(options.GOOS), "")
}

func resolveCLIPath(options Options, ws *workspace.Workspace, exists func(string) bool) string {
	if value := strings.TrimSpace(options.T3CLIPath); value != "" {
		return value
	}
	if value := strings.TrimSpace(ws.T3CLIPath); value != "" {
		return value
	}
	if exists == nil {
		exists = isExecutable
	}
	return handoff.DiscoverExecutable(options.Getenv, exists)
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func cleanAbsolute(value string) string {
	if absolute, err := filepath.Abs(value); err == nil {
		return filepath.Clean(absolute)
	}
	return filepath.Clean(value)
}

func goos(value string) string {
	if strings.TrimSpace(value) == "" {
		return runtime.GOOS
	}
	return value
}

func (h *Host) loadProjects() []handoff.Project {
	if h.projects != nil {
		return append([]handoff.Project(nil), h.projects...)
	}
	inline := ""
	if h.getenv != nil {
		inline = h.getenv("CROW_T3_PROJECTS")
	}
	return handoff.LoadCatalog(h.catalogPath, inline)
}

func (h *Host) cli() *handoff.CLI {
	if h.t3cli != nil {
		return h.t3cli
	}
	runner := h.runner
	if runner == nil {
		runner = handoff.OSRunner{}
	}
	return &handoff.CLI{Executable: h.cliPath, Runner: runner, Timeout: 30 * time.Second}
}

func (h *Host) t3Launcher() automation.T3Launcher {
	if h.launcher != nil {
		return h.launcher
	}
	return &handoff.Launcher{Projects: h.loadProjects(), CLI: h.cli()}
}

func (h *Host) scriptExecutor() automation.ScriptExecutor {
	if h.scripts != nil {
		return h.scripts
	}
	return automation.OSScriptExecutor{}
}
