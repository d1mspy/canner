package proc

import (
	"canner/internal/env"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

// Execve подменяет текущий child-процесс процессом из spec.Process.Args.
// На успехе не возвращается
func Execve(spec *specs.Spec) error {
	pLog().Debug("execve starting...")

	p := spec.Process
	if p == nil || len(p.Args) == 0 {
		pLog().Warn("spec.process.args is empty")
		return fmt.Errorf("spec.process.args is empty")
	}

	// working directory
	if wd := strings.TrimSpace(p.Cwd); wd != "" {
		if err := os.Chdir(wd); err != nil {
			pLog().Warn("failed to change working directory", zap.String("cwd", wd), zap.Error(err))
			return fmt.Errorf("failed to change working directory (chdir %s): %w", wd, err)
		}
	}

	if err := setUser(p.User); err != nil {
		pLog().Warn("failed to set user", zap.Error(err))
		return fmt.Errorf("failed to set user: %w", err)
	}

	envv := buildEnv(p.Env)

	// закрытие pipe fd
	if fdStr := os.Getenv(env.SyncFD); fdStr != "" {
		if fd, err := strconv.Atoi(fdStr); err == nil {
			_ = unix.Close(fd)
		}
		_ = os.Unsetenv(env.SyncFD)
	}

	// поиск бинаря
	argv0 := p.Args[0]
	path, err := exec.LookPath(argv0)
	if err != nil {
		pLog().Warn("failed to find arg0 path", zap.String("arg0", argv0), zap.Error(err))
		return fmt.Errorf("lookPath(%q): %w", argv0, err)
	}

	// execve на успехе не возвращается
	if err := unix.Exec(path, p.Args, envv); err != nil {
		pLog().Warn("failed to execve", zap.String("path", path), zap.String("argv0", argv0), zap.Error(err))
		return fmt.Errorf("execve(%s, argv=%v): %w", path, p.Args, err)
	}

	panic("unreachable")
}

// setUser применяет spec.Process.User: {UID,GID,AdditionalGids} в порядке:
// AdditionalGids, GID, UID
func setUser(u specs.User) error {
	if len(u.AdditionalGids) > 0 {
		gids := make([]int, 0, len(u.AdditionalGids))
		for _, g := range u.AdditionalGids {
			gids = append(gids, int(g))
		}
		if err := unix.Setgroups(gids); err != nil {
			return fmt.Errorf("setgroups(%v): %w", gids, err)
		}
	}

	// real/effective/saved одинаково
	if u.GID != 0 {
		if err := unix.Setresgid(int(u.GID), int(u.GID), int(u.GID)); err != nil {
			return fmt.Errorf("setresgid(%d): %w", u.GID, err)
		}
	}
	if u.UID != 0 {
		if err := unix.Setresuid(int(u.UID), int(u.UID), int(u.UID)); err != nil {
			return fmt.Errorf("setresuid(%d): %w", u.UID, err)
		}
	}
	return nil
}

// buildEnv возвращает минимальное окружение для execve, если specEnv пустой.
// Иначе возвращает specEnv
func buildEnv(specEnv []string) []string {
	if len(specEnv) > 0 {
		return specEnv
	}
	return []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"TERM=xterm",
	}
}
