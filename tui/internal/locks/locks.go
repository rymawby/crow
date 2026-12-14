package locks

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Lock is the existing Crow advisory lock shape. It is presentation metadata,
// not a substitute for revision checks.
type Lock struct {
	Path    string `json:"path"`
	Owner   string `json:"owner"`
	Updated string `json:"updated"`
}

type Provider interface {
	Locks() ([]Lock, error)
}

type Unlocked struct{}

func (Unlocked) Locks() ([]Lock, error) { return nil, nil }

// Fixture is the opt-in development provider (CROW_LOCK_FIXTURE). It is not a
// live lease protocol and never infers a lock from note content.
type Fixture struct {
	Path string
}

func (f Fixture) Locks() ([]Lock, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	var locks []Lock
	if err := json.Unmarshal(data, &locks); err != nil {
		return nil, err
	}
	return locks, nil
}

// Match compares canonical absolute paths, matching Crow's fixture behavior.
func Match(locks []Lock, path string) *Lock {
	target := canonical(path)
	for i := range locks {
		if canonical(locks[i].Path) == target {
			return &locks[i]
		}
	}
	return nil
}

func canonical(value string) string {
	absolute, err := filepath.Abs(value)
	if err != nil {
		absolute = value
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute)
}
