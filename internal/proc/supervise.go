package proc

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// ExitCodeFromError возвращает код выхода в стиле bash:
// 0 при nil, 128+signal при завершении сигналом или ExitStatus().
func ExitCodeFromError(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 128 + int(ws.Signal())
			}
			return ws.ExitStatus()
		}
	}
	return -1
}

// Supervise пересылает сигналы из родителя в процесс-группу контейнера (pgid) и ждет завершения cmd.
// Дочерний процесс должен быть запущен с Setpgid=true (pgid == pid).
// При первом SIGTERM/SIGINT шлёт SIGTERM и запускает grace shutdown, затем SIGKILL если не вышел.
// Возвращает exit code контейнера
func Supervise(ctx context.Context, cmd *exec.Cmd, pgid int, grace time.Duration) (int, error) {
	// ждём завершения дочернего процесса
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	// канал для пересылки сигналов из родительского процесса в контейнер
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs,
		syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP,
		syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH,
	)
	defer signal.Stop(sigs)

	termSent := false
	// таймер для grace shutdown
	var killTimer *time.Timer

	for {
		select {
		// дочерний процесс завершился
		case err := <-waitCh:
			if killTimer != nil {
				// защита от kill процесса уже после его завершения
				killTimer.Stop()
			}
			return ExitCodeFromError(err), err

		// пришел внешний сигнал
		case sig := <-sigs:
			// отправка сигнала в контейнер
			// -pgid -> отправка всей процесс-группе контейнера
			_ = syscall.Kill(-pgid, sig.(syscall.Signal))

			switch sig {
			// остановка
			case syscall.SIGINT, syscall.SIGTERM:
				if !termSent {
					// запуск grace shutdown
					termSent = true
					killTimer = time.AfterFunc(grace, func() {
						_ = syscall.Kill(-pgid, syscall.SIGKILL)
					})
				} else {
					// второй сигнал - сразу SIGKILL
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
				}
			}

		// остановка внутренней логикой
		case <-ctx.Done():
			_ = syscall.Kill(-pgid, syscall.SIGTERM)
			select {
			case err := <-waitCh:
				return ExitCodeFromError(err), err
			case <-time.After(grace):
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
				err := <-waitCh
				return ExitCodeFromError(err), err
			}
		}
	}
}
