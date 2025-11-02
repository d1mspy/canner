package fs

import (
	"canner/internal/env"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

const (
	// системные точки монтирования
	devMnt  = "/dev"
	ptsMnt  = "/dev/pts"
	procMnt = "/proc"
	sysMnt  = "/sys"

	// приоритеты применения маунтов (меньше - раньше)
	devPrio     = 10
	ptsPrio     = 20
	procPrio    = 30
	sysPrio     = 40
	defaultPrio = 100

	// относительный путь к старому корню после pivot_root
	relOldRoot = "/.old_root"
)

// SwitchRoot выполняет переключение корня (pivot_root) в дочернем процессе,
// монтирует все точки из mounts в корректном порядке и удаляет старый корень
func SwitchRoot(mounts []specs.Mount) error {
	fsLog().Debug("switching root...")

	stateDir := os.Getenv(env.StateDir)
	if stateDir == "" {
		fsLog().Warn("statedir env is required")
		return fmt.Errorf("statedir env is required")
	}

	newRoot := filepath.Join(stateDir, "overlay", "merged")
	oldRoot := filepath.Join(newRoot, ".old_root")

	err := unix.PivotRoot(newRoot, oldRoot)
	if err != nil {
		fsLog().Warn("failed to pivot_root",
			zap.String("new_root", newRoot),
			zap.String("old_root", oldRoot),
			zap.Error(err),
		)
		return fmt.Errorf("failed to pivot_root(new_root=%s, old_root=%s): %w", newRoot, oldRoot, err)
	}

	// фиксируемся на новом корне
	err = os.Chdir("/")
	if err != nil {
		fsLog().Warn("failed to chdir /", zap.Error(err))
		return fmt.Errorf("failed to chdir /: %w", err)
	}

	// сортировка маунтов
	sort.SliceStable(mounts, func(i, j int) bool {
		return prio(mounts[i].Destination) < prio(mounts[j].Destination)
	})

	// монтирование
	for _, m := range mounts {
		if err := mountOne(m); err != nil {
			fsLog().Warn("failed to mount", zap.Error(err))
			return fmt.Errorf("mount fail: %w", err)
		}
	}

	// удаление старого корня
	err = unix.Unmount(relOldRoot, unix.MNT_DETACH)
	if err != nil {
		fsLog().Warn("failed to umount old root", zap.String("old root", relOldRoot), zap.Error(err))
		return fmt.Errorf("failed to umount %s: %w", relOldRoot, err)
	}
	err = os.Remove(relOldRoot)
	if err != nil {
		fsLog().Warn("failed to rm old root", zap.String("old root", relOldRoot), zap.Error(err))
		return fmt.Errorf("failed to rm %s: %w", relOldRoot, err)
	}

	fsLog().Debug("root switched")
	return nil
}

// mountOne монтирует одну запись из specs.Mount
func mountOne(m specs.Mount) error {
	switch m.Type {
	case "proc":
		flags, _ := flagsAndData(m.Options, flagKeys("ro", "nosuid", "noexec", "nodev"))
		return wrap(unix.Mount(srcOr(m.Source, "proc"), m.Destination, "proc", flags, ""), "mount proc", m)

	case "sysfs":
		flags, _ := flagsAndData(m.Options, flagKeys("ro", "nosuid", "noexec", "nodev"))
		return wrap(unix.Mount(srcOr(m.Source, "sysfs"), m.Destination, "sysfs", flags, ""), "mount sysfs", m)

	case "tmpfs":
		if err := ensureDir(m.Destination, 0o755); err != nil {
			return err
		}
		flags, data := flagsAndData(m.Options, flagKeys("ro", "nosuid", "noexec", "nodev", "relatime", "strictatime"))
		return wrap(unix.Mount(srcOr(m.Source, "tmpfs"), m.Destination, "tmpfs", flags, data), "mount tmpfs", m)

	case "devpts":
		if err := ensureDir(m.Destination, 0o755); err != nil {
			return err
		}
		flags, data := flagsAndData(m.Options, flagKeys("nosuid", "noexec"))
		return wrap(unix.Mount(srcOr(m.Source, "devpts"), m.Destination, "devpts", flags, data), "mount devpts", m)

	case "bind", "":
		err := checkBindTarget(m.Source, m.Destination)
		if err != nil {
			return err
		}

		flags := uintptr(unix.MS_BIND)
		if hasOpt(m.Options, "rbind") {
			flags |= unix.MS_REC
		}

		if err := unix.Mount(m.Source, m.Destination, "", flags, ""); err != nil {
			return fmt.Errorf("bind %s -> %s: %w", m.Source, m.Destination, err)
		}

		rem := uintptr(unix.MS_BIND | unix.MS_REMOUNT)
		if hasOpt(m.Options, "ro") {
			rem |= unix.MS_RDONLY
		}
		if hasOpt(m.Options, "nosuid") {
			rem |= unix.MS_NOSUID
		}
		if hasOpt(m.Options, "noexec") {
			rem |= unix.MS_NOEXEC
		}
		if hasOpt(m.Options, "nodev") {
			rem |= unix.MS_NODEV
		}
		return wrap(unix.Mount("", m.Destination, "", rem, ""), "remount bind", m)

	default:
		return fmt.Errorf("unknown mount type %q for %s", m.Type, m.Destination)
	}

}

// prio возвращает приоритет применения маунта по его destination
// (меньше - раньше)
func prio(dst string) int {
	switch dst {
	case devMnt:
		return devPrio
	case ptsMnt:
		return ptsPrio
	case procMnt:
		return procPrio
	case sysMnt:
		return sysPrio
	default:
		return defaultPrio
	}
}

// srcOr возвращает дефолтный source (def), если source (s) из specs.Spec пустой
func srcOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// hasOpt проверяет наличие опции want в списке opts.
// Для опций вида "key=value" сравнение ведётся только по "key"
func hasOpt(opts []string, want string) bool {
	for _, o := range opts {
		if strings.SplitN(o, "=", 2)[0] == want {
			return true
		}
	}
	return false
}

// flagKeys — хэлпер для flagsAndData: строит множество известных ключей,
// которые переводятся в mount-флаги ядра (MS_*). Остальные опции уйдут в data.
func flagKeys(keys ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		m[k] = struct{}{}
	}
	return m
}

