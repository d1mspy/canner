//go:build linux

package main

import (
	"canner/internal/env"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func main() {
	// если процесс запущен как init-child контейнера, переходим в childMain.
	if os.Getenv(env.Role) == env.RoleChild {
		childMain()
		return
	}

	// CLI
	root := &cobra.Command{
		Use:   "canner",
		Short: "A lightweight container runtime",
	}
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(runCmd, killCmd, deleteCmd)

	if err := root.Execute(); err != nil {
		fmt.Println("error: ", err)
		os.Exit(1)
	}
}
