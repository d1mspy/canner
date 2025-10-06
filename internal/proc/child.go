package proc

import (
	"canner/internal/env"
	"fmt"
	"io"
	"os"
	"strconv"

	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

// WaitForParentGo блокирует процесс, пока родитель не отправит байт в sync fd
func WaitForParentGo() error {
	pLog.Debug("waiting for parent...")

	fdStr := os.Getenv(env.EnvSyncFD)
	n, err := strconv.Atoi(fdStr)
	if err != nil {
		pLog.Warn("incorrect envSyncFD value", zap.String("envSyncFD", env.EnvSyncFD), zap.Error(err))
		return fmt.Errorf("bad %s: %w", env.EnvSyncFD, err)
	}

	r := os.NewFile(uintptr(n), "sync")
	defer r.Close()

	buf := []byte{0}
	if _, err := io.ReadFull(r, buf); err != nil {
		pLog.Warn("failed to read sync fd", zap.Error(err))
		return fmt.Errorf("sync read file: %w", err)
	}
	return nil
}

// ConfigureInitChild создает новый mount namespace в дочернем процессе
// и делает приватную пропагацию (mount --make-private)
func ConfigureInitChild() error {
	pLog.Debug("configuring init-child...")

	err := unix.Unshare(unix.CLONE_NEWNS)
	if err != nil {
		pLog.Warn("failed to create new mount namespace", zap.Error(err))
		return fmt.Errorf("failed to create new mount namespace: %w", err)
	}

	err = unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")
	if err != nil {
		pLog.Warn("failed to create private mount propagation", zap.Error(err))
		return fmt.Errorf("failed to create private mount propagation: %w", err)
	}

	pLog.Debug("init-child configure completed")
	return nil
}
