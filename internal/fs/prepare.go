package fs

import (
	"canner/internal/cleanup"
	"canner/internal/log"
	"canner/internal/paths"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

func fsLog() *zap.Logger {
	return log.With(zap.String("package", "fs"))
}

// Prepare подготавливает файловую систему контейнера:
// монтирует overlay (lowerdir=paths.Rootfs) в <paths.StateDir>/overlay/merged,
// делает merged отдельным mountpoint, создаёт merged/.old_root,
// и создаёт точки для будущих маунтов из mnts (директории/файлы).
func Prepare(paths paths.Paths, mnts []specs.Mount) error {
	fsLog().Debug("filesystem preparation starting...")

	var err error
	var cl cleanup.CleanupStack
	defer func() {
		cl.Run()
	}()

	merged, err := createOverlay(paths)
	if err != nil {
		fsLog().Warn("failed to create overlay", zap.Error(err))
		return fmt.Errorf("failed to create overlay: %w", err)
	}
	cl.Add(func() { cleanup.TryUmount(merged) })

	err = preparePivot(merged)
	if err != nil {
		fsLog().Warn("failed to prepare merged directory for pivot_root", zap.Error(err))
		return fmt.Errorf("failed to prepare merged directory for pivot_root: %w", err)
	}
	cl.Add(func() { cleanup.TryUmount(merged) })

	err = prepareMountpoints(merged, mnts)
	if err != nil {
		fsLog().Warn("failed to prepare mountpoints", zap.Error(err))
		return fmt.Errorf("failed to prepare mountpoints: %w", err)
	}

	cl.Reset()
	fsLog().Debug("filesystem preparation done")
	return nil
}

// prepareOverlay создает <paths.StateDir>/overlay/{upper, work, merged}
// и собирает overlayfs с lowerdir=<paths.Rootfs>
// Возвращает путь к директории merged
func createOverlay(paths paths.Paths) (string, error) {
	overlayDir := filepath.Join(paths.StateDir, "overlay")

	dirs := []string{"upper", "work", "merged"}
	for _, dir := range dirs {
		current := filepath.Join(overlayDir, dir)
		err := ensureDir(current, 0o700)
		if err != nil {
			return "", fmt.Errorf("failed to mkdir %s: %w", current, err)
		}
	}

	opts := fmt.Sprintf(
		"lowerdir=%s,upperdir=%s,workdir=%s",
		paths.Rootfs,
		filepath.Join(overlayDir, "upper"),
		filepath.Join(overlayDir, "work"),
	)

	merged := filepath.Join(overlayDir, "merged")

	err := unix.Mount(
		"overlay",
		merged,
		"overlay",
		0,
		opts,
	)
	if err != nil {
		return "", fmt.Errorf("failed to mount overlayfs: %w", err)
	}

	return merged, nil
}

// preparePivot подготавливает директорию merged к pivot_root:
// делает из merged mountpoint и создает merged/.old_root
func preparePivot(merged string) error {
	err := unix.Mount(merged, merged, "", unix.MS_BIND, "")
	if err != nil {
		return fmt.Errorf("failed to mount %s directory on itself: %w", merged, err)
	}

	oldRoot := filepath.Join(merged, ".old_root")
	err = ensureDir(oldRoot, 0o700)
	if err != nil {
		return fmt.Errorf("failed to mkdir %s: %w", oldRoot, err)
	}

	return nil
}

// prepareMountpoints создает директории и файлы под будущие маунты внутри merged.
// Дубликаты маунтов игнорируются
func prepareMountpoints(merged string, mnts []specs.Mount) error {
	seen := make(map[string]bool)
	for _, mnt := range mnts {
		dest := filepath.Clean(mnt.Destination)
		if !strings.HasPrefix(dest, "/") {
			return fmt.Errorf("mount destination must be absolute: %s", dest)
		}
		if dest == "/" || dest == "/.old_root" {
			continue
		}

		if seen[dest] {
			continue
		}
		seen[dest] = true

		rel := strings.TrimPrefix(dest, "/")
		target := filepath.Join(merged, rel)

		if !isInside(merged, target) {
			return fmt.Errorf("mount destination escapes new root: %s", target)
		}

		wantFile := false
		if mnt.Type == "bind" {
			if isFile, err := isFileSource(mnt.Source); err != nil {
				return fmt.Errorf("stat source %s failed: %w", mnt.Source, err)
			} else if isFile {
				wantFile = true
			}
		}

		if st, err := os.Lstat(target); err == nil {
			if wantFile && st.Mode().IsDir() {
				return fmt.Errorf("mountpoint %s is a directory, want file", target)
			}
			if !wantFile && !st.IsDir() {
				return fmt.Errorf("mountpoint %s is a file, want directory", target)
			}
			continue
		}

		if wantFile {
			if err := ensureFile(target, 0o644); err != nil {
				return fmt.Errorf("failed to touch file mountpoint %s: %w", target, err)
			}
		} else {
			if err := ensureDir(target, 0o755); err != nil {
				return fmt.Errorf("failed to mkdir mountpoint %s: %w", target, err)
			}
		}
	}
	return nil
}

// isFileSource проверяет, является ли source файлом.
// Если source не существует, считает каталогом
func isFileSource(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	return !st.IsDir(), nil
}

// ensureDir создает директорию и родительские директории, если их нет
func ensureDir(path string, mode os.FileMode) error {
	return os.MkdirAll(path, mode)
}

// ensureFile создает файл и родительские директории, если их нет
func ensureFile(path string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, mode)
	if err != nil {
		return err
	}

	return f.Close()
}

// isInside проверяет, что директория target находится внутри base
func isInside(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if base == target {
		return true
	}
	return strings.HasPrefix(target, base+string(os.PathSeparator))
}
