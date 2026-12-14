package automation

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// OSScriptExecutor runs only the acknowledged script path with its configured
// interpreter. It never invokes a shell and passes card data exclusively on
// standard input.
type OSScriptExecutor struct{}

func (OSScriptExecutor) Run(request ScriptRequest) ScriptResult {
	parts := strings.Fields(request.Interpreter)
	scriptPath := request.ScriptPath
	if len(parts) == 0 && request.WorkingDirectory != "" && !filepath.IsAbs(scriptPath) {
		// A folder-relative configured script is resolved against the same
		// working directory an interpreter would use. exec.Command alone would
		// otherwise search PATH for a bare name.
		scriptPath = filepath.Join(request.WorkingDirectory, scriptPath)
	}
	if expected := strings.TrimSpace(request.ReviewedRevision); expected != "" {
		// Verify the exact reviewed bytes at the launch boundary. A path-based
		// exec still reopens the file, so this narrows rather than removes the
		// final read-to-exec window; see the remaining-race note in the spec.
		reviewedPath := request.ScriptPath
		if request.WorkingDirectory != "" && !filepath.IsAbs(reviewedPath) {
			reviewedPath = filepath.Join(request.WorkingDirectory, reviewedPath)
		}
		data, err := os.ReadFile(reviewedPath)
		if err != nil {
			return ScriptResult{
				Status: -1, Skipped: true,
				Message: "Skipped: the configured script could not be read before launch: " + err.Error(),
			}
		}
		if Revision(string(data)) != expected {
			return ScriptResult{
				Status: -1, Skipped: true,
				Message: "Skipped: the configured script changed after acknowledgment. Acknowledge the exact revision before affected automations launch.",
			}
		}
	}
	var command *exec.Cmd
	switch {
	case len(parts) > 0:
		arguments := append([]string(nil), parts[1:]...)
		arguments = append(arguments, scriptPath)
		command = exec.Command(parts[0], arguments...)
	default:
		command = exec.Command(scriptPath)
	}
	if request.WorkingDirectory != "" {
		command.Dir = request.WorkingDirectory
	}
	command.Stdin = bytes.NewReader(request.EventJSON)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := ScriptResult{Status: 0, Output: stdout.String(), Error: stderr.String()}
	if err == nil {
		return result
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.Status = exitError.ExitCode()
		if strings.TrimSpace(result.Error) == "" {
			result.Error = err.Error()
		}
		return result
	}
	result.Status = -1
	result.Error = err.Error()
	return result
}
