//go:build linux

package main

import (
	"canner/internal/cgroups"
	"canner/internal/cleanup"
	"canner/internal/container"
	"canner/internal/fs"
	"canner/internal/log"
	"canner/internal/oci"
	"canner/internal/paths"
	"canner/internal/proc"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var bundle string

const (
	logsFileName  = "container.jsonl"
	graceDuration = 10 * time.Second // длительность grace shutdown
)

// runCmd реализует команду "canner run"
var runCmd = &cobra.Command{
	Use:   "run [OPTIONS] [--] [CMD [ARGS...]]",
	Short: "Create and run a container",
	RunE: func(cmd *cobra.Command, args []string) error {
		p, err := paths.Resolve(bundle)
		if err != nil {
			return err
		}

		_ = log.Init(log.Options{
			Dev:        true,
			Level:      log.LevelInfo,
			FilePath:   filepath.Join(p.LogsDir, logsFileName),
			Role:       log.RoleParent,
			Container:  p.ID,
			BundlePath: p.Bundle,
			PID:        os.Getpid(),
		})
		defer log.Sync()

		log.L().Info("run start")

		if len(args) > 0 {
			log.L().Info("overriding process.args", zap.Strings("args", args))
			if err := oci.UpdateProcessArgs(p.Config, args); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.L().Error("failed to update process args", zap.Error(err))
				return err
			}
		}

		spec, err := oci.LoadSpec(p.Config)
		if err != nil {
			if os.IsNotExist(err) {
				log.L().Info("config not exists, generating default")
				spec = oci.GenerateSpec(args)
				if saveErr := oci.SaveSpec(p.Config, spec); saveErr != nil {
					log.L().Error("failed to create default config.json", zap.Error(err))
					return err
				}
			} else {
				log.L().Error("failed to load spec", zap.Error(err))
				return err
			}
		}

		c := container.NewContainer(p, spec)

		err = oci.Validate(c.Spec)
		if err != nil {
			log.L().Error("config validation error", zap.Error(err))
			return err
		}

		err = fs.Prepare(c.Paths, c.Spec.Mounts)
		if err != nil {
			log.L().Error("filesystem preparation error", zap.Error(err))
			return err
		}

		err = cgroups.Apply(c.Paths.CgroupPath, c.Spec.Linux.Resources)
		if err != nil {
			log.L().Error("cgroup creation error", zap.Error(err))
			return err
		}

		cmdChild, goW, err := proc.SpawnInitChild(c.Spec, c.Paths)
		if err != nil {
			log.L().Error("init-child spawning error", zap.Error(err))
			return err
		}

		c.Cmd = cmdChild
		c.PGID = cmdChild.Process.Pid

		err = cgroups.Attach(c.Paths.CgroupPath, c.Cmd.Process.Pid)
		if err != nil {
			log.L().Error("cgroup attaching error", zap.Error(err))
			return err
		}

		_, err = goW.Write([]byte{1})
		if err != nil {
			_ = cmdChild.Process.Kill()
			log.L().Error("sync writing error", zap.Error(err))
			return err
		}
		_ = goW.Close()

		if err := c.MarkRunning(cmdChild.Process.Pid); err != nil {
			log.L().Warn("failed to persist running state", zap.Error(err))
		}

		ctx := context.Background()
		exitCode, err := proc.Supervise(ctx, c.Cmd, c.PGID, graceDuration)

		if err := c.MarkExited(exitCode); err != nil {
			log.L().Warn("failed to persist exited state", zap.Error(err))
		}

		if err != nil {
			log.L().Error("container exited with error", zap.Int("exit code", exitCode), zap.Error(err))
		} else {
			log.L().Info("container exited successfully", zap.Int("exit code", exitCode))
		}

		if err := cleanup.Cleanup(c.Paths.StateDir, c.Paths.CgroupPath, 10*time.Second); err != nil {
			log.L().Warn("cleanup finished with errors", zap.Error(err))
		}

		log.L().Info("run end")
		return nil
	},
}

func init() {
	runCmd.Flags().StringVarP(&bundle, "bundle", "b", ".", "Path to OCI bundle")
}
