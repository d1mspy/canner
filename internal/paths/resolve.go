package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type Paths struct {
	ID         string // id бандла
	Bundle     string // абсолютный путь к бандлу
	Config     string // <bundle>/config.json
	Rootfs     string // <bundle>/rootfs
	StateDir   string // /run/canner/<id>
	LogsDir    string // <stateDir>/logs
	CgroupPath string // /sys/fs/cgroup/canner/<id>
}

// Resolve собирает в структуру Paths все пути, необходимые для работы утилиты
func Resolve(budnlePath string) (Paths, error) {
	var p Paths

	if budnlePath == "" {
		return p, errors.New("bundle path is empty")
	}

	// абсолютный путь к бандлу
	abs, _ := filepath.Abs(budnlePath)
	if real, err := filepath.EvalSymlinks(abs); err != nil {
		return p, fmt.Errorf("abs bundle: %w", err)
	} else {
		abs = real
	}

	p.Bundle = abs
	p.Config = filepath.Join(abs, "config.json")
	p.Rootfs = filepath.Join(abs, "rootfs")

	// базовые валидации
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return p, fmt.Errorf("bundle not found or not a directory: %s", abs)
	}
	if st, err := os.Stat(p.Config); err != nil || st.IsDir() {
		return p, fmt.Errorf("config.json not found: %s", p.Config)
	}
	if st, err := os.Stat(p.Rootfs); err != nil || !st.IsDir() {
		return p, fmt.Errorf("rootfs dir not found: %s", p.Rootfs)
	}

	fullID := generateID(abs)
	p.ID = fullID[:12]

	// Выбор StateDir (root -> /run/canner/<id>, не root -> /home/.local/share/canner/<id>)
	if os.Geteuid() == 0 {
		p.StateDir = filepath.Join("/run", "canner", p.ID)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return p, fmt.Errorf("home dir: %w", err)
		}
		p.StateDir = filepath.Join(home, ".local", "share", "canner", p.ID)
	}

	p.LogsDir = filepath.Join(p.StateDir, "logs")
	p.CgroupPath = filepath.Join("/sys/fs/cgroup", "canner", p.ID)

	// создание стейт и лог директорий с правами 0700
	if err := os.MkdirAll(p.StateDir, 0o700); err != nil {
		return p, fmt.Errorf("mkdir state fail: %w", err)
	}
	if err := os.MkdirAll(p.LogsDir, 0o700); err != nil {
		return p, fmt.Errorf("mkdir logs fail: %w", err)
	}

	return p, nil
}

func generateID(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:])
}
