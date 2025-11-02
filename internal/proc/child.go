package proc

import (
	"canner/internal/env"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

// WaitForParentGo блокирует процесс, пока родитель не отправит байт в sync fd
func WaitForParentGo() error {
	pLog().Debug("waiting for parent...")

	fdStr := os.Getenv(env.SyncFD)
	n, err := strconv.Atoi(fdStr)
	if err != nil {
		pLog().Warn("incorrect envSyncFD value", zap.String("envSyncFD", env.SyncFD), zap.Error(err))
		return fmt.Errorf("bad %s: %w", env.SyncFD, err)
	}

	r := os.NewFile(uintptr(n), "sync")
	defer r.Close()

	buf := []byte{0}
	if _, err := io.ReadFull(r, buf); err != nil {
		pLog().Warn("failed to read sync fd", zap.Error(err))
		return fmt.Errorf("sync read file: %w", err)
	}
	return nil
}

// ConfigureInitChild создает новый mount namespace в дочернем процессе
// и делает приватную пропагацию (mount --make-private)
func ConfigureInitChild() error {
	pLog().Debug("configuring init-child...")

	err := unix.Unshare(unix.CLONE_NEWNS)
	if err != nil {
		pLog().Warn("failed to create new mount namespace", zap.Error(err))
		return fmt.Errorf("failed to create new mount namespace: %w", err)
	}

	err = unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")
	if err != nil {
		pLog().Warn("failed to create private mount propagation", zap.Error(err))
		return fmt.Errorf("failed to create private mount propagation: %w", err)
	}

	pLog().Debug("init-child configure completed")
	return nil
}

// ApplyPreExecSettings готовит дочерний процесс к execve:
// no_new_privs,
// droup bounding set,
// Pervitted/Ingeritable/Effective capabilities,
// ambient raise,
// hostname,
// rlimits
func ApplyPreExecSettings(spec *specs.Spec) error {
	pLog().Debug("applying pre-exec settings...")

	p := spec.Process

	// no_new_privs
	if p.NoNewPrivileges {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			pLog().Warn("failed to set no new priveleges", zap.Error(err))
			return fmt.Errorf("failed to set no new privs: %w", err)
		}
	}

	// bounding set
	if p.Capabilities != nil && len(p.Capabilities.Bounding) > 0 {
		if err := dropBoundings(p.Capabilities.Bounding); err != nil {
			pLog().Warn("failed to drop bounding set", zap.Error(err))
			return fmt.Errorf("failedto drop bounding set: %w", err)
		}
	}

	// Permitted/Inheritable/Effective
	if p.Capabilities != nil {
		if err := applyCapSets(p.Capabilities); err != nil {
			pLog().Warn("failed to apply capabilities", zap.Error(err))
			return fmt.Errorf("failed to apply capabilities: %w", err)
		}
	}

	// ambient raise
	if p.Capabilities != nil && len(p.Capabilities.Ambient) > 0 {
		if err := raiseAmbient(p.Capabilities); err != nil {
			pLog().Warn("failed to raise ambient", zap.Error(err))
			return fmt.Errorf("failed to raise ambient: %w", err)
		}
	}

	// hostname
	if hn := strings.TrimSpace(spec.Hostname); hn != "" {
		if err := unix.Sethostname([]byte(hn)); err != nil {
			pLog().Warn("failed to set hostname", zap.Error(err))
			return fmt.Errorf("failed to set hostname: %w", err)
		}
	}

	// rlimits
	if len(p.Rlimits) > 0 {
		if err := applyRlimits(p.Rlimits); err != nil {
			pLog().Warn("failed to apply rlimits", zap.Error(err))
			return fmt.Errorf("failed to apply rlimits: %w", err)
		}
	}

	pLog().Debug("pre-exec settings applied")
	return nil
}

