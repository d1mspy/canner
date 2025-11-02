//go:build linux

package main

import (
	"canner/internal/env"
	"canner/internal/fs"
	"canner/internal/log"
	"canner/internal/oci"
	"canner/internal/proc"
	"os"

	"go.uber.org/zap"
)

// childMain - точка входа для init-child процесса (после reexec) внутри контейнера
func childMain() {
	_ = log.Init(log.Options{
		Dev: true, Level: log.LevelInfo,
		Role: log.RoleChild, Container: os.Getenv(env.ID),
		BundlePath: os.Getenv(env.Bundle), PID: os.Getpid(),
	})
	defer log.Sync()

	if err := proc.WaitForParentGo(); err != nil {
		log.L().Error("sync error", zap.Error(err))
		os.Exit(1)
	}

	if err := proc.ConfigureInitChild(); err != nil {
		log.L().Error("configure error", zap.Error(err))
		os.Exit(1)
	}

	spec, err := oci.LoadSpec(os.Getenv(env.Config))
	if err != nil {
		log.L().Error("failed to load spec", zap.Error(err))
		os.Exit(1)
	}

	err = fs.SwitchRoot(spec.Mounts)
	if err != nil {
		log.L().Error("switch root error", zap.Error(err))
		os.Exit(1)
	}

	err = proc.ApplyPreExecSettings(spec)
	if err != nil {
		log.L().Error("pre-exec settings apllying error", zap.Error(err))
		os.Exit(1)
	}

	err = proc.Execve(spec)
	if err != nil {
		log.L().Error("execve error", zap.Error(err))
		os.Exit(1)
	}

	os.Exit(0)
}
