package handoff

import (
	"fmt"
	"strings"

	"crow/tui/internal/automation"
)

// Launcher implements the automation T3 boundary with the supported CLI. It
// resolves a configured project and its provider/model defaults, and never
// opens a draft in place of a confirmed run.
type Launcher struct {
	Projects []Project
	CLI      *CLI
}

func (l *Launcher) Launch(handoff automation.Handoff) automation.LaunchResult {
	project := l.resolve(handoff.Project)
	if project == nil {
		return automation.FailedLaunch(fmt.Sprintf(
			"No T3 project is configured for “%s”. Bind the card’s project field or configure a fallback with a T3 path or project id.",
			firstNonEmpty(handoff.Project, "this card"),
		))
	}
	if !project.CanStartWithCLI() {
		return automation.FailedLaunch(project.Title + " cannot be started from the command line. " + ConfigurationGuidance("the T3 projects file"))
	}
	target := project.Path
	if strings.TrimSpace(target) == "" {
		target = project.ID
	}
	provider := handoff.Provider
	if strings.TrimSpace(provider) == "" {
		provider = project.Provider
	}
	model := handoff.Model
	if strings.TrimSpace(model) == "" {
		model = project.Model
	}
	if strings.TrimSpace(model) == "" {
		model = ""
	} else if strings.TrimSpace(provider) == "" {
		// T3 accepts a model only with a provider instance. Falling back to the
		// project default is the contract when an explicit model cannot be
		// addressed.
		model = ""
		provider = ""
	}
	prompt := strings.TrimSpace(handoff.Prompt)
	if prompt == "" {
		prompt = "Build this card."
	}
	title := prompt
	if index := strings.IndexAny(title, "\r\n"); index >= 0 {
		title = title[:index]
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Crow build"
	}
	started, err := l.CLI.Start(target, prompt, title, provider, model)
	if err != nil {
		return automation.FailedLaunch(err.Error())
	}
	return automation.StartedRunLaunch(automation.ThreadRef{
		ThreadID: started.ThreadID, ProjectID: started.ProjectID, RunID: started.RunID,
	})
}

func (l *Launcher) resolve(value string) *Project {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	for index := range l.Projects {
		project := &l.Projects[index]
		if strings.EqualFold(project.ID, value) ||
			strings.EqualFold(project.Title, value) ||
			(project.Repository != "" && strings.EqualFold(project.Repository, value)) ||
			(project.Path != "" && strings.EqualFold(project.Path, value)) {
			return project
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
