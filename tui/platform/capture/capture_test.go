package capture

import (
	"errors"
	"strings"
	"testing"

	"crow/tui/internal/linkage"
)

type fakeRunner struct {
	outputs map[string]string
	errors  map[string]error
	calls   []string
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	joined := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, joined)
	for key, err := range f.errors {
		if strings.Contains(joined, key) {
			return "", err
		}
	}
	for key, output := range f.outputs {
		if strings.Contains(joined, key) {
			return output, nil
		}
	}
	return "", errors.New("unexpected command: " + joined)
}

func getenv(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLinuxRequiresAnExplicitCaptureCommand(t *testing.T) {
	if got := Provider("linux", getenv(map[string]string{}), &fakeRunner{}); got != nil {
		t.Errorf("linux provider = %#v, want nil without an explicit command", got)
	}
}

func TestConfiguredCaptureCommandParsesReferenceJSON(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{
		"capture-helper": `{"pluginID":"url","payload":{"url":"https://example.test/a","title":"A"}}`,
	}}
	capturer := Provider("linux", getenv(map[string]string{"CROW_LINKAGE_CAPTURE_CMD": "/opt/capture-helper --json"}), runner)
	if capturer == nil {
		t.Fatal("configured provider is nil")
	}
	reference, err := capturer.CaptureFrontmost()
	if err != nil {
		t.Fatal(err)
	}
	if reference.PluginID != "url" || reference.Payload["url"] != "https://example.test/a" || reference.Payload["title"] != "A" {
		t.Errorf("reference = %#v", reference)
	}
}

func TestConfiguredCaptureCommandAcceptsFlatTargetsAndRejectsGarbage(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{
		"flat-helper": `{"url":"outlook://message/1","title":"Re: Project"}`,
		"bad-helper":  `not json`,
	}}
	reference, err := Provider("linux", getenv(map[string]string{"CROW_LINKAGE_CAPTURE_CMD": "flat-helper"}), runner).CaptureFrontmost()
	if err != nil || reference.PluginID != "outlook" || reference.Payload["subject"] != "Re: Project" {
		t.Errorf("flat reference = %#v, %v", reference, err)
	}
	if _, err := Provider("linux", getenv(map[string]string{"CROW_LINKAGE_CAPTURE_CMD": "bad-helper"}), runner).CaptureFrontmost(); err == nil {
		t.Error("malformed provider output succeeded")
	}
}

func TestMacFinderCaptureUsesFixedScripts(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{
		"frontmost":    "com.apple.finder",
		"selection as": "/Users/me/Report.pdf",
	}}
	capturer := Provider("darwin", getenv(map[string]string{}), runner)
	reference, err := capturer.CaptureFrontmost()
	if err != nil {
		t.Fatal(err)
	}
	if reference.PluginID != "finder" || reference.Payload["path"] != "/Users/me/Report.pdf" {
		t.Errorf("reference = %#v", reference)
	}
	if len(runner.calls) != 2 || !strings.Contains(runner.calls[0], "System Events") {
		t.Errorf("calls = %v", runner.calls)
	}
}

func TestMacBrowserCaptureAndUnknownAppAreDistinct(t *testing.T) {
	chrome := &fakeRunner{outputs: map[string]string{
		"frontmost":  "com.google.Chrome",
		"active tab": "https://example.test/page\nExample Page",
	}}
	reference, err := Provider("darwin", getenv(map[string]string{}), chrome).CaptureFrontmost()
	if err != nil || reference.PluginID != "url" || reference.Payload["title"] != "Example Page" {
		t.Errorf("chrome reference = %#v, %v", reference, err)
	}

	unknown := &fakeRunner{outputs: map[string]string{"frontmost": "com.example.Editor"}}
	_, err = Provider("darwin", getenv(map[string]string{}), unknown).CaptureFrontmost()
	if !errors.Is(err, linkage.ErrNoPlugin) || !strings.Contains(err.Error(), "com.example.Editor") {
		t.Errorf("unknown app error = %v", err)
	}
}

func TestMacAutomationDenialIsActionable(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"frontmost": "com.apple.Safari"},
		errors:  map[string]error{"front document": errors.New("execution error: Not authorized to send Apple events to Safari. (-1743)")},
	}
	_, err := Provider("darwin", getenv(map[string]string{}), runner).CaptureFrontmost()
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "automation") {
		t.Errorf("denied error = %v", err)
	}
}

func TestMacObsidianFallsBackToClipboardURLWithoutGuessing(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{
		"frontmost": "md.obsidian",
		"clipboard": "obsidian://open?vault=V&file=Daily",
	}}
	reference, err := Provider("darwin", getenv(map[string]string{}), runner).CaptureFrontmost()
	if err != nil || reference.PluginID != "obsidian" || reference.Payload["file"] != "Daily" {
		t.Errorf("obsidian reference = %#v, %v", reference, err)
	}

	empty := &fakeRunner{outputs: map[string]string{"frontmost": "md.obsidian", "clipboard": "unrelated"}}
	_, err = Provider("darwin", getenv(map[string]string{}), empty).CaptureFrontmost()
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "obsidian") {
		t.Errorf("obsidian error = %v", err)
	}
}
