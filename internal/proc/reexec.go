package proc

import (
	"canner/internal/env"
	"canner/internal/log"
	"canner/internal/paths"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

func pLog() *zap.Logger {
	return log.With(zap.String("package", "proc"))
}

// первый свободный fd у дочернего процесса
const syncFD = 3

// SpawnInitChild формирует и запускает дочерний процесс в новых namespaces (кроме mount),
// настраивает окружение и синхронизацию parent->child через pipe.
// Возвращает *exec.Cmd дочернего процесса и записывающий конец pipe.
// Вызывающая сторона должна прикрепить дочерний процесс к cgroup, затем отправить 1 байт в
// записывающий конец pipe и закрыть его - дочерний процесс начнет выполняться.
// При ошибке старта pipe закрывается
func SpawnInitChild(spec *specs.Spec, p paths.Paths) (*exec.Cmd, *os.File, error) {
	pLog().Debug("spawning init-child...")

	// pr, pw - связанная пара файловых дескрипторов, запись в pw, чтение из pr
	pr, pw, err := os.Pipe()
	if err != nil {
		pLog().Warn("failed to create pipe", zap.Error(err))
		return nil, nil, fmt.Errorf("pipe: %w", err)
	}

	// флаги нужных namespaces
	flags := getFlags(spec.Linux.Namespaces)

	// формирование дочернего процесса: запускается тот же canner run <bundle>
	cmd := exec.Command(os.Args[0], "run", p.Bundle)
	// env: добавляем в env дочернего процесса роль, syncFD (чтобы понять откуда читать), пути
	cmd.Env = append(os.Environ(),
		env.Role+"="+env.RoleChild,
		env.SyncFD+"="+strconv.Itoa(syncFD),
		env.Bundle+"="+p.Bundle,
		env.Config+"="+p.Config,
		env.StateDir+"="+p.StateDir,
		env.LogsDir+"="+p.LogsDir,
		env.ID+"="+p.ID,
	)

	// pr попадет к дочернему процессу как fd 3
	cmd.ExtraFiles = []*os.File{pr}
	// передаем битовую маску флагов в структуру, чтобы дочерний процесс запустился сразу в новых namespaces
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: flags,
		Setpgid:    true,
		Pdeathsig:  syscall.SIGKILL,
	}

	// прикручиваем stdio дочернего процесса к stdio родителя
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	// создание дочернего процесса
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		pLog().Warn("failed to start init-child", zap.Error(err))
		return nil, nil, fmt.Errorf("start init-child: %w", err)
	}

	// закрываем возможность читать fd у родителя
	pr.Close()

	pLog().Debug("init-child spawned")
	return cmd, pw, nil
}

// getFlags возвращает битовую маску clone-флагов(PID/UTS/IPC/NET) из namespaces
func getFlags(namespaces []specs.LinuxNamespace) uintptr {
	var flags uintptr
	for _, ns := range namespaces {
		switch ns.Type {
		case specs.PIDNamespace:
			flags |= unix.CLONE_NEWPID
		case specs.UTSNamespace:
			flags |= unix.CLONE_NEWUTS
		case specs.IPCNamespace:
			flags |= unix.CLONE_NEWIPC
		case specs.NetworkNamespace:
			flags |= unix.CLONE_NEWNET
		}
	}
	return flags
}
