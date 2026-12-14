// Package capture contains Crow's device-local frontmost-app capture adapters.
// Portable Linkage rules stay in internal/linkage; this package only talks to
// the operating system and never writes a target.
package capture

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"crow/tui/internal/linkage"
)

// Runner runs one command without a shell. Tests inject a recorder.
type Runner interface {
	Run(name string, args ...string) (string, error)
}

// Provider returns a capturer for the platform. Linux has no standard
// frontmost-app query, so it returns nil unless CROW_LINKAGE_CAPTURE_CMD is
// explicitly configured. macOS uses fixed osascript plugins and reports
// unknown apps and denied Automation permission.
func Provider(goos string, getenv func(string) string, runner Runner) linkage.Capturer {
	if runner == nil {
		runner = execRunner{}
	}
	if command := strings.TrimSpace(getenv("CROW_LINKAGE_CAPTURE_CMD")); command != "" {
		fields := strings.Fields(command)
		if len(fields) == 0 {
			return nil
		}
		return commandCapturer{name: fields[0], args: fields[1:], runner: runner}
	}
	if goos == "darwin" {
		return macCapturer{runner: runner}
	}
	return nil
}

type commandCapturer struct {
	name   string
	args   []string
	runner Runner
}

func (c commandCapturer) CaptureFrontmost() (linkage.Reference, error) {
	output, err := c.runner.Run(c.name, c.args...)
	if err != nil {
		return linkage.Reference{}, fmt.Errorf("the configured Linkage capture command failed: %w", err)
	}
	return decodeReference(output)
}

