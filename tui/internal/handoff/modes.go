package handoff

type Mode string

const (
	ModeStartAndTrack Mode = "startAndTrack"
	ModePrepareDraft  Mode = "prepareDraft"
)

func (m Mode) Key() string {
	switch m {
	case ModeStartAndTrack:
		return "s"
	case ModePrepareDraft:
		return "d"
	default:
		return ""
	}
}

func (m Mode) Label() string {
	switch m {
	case ModeStartAndTrack:
		return "Start and track"
	case ModePrepareDraft:
		return "Prepare draft"
	default:
		return string(m)
	}
}

func (m Mode) Detail() string {
	switch m {
	case ModeStartAndTrack:
		return "Runs now with the T3 Code CLI and tracks it here"
	case ModePrepareDraft:
		return "Opens an unsent draft to review before sending"
	default:
		return ""
	}
}

// ModeChoice is a visible leader row. A non-empty UnavailableReason explains
// what to configure; the row is not hidden.
type ModeChoice struct {
	ID                string
	Key               string
	Label             string
	Detail            string
	UnavailableReason string
}

func (c ModeChoice) Available() bool { return c.UnavailableReason == "" }

func ModeChoices(cliAvailable bool, projects []Project, catalogPath string) []ModeChoice {
	return []ModeChoice{
		{
			ID: string(ModeStartAndTrack), Key: ModeStartAndTrack.Key(), Label: ModeStartAndTrack.Label(),
			Detail: ModeStartAndTrack.Detail(), UnavailableReason: StartReason(cliAvailable, projects, catalogPath),
		},
		{
			ID: string(ModePrepareDraft), Key: ModePrepareDraft.Key(), Label: ModePrepareDraft.Label(),
			Detail: ModePrepareDraft.Detail(), UnavailableReason: DraftReason(projects, catalogPath),
		},
	}
}

func StartReason(cliAvailable bool, projects []Project, catalogPath string) string {
	if !cliAvailable {
		return InstallationGuidance
	}
	for _, project := range projects {
		if project.CanStartWithCLI() {
			return ""
		}
	}
	return "No configured T3 Code project can be started from the command line. " + ConfigurationGuidance(catalogPath)
}

func DraftReason(projects []Project, catalogPath string) string {
	for _, project := range projects {
		if project.CanPrepareDraft() {
			return ""
		}
	}
	return "No configured T3 Code project has an owner/name repository for a draft. " + ConfigurationGuidance(catalogPath)
}

// ProjectChoice is one eligible project for the selected mode.
type ProjectChoice struct {
	ID     string
	Key    string
	Label  string
	Detail string
}

func ProjectChoices(projects []Project, mode Mode) []ProjectChoice {
	var choices []ProjectChoice
	for _, project := range projects {
		eligible := false
		switch mode {
		case ModeStartAndTrack:
			eligible = project.CanStartWithCLI()
		case ModePrepareDraft:
			eligible = project.CanPrepareDraft()
		}
		if !eligible {
			continue
		}
		detail := "T3 project"
		if mode == ModeStartAndTrack {
			if project.Path != "" {
				detail = "T3 project · " + project.Path
			} else {
				detail = "T3 project · " + project.ID
			}
		} else if project.Repository != "" {
			detail = "T3 project · " + project.Repository
		}
		choices = append(choices, ProjectChoice{
			ID: project.ID, Key: itoa(len(choices) + 1), Label: project.Title, Detail: detail,
		})
	}
	return choices
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
