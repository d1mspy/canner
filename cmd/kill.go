//go:build linux

package main

import (
	"canner/internal/container"
	"canner/internal/paths"
	"fmt"
	"syscall"

	"github.com/spf13/cobra"
)

// killCmd реализует команду "canner kill"
var killCmd = &cobra.Command{
	Use:   "kill <id>",
	Short: "Stop a running container",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := args[0]

		p := paths.ResolveByID(id)

		state, err := container.LoadState(p.StateDir)
		if err != nil {
			return err
		}

		if err := syscall.Kill(state.Pid, syscall.SIGKILL); err != nil {
			return fmt.Errorf("failed to send signal: %w", err)
		}

		fmt.Printf("sent SIGKILL to container %s (pid %d)\n", id, state.Pid)
		return nil
	},
}