func decodeReference(output string) (linkage.Reference, error) {
	var shape struct {
		PluginID string            `json:"pluginID"`
		Payload  map[string]string `json:"payload"`
		Title    string            `json:"title"`
		URL      string            `json:"url"`
		Path     string            `json:"path"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &shape); err != nil {
		return linkage.Reference{}, fmt.Errorf("the Linkage capture adapter returned invalid JSON: %w", err)
	}
	if strings.TrimSpace(shape.PluginID) != "" {
		payload := shape.Payload
		if payload == nil {
			payload = map[string]string{}
		}
		if shape.Title != "" {
			switch {
			case shape.PluginID == "outlook" && payload["subject"] == "":
				payload["subject"] = shape.Title
			case payload["title"] == "" && payload["subject"] == "":
				payload["title"] = shape.Title
			}
		}
		return linkage.Reference{PluginID: shape.PluginID, Payload: payload}, nil
	}
	switch {
	case strings.TrimSpace(shape.Path) != "":
		return linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": shape.Path}}, nil
	case strings.TrimSpace(shape.URL) != "":
		return linkage.ReferenceForURL(shape.URL, shape.Title), nil
	default:
		return linkage.Reference{}, errors.New("the Linkage capture adapter returned no URL or path")
	}
}

type macCapturer struct {
	runner Runner
}

const frontmostScript = `tell application "System Events" to get bundle identifier of first application process whose frontmost is true`

func (c macCapturer) CaptureFrontmost() (linkage.Reference, error) {
	bundle, err := c.script(frontmostScript)
	if err != nil {
		return linkage.Reference{}, describeAppleScriptError("", err)
	}
	bundle = strings.TrimSpace(bundle)
	switch bundle {
	case "com.apple.finder":
		path, err := c.script(`tell application "Finder" to get POSIX path of (item 1 of (selection as alias list))`)
		if err != nil {
			if isNoSelection(err) {
				return linkage.Reference{}, errors.New("No file selected in Finder.")
			}
			return linkage.Reference{}, describeAppleScriptError("Finder", err)
		}
		path = strings.TrimSpace(path)
		if path == "" {
			return linkage.Reference{}, errors.New("No file selected in Finder.")
		}
		return linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": path}}, nil
	case "com.apple.Safari":
		return c.browser("Safari", `tell application "Safari" to return (URL of front document) & linefeed & (name of front document)`)
	case "com.google.Chrome":
		return c.browser("Google Chrome", `tell application "Google Chrome" to return (URL of active tab of front window) & linefeed & (title of active tab of front window)`)
	case "company.thebrowser.Browser", "company.thebrowser.Arc":
		return c.browser("Arc", `tell application "Arc" to return (URL of active tab of front window) & linefeed & (title of active tab of front window)`)
	case "com.microsoft.edgemac":
		return c.browser("Microsoft Edge", `tell application "Microsoft Edge" to return (URL of active tab of front window) & linefeed & (title of active tab of front window)`)
	case "com.brave.Browser":
		return c.browser("Brave Browser", `tell application "Brave Browser" to return (URL of active tab of front window) & linefeed & (title of active tab of front window)`)
	case "com.microsoft.Outlook":
		return c.outlook()
	case "md.obsidian":
		return c.obsidian()
	default:
		return linkage.Reference{}, fmt.Errorf("%w: %s", linkage.ErrNoPlugin, bundle)
	}
}

func (c macCapturer) browser(app, script string) (linkage.Reference, error) {
	raw, err := c.script(script)
	if err != nil {
		return linkage.Reference{}, describeAppleScriptError(app, err)
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	url := strings.TrimSpace(lines[0])
	if url == "" {
		return linkage.Reference{}, fmt.Errorf("No active tab in %s.", app)
	}
	title := ""
	if len(lines) > 1 {
		title = strings.TrimSpace(strings.Join(lines[1:], " "))
	}
	return linkage.ReferenceForURL(url, title), nil
}

func (c macCapturer) outlook() (linkage.Reference, error) {
	raw, err := c.script(`the clipboard as text`)
	if err != nil {
		return linkage.Reference{}, describeAppleScriptError("Microsoft Outlook", err)
	}
	value := strings.TrimSpace(raw)
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "outlook://") || strings.HasPrefix(lower, "ms-outlook://") {
		return linkage.ReferenceForURL(value, ""), nil
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return linkage.Reference{PluginID: "outlook", Payload: map[string]string{"url": value}}, nil
	}
	return linkage.Reference{}, errors.New("No Outlook message link was on the clipboard. Use Outlook's Copy Link command, or grant Automation permission.")
}

func (c macCapturer) obsidian() (linkage.Reference, error) {
	raw, err := c.script(`the clipboard as text`)
	if err != nil {
		return linkage.Reference{}, describeAppleScriptError("Obsidian", err)
	}
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "obsidian://") {
		return linkage.Reference{}, errors.New("No obsidian:// URL was on the clipboard. Copy the Obsidian URL or grant System Events Automation permission.")
	}
	return linkage.ReferenceForURL(value, ""), nil
}

func (c macCapturer) script(body string) (string, error) {
	return c.runner.Run("/usr/bin/osascript", "-e", body)
}

func describeAppleScriptError(app string, err error) error {
	message := err.Error()
	lower := strings.ToLower(message)
	if strings.Contains(lower, "not authorized") || strings.Contains(lower, "not allowed") ||
		strings.Contains(lower, "-1743") || strings.Contains(lower, "automation") {
		target := "the frontmost app"
		if app != "" {
			target = app
		}
		return fmt.Errorf("macOS Automation permission for %s was denied. Grant access in System Settings → Privacy & Security → Automation, then retry. (%s)", target, message)
	}
	if app == "" {
		return fmt.Errorf("the frontmost app could not be read: %w", err)
	}
	return fmt.Errorf("%s could not be captured: %w", app, err)
}

func isNoSelection(err error) bool {
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "-1728") || strings.Contains(lower, "can’t get item 1") ||
		strings.Contains(lower, "can't get item 1") || strings.Contains(lower, "invalid index")
}

type execRunner struct{}

func (execRunner) Run(name string, args ...string) (string, error) {
	output, err := exec.Command(name, args...).Output()
	return string(output), err
}
