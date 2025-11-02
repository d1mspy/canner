package container

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	statusCreated = "created"
	statusRunning = "running"
	statusExited  = "exited"

	stateFileName = "state.json"
)

type RuntimeState struct {
	Status     string     `json:"status"`
	Pid        int        `json:"pid,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ExitCode   *int       `json:"exit_code,omitempty"`
}

// SaveState записывает RuntimeState контейнера в <StateDir>/state.json
func (c *Container) SaveState() error {
	dst := filepath.Join(c.Paths.StateDir, stateFileName)

	f, err := os.CreateTemp(c.Paths.StateDir, "state.tmp.*.json")
	if err != nil {
		return fmt.Errorf("failed to create temp state file: %w", err)
	}

	enc := json.NewEncoder(f)
	enc.SetIndent("", " ")

	if err := enc.Encode(&c.State); err != nil {
		return fmt.Errorf("failed to encode state: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("failed to save temp state file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to close temp state file: %w", err)
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		return fmt.Errorf("failed to create state file: %w", err)
	}
	return nil
}

// LoadState читает состояние из <stateDir>/state.json
func LoadState(stateDir string) (RuntimeState, error) {
	var s RuntimeState

	path := filepath.Join(stateDir, stateFileName)

	f, err := os.Open(path)
	if err != nil {
		return s, fmt.Errorf("open state: %w", err)
	}
	defer f.Close()

	if err := json.NewDecoder(f).Decode(&s); err != nil {
		return s, fmt.Errorf("decode state: %w", err)
	}

	return s, nil
}