var capNameToNum = map[string]uint32{
	"CAP_AUDIT_READ":         unix.CAP_AUDIT_READ,
	"CAP_AUDIT_CONTROL":      unix.CAP_AUDIT_CONTROL,
	"CAP_AUDIT_WRITE":        unix.CAP_AUDIT_WRITE,
	"CAP_BLOCK_SUSPEND":      unix.CAP_BLOCK_SUSPEND,
	"CAP_BPF":                unix.CAP_BPF,
	"CAP_CHECKPOINT_RESTORE": unix.CAP_CHECKPOINT_RESTORE,
	"CAP_CHOWN":              unix.CAP_CHOWN,
	"CAP_DAC_OVERRIDE":       unix.CAP_DAC_OVERRIDE,
	"CAP_DAC_READ_SEARCH":    unix.CAP_DAC_READ_SEARCH,
	"CAP_FOWNER":             unix.CAP_FOWNER,
	"CAP_FSETID":             unix.CAP_FSETID,
	"CAP_IPC_LOCK":           unix.CAP_IPC_LOCK,
	"CAP_IPC_OWNER":          unix.CAP_IPC_OWNER,
	"CAP_KILL":               unix.CAP_KILL,
	"CAP_LAST_CAP":           unix.CAP_LAST_CAP,
	"CAP_LEASE":              unix.CAP_LEASE,
	"CAP_LINUX_IMMUTABLE":    unix.CAP_LINUX_IMMUTABLE,
	"CAP_MAC_ADMIN":          unix.CAP_MAC_ADMIN,
	"CAP_MAC_OVERRIDE":       unix.CAP_MAC_OVERRIDE,
	"CAP_MKNOD":              unix.CAP_MKNOD,
	"CAP_NET_ADMIN":          unix.CAP_NET_ADMIN,
	"CAP_NET_BIND_SERVICE":   unix.CAP_NET_BIND_SERVICE,
	"CAP_NET_BROADCAST":      unix.CAP_NET_BROADCAST,
	"CAP_NET_RAW":            unix.CAP_NET_RAW,
	"CAP_PERFMON":            unix.CAP_PERFMON,
	"CAP_SETFCAP":            unix.CAP_SETFCAP,
	"CAP_SETGID":             unix.CAP_SETGID,
	"CAP_SETPCAP":            unix.CAP_SETPCAP,
	"CAP_SETUID":             unix.CAP_SETUID,
	"CAP_SYSLOG":             unix.CAP_SYSLOG,
	"CAP_SYS_ADMIN":          unix.CAP_SYS_ADMIN,
	"CAP_SYS_BOOT":           unix.CAP_SYS_BOOT,
	"CAP_SYS_CHROOT":         unix.CAP_SYS_CHROOT,
	"CAP_SYS_MODULE":         unix.CAP_SYS_MODULE,
	"CAP_SYS_NICE":           unix.CAP_SYS_NICE,
	"CAP_SYS_PACCT":          unix.CAP_SYS_PACCT,
	"CAP_SYS_PTRACE":         unix.CAP_SYS_PTRACE,
	"CAP_SYS_RAWIO":          unix.CAP_SYS_RAWIO,
	"CAP_SYS_RESOURCE":       unix.CAP_SYS_RESOURCE,
	"CAP_SYS_TIME":           unix.CAP_SYS_TIME,
	"CAP_SYS_TTY_CONFIG":     unix.CAP_SYS_TTY_CONFIG,
	"CAP_WAKE_ALARM":         unix.CAP_WAKE_ALARM,
}

// capMask собирает маску из списка capabilities
func capMask(capNames []string) (lo, hi uint32, err error) {
	for _, n := range capNames {
		num, ok := capNameToNum[n]
		if !ok {
			return 0, 0, fmt.Errorf("unknown capability: %s", n)
		}
		if num < 32 {
			lo |= 1 << num
		} else {
			hi |= 1 << (num - 32)
		}
	}
	return
}

