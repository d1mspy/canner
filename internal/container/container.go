package container

import (
	"canner/internal/paths"
	"os/exec"
	"time"

	"github.com/opencontainers/runtime-spec/specs-go"
)

type Container struct {
	Paths paths.Paths
	Spec  *specs.Spec
	Cmd   *exec.Cmd
	PGID  int
	State RuntimeState
}

func NewContainer(paths paths.Paths, spec *specs.Spec) *Container {
	return &Container{
		Paths: paths,
		Spec:  spec,
		State: RuntimeState{Status: statusCreated},
	}
}

func (c *Container) MarkRunning(pid int) error {
	c.State.Status = statusRunning
	c.State.Pid = pid
	c.State.StartedAt = time.Now()
	return c.SaveState()
}

func (c *Container) MarkExited(code int) error {
	c.State.Status = statusExited
	c.State.ExitCode = &code
	t := time.Now()
	c.State.FinishedAt = &t
	return c.SaveState()
}
