package container

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	StatusCreated = "created"
	StatusRunning = "running"
	StatusExited  = "exited"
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
	dst := filepath.Join(c.Paths.StateDir, "state.json")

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
