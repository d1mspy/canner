package cleanup

import (
	"bytes"
	"canner/internal/log"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

func cLog() *zap.Logger {
	return log.With(zap.String("package", "cleanup"))
}

// Cleanup выполняет два этапа очистки:
// 1. Очищает файловую систему - снимает маунты с merged, удаляет overlayDir
// 2. Удаляет контрольную группу - завершает все процессы в ней и удаляет каталог
func Cleanup(stateDir, cgPath string, wait time.Duration) error {
	cLog().Debug("cleanup starting...")
	var errs []error

	if err := cleanupFS(stateDir); err != nil {
		cLog().Warn("fs cleanup error", zap.Error(err))
		errs = append(errs, fmt.Errorf("fs cleanup: %w", err))
	}

	if err := cleanupCgroups(cgPath, wait); err != nil {
		cLog().Warn("cgroups cleanup error", zap.Error(err))
		errs = append(errs, fmt.Errorf("cgroups cleanup: %w", err))
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	cLog().Debug("cleanup finished successfully")
	return nil
}

// cleanupFS дважды делает umount директории merged и удаляет
// overlay директорию. Возвращает объединенную ошибку
func cleanupFS(stateDir string) error {
	overlayDir := filepath.Join(stateDir, "overlay")
	merged := filepath.Join(overlayDir, "merged")

	var errs []error

	// снимаем overlay с merged
	if err := TryUmount(merged); err != nil {
		errs = append(errs, err)
	}
	time.Sleep(10 * time.Millisecond)
	// делаем merged не mountpoint
	if err := TryUmount(merged); err != nil {
		errs = append(errs, err)
	}

	if err := os.RemoveAll(overlayDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		err = fmt.Errorf("remove overlay dir: %w", err)
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

// cleanupCgroups пытается завершить все процессы в контрольной группе
// через cgroup.kill. В случае не удачи завершает процессы через SIGKILL,
// затем пробует удалить директорию. Возвращает объединенную ошибку
func cleanupCgroups(cgPath string, wait time.Duration) error {
	var errs []error

	killFile := filepath.Join(cgPath, "cgroup.kill")

	if err := os.WriteFile(killFile, []byte("1\n"), 0); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("write %s: %w", killFile, err)
			errs = append(errs, err)
		}
	}

	if err := waitEmpty(cgPath, wait); err != nil {
		if kerr := killAllInCgroup(cgPath); kerr != nil {
			kerr = fmt.Errorf("kill cgroup processes: %w", kerr)
			errs = append(errs, kerr)
		}

		if kerr := waitEmpty(cgPath, wait/2); kerr != nil {
			errs = append(errs, kerr)
		}
	}

	if err := os.Remove(cgPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		err = fmt.Errorf("rmdir %s: %w", cgPath, err)
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

// waitEmpty ждёт, когда в контрольной группе не останется процессов.
// Если время wait прошло, а процессы еще есть - возвращает ошибку
func waitEmpty(cgPath string, wait time.Duration) error {
	deadline := time.NewTimer(wait)
	tick := time.NewTicker(25 * time.Millisecond)
	defer deadline.Stop()
	defer tick.Stop()

	var lastErr error
	for {
		empty, err := isCgroupEmpty(cgPath)
		if err == nil && empty {
			return nil
		} else if err != nil {
			lastErr = err
		}

		select {
		case <-deadline.C:
			if lastErr != nil {
				return fmt.Errorf("cgroup not empty after %s: last check failed: %w", wait, lastErr)
			}
			return fmt.Errorf("cgroup not empty after %s", wait)
		case <-tick.C:
			continue
		}
	}
}

// isCgroupEmpty проверяет, остались ли процессы в контрольной группе:
// сначала пытается прочесть cgroup.events, если не выходит, проверяет cgroup.procs
func isCgroupEmpty(cgPath string) (bool, error) {
	var eventsErr error
	if b, err := os.ReadFile(filepath.Join(cgPath, "cgroup.events")); err == nil {
		if bytes.Contains(b, []byte("populated 0")) {
			return true, nil
		}
		if bytes.Contains(b, []byte("populated 1")) {
			return false, nil
		}
		eventsErr = fmt.Errorf("unexpected cgroup.events content: %q", b)
	}

	if empty, err := isFileEmpty(filepath.Join(cgPath, "cgroup.procs")); err == nil {
		if empty {
			return true, nil
		}
		return false, eventsErr
	} else if errors.Is(err, os.ErrNotExist) {
		return true, nil
	} else {
		return false, errors.Join(eventsErr, fmt.Errorf("read cgroup.procs: %w", err))
	}
}

func isFileEmpty(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return len(strings.TrimSpace(string(b))) == 0, nil
}

// killAllInCgroup посылает SIGKILL всем процессам из cgroup
func killAllInCgroup(cg string) error {
	procs := filepath.Join(cg, "cgroup.procs")
	b, err := os.ReadFile(procs)
	if err != nil {
		return fmt.Errorf("read %s: %w", procs, err)
	}

	var errs []error
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		pid, err := strconv.Atoi(line)
		if err != nil {
			errs = append(errs, fmt.Errorf("invalid pid %s: %w", line, err))
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			errs = append(errs, fmt.Errorf("failed to kill process %d: %w", pid, err))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

func TryUmount(target string) error {
	err := unix.Unmount(target, unix.MNT_DETACH)
	if err == nil {
		return nil
	}
	// не mountpoint или target не существует -> игнорируем
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
		return nil
	}

	return fmt.Errorf("umount %s: %w", target, err)
}