// flagsAndData разбирает список options на два компонента:
//   - flags: битовая маска MS_* (ro/nosuid/noexec/...)
//   - data: строка параметров ФС, которая передаётся пятым аргументом в mount(2)
func flagsAndData(opts []string, knownFlagKeys map[string]struct{}) (uintptr, string) {
	var flags uintptr
	var data []string
	for _, raw := range opts {
		key := strings.SplitN(raw, "=", 2)[0]
		if _, ok := knownFlagKeys[key]; ok {
			switch key {
			case "ro":
				flags |= unix.MS_RDONLY
			case "nosuid":
				flags |= unix.MS_NOSUID
			case "noexec":
				flags |= unix.MS_NOEXEC
			case "nodev":
				flags |= unix.MS_NODEV
			case "relatime":
				flags |= unix.MS_RELATIME
			case "strictatime":
				flags |= unix.MS_STRICTATIME
			}
			continue
		}
		data = append(data, raw)
	}
	return flags, strings.Join(data, ",")
}

// wrap ошибок монтирования
func wrap(err error, ctx string, m specs.Mount) error {
	if err != nil {
		return fmt.Errorf("%s (%s -> %s, type=%s, opts=%v): %w",
			ctx, m.Source, m.Destination, m.Type, m.Options, err)
	}
	return nil
}

// checkBindTarget валидирует соответствие типов source и target для bind-маунта
func checkBindTarget(src, dst string) error {
	sst, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source %s: %w", src, err)
	}

	dstSt, err := os.Lstat(dst)
	if err != nil {
		return fmt.Errorf("stat dest %s: %w", dst, err)
	}

	if sst.IsDir() && !dstSt.IsDir() {
		return fmt.Errorf("bind type mismatch: source %s is dir, but target %s is file", src, dst)
	}
	if !sst.IsDir() && dstSt.IsDir() {
		return fmt.Errorf("bind type mismatch: source %s is file, but target %s is dir", src, dst)
	}
	return nil
}
