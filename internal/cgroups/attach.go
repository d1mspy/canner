package cgroups

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"go.uber.org/zap"
)

// Attach добавляет процесс pid в <cgPath>/cgroup.procs
func Attach(cgPath string, pid int) error {
	cgLog().Debug("attaching init-child to cgroup...")

	f := filepath.Join(cgPath, "cgroup.procs")
	err := appendLine(f, strconv.Itoa(pid))
	if err != nil {
		cgLog().Warn("failed to add process to cgroup",
			zap.String("cgroup", cgPath), zap.Int("pid", pid), zap.Error(err))
		return fmt.Errorf("failed to add process %d to cgroup %s: %w", pid, cgPath, err)
	}

	cgLog().Debug("init-child attached to cgroup")
	return nil
}

// appendLine дописывает строку s в конец файла path
func appendLine(path, s string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("failed to open file %s: %w", path, err)
	}
	defer f.Close()

	_, err = f.WriteString(s + "\n")
	if err != nil {
		return fmt.Errorf("failed to write file %s: %w", path, err)
	}

	return nil
}