// applyCapSets выставляет Permitted/Inheritable/Effective capabilities
func applyCapSets(c *specs.LinuxCapabilities) error {
	pLo, pHi, err := capMask(c.Permitted)
	if err != nil {
		return fmt.Errorf("perm mask: %w", err)
	}
	iLo, iHi, err := capMask(c.Inheritable)
	if err != nil {
		return fmt.Errorf("inh mask: %w", err)
	}
	eLo, eHi, err := capMask(c.Effective)
	if err != nil {
		return fmt.Errorf("eff mask: %w", err)
	}

	hdr := unix.CapUserHeader{
		Version: unix.LINUX_CAPABILITY_VERSION_3,
		Pid:     0,
	}

	var data [2]unix.CapUserData
	data[0] = unix.CapUserData{
		Effective:   eLo,
		Permitted:   pLo,
		Inheritable: iLo,
	}
	data[1] = unix.CapUserData{
		Effective:   eHi,
		Permitted:   pHi,
		Inheritable: iHi,
	}

	if err := unix.Capset(&hdr, &data[0]); err != nil {
		return fmt.Errorf("capset(v3): %w", err)
	}
	return nil
}

// raiseAmbient поднимает ambient capability
func raiseAmbient(c *specs.LinuxCapabilities) error {
	for _, name := range c.Ambient {
		num, ok := capNameToNum[name]
		if !ok {
			return fmt.Errorf("unknown capability in ambient: %s", name)
		}
		if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE, uintptr(num), 0, 0); err != nil {
			return fmt.Errorf("ambient raise %s: %w", name, err)
		}
	}
	return nil
}

// dropBoundings оставляет в bounding set только перечисленные capabilities (keep)
func dropBoundings(keep []string) error {
	keepSet := make(map[uint32]struct{}, len(keep))
	for _, n := range keep {
		num, ok := capNameToNum[n]
		if !ok {
			return fmt.Errorf("unknown capability in bounding: %s", n)
		}
		keepSet[num] = struct{}{}
	}

	last := int(unix.CAP_LAST_CAP)
	for c := 0; c <= last; c++ {
		if _, ok := keepSet[uint32(c)]; !ok {
			if err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(c), 0, 0, 0); err != nil {
				return fmt.Errorf("prctl(PR_CAPBSET_DROP, %d): %w", c, err)
			}
		}
	}
	return nil
}

// applyRlimits применяет список rlimits к текущему процессу
func applyRlimits(rs []specs.POSIXRlimit) error {
	for _, r := range rs {
		rtype, err := rlimitType(r.Type)
		if err != nil {
			return err
		}
		lim := unix.Rlimit{Cur: r.Soft, Max: r.Hard}

		if err := unix.Prlimit(0, rtype, &lim, nil); err != nil {
			return fmt.Errorf("prlimit(%s, soft=%d, hard=%d): %w", r.Type, r.Soft, r.Hard, err)
		}
	}
	return nil
}

func rlimitType(s string) (int, error) {
	switch s {
	case "RLIMIT_CPU":
		return unix.RLIMIT_CPU, nil
	case "RLIMIT_FSIZE":
		return unix.RLIMIT_FSIZE, nil
	case "RLIMIT_DATA":
		return unix.RLIMIT_DATA, nil
	case "RLIMIT_STACK":
		return unix.RLIMIT_STACK, nil
	case "RLIMIT_CORE":
		return unix.RLIMIT_CORE, nil
	case "RLIMIT_RSS":
		return unix.RLIMIT_RSS, nil
	case "RLIMIT_NPROC":
		return unix.RLIMIT_NPROC, nil
	case "RLIMIT_NOFILE":
		return unix.RLIMIT_NOFILE, nil
	case "RLIMIT_MEMLOCK":
		return unix.RLIMIT_MEMLOCK, nil
	case "RLIMIT_AS":
		return unix.RLIMIT_AS, nil
	case "RLIMIT_LOCKS":
		return unix.RLIMIT_LOCKS, nil
	case "RLIMIT_SIGPENDING":
		return unix.RLIMIT_SIGPENDING, nil
	case "RLIMIT_MSGQUEUE":
		return unix.RLIMIT_MSGQUEUE, nil
	case "RLIMIT_NICE":
		return unix.RLIMIT_NICE, nil
	case "RLIMIT_RTPRIO":
		return unix.RLIMIT_RTPRIO, nil
	case "RLIMIT_RTTIME":
		return unix.RLIMIT_RTTIME, nil
	default:
		return 0, fmt.Errorf("unknown rlimit type: %s", s)
	}
}
