//go:build linux

package main

import (
	"canner/internal/cleanup"
	"canner/internal/container"
	"canner/internal/paths"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// deleteCmd реализует команду "canner delete"
var deleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "delete container state and cleanup resources",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := args[0]
		p := paths.ResolveByID(id)

		state, err := container.LoadState(p.StateDir)
		if err != nil {
			return fmt.Errorf("failed to read state: %w", err)
		}

		if state.Pid != 0 {
			if err := syscall.Kill(state.Pid, 0); err == nil {
				return fmt.Errorf("container still running (pid %d)", state.Pid)
			}
		}

		if err := cleanup.Cleanup(p.StateDir, p.CgroupPath, 10*time.Second); err != nil {
			fmt.Println("cleanup finished with warnings:", err)
		}

		if err := os.RemoveAll(p.StateDir); err != nil {
			fmt.Println("failed to remove state dir:", err)
		}

		fmt.Println("container deleted:", id)
		return nil
	},
}
