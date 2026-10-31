package node

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// ProcSpec is one release process: the image's entrypoint run from the
// release root as the node's own user (KTD1: no chroot, no namespaces).
type ProcSpec struct {
	Path string
	Args []string
	Dir  string
	Env  []string
	Log  string // file for stdout and stderr
}

// Process is a running release process and its process group.
type Process struct {
	cmd  *exec.Cmd
	done chan struct{}

	mu   sync.Mutex
	code int
}

// StartProcess starts spec in a new process group, with only the given
// environment.
func StartProcess(spec ProcSpec) (*Process, error) {
	logf, err := os.OpenFile(spec.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(spec.Path, spec.Args...)
	cmd.Dir, cmd.Env = spec.Dir, spec.Env
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logf.Close()
		return nil, err
	}
	p := &Process{cmd: cmd, done: make(chan struct{}), code: -1}
	go func() {
		err := cmd.Wait()
		logf.Close()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			code = -1
		}
		p.mu.Lock()
		p.code = code
		p.mu.Unlock()
		close(p.done)
	}()
	return p, nil
}

// Exited is closed when the process has exited.
func (p *Process) Exited() <-chan struct{} { return p.done }

// ExitCode is the exit code once Exited is closed (-1 for a signal).
func (p *Process) ExitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

// Stop waits drain (requests in flight finish), sends SIGTERM to the process
// group, and sends SIGKILL if it is still running after grace (KTD1, U6:
// 5 s drain, 10 s grace). The group gets a final SIGKILL in every case, so a
// child that outlived the leader is not left running.
func (p *Process) Stop(drain, grace time.Duration) {
	pgid := p.cmd.Process.Pid
	defer func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) }()
	select {
	case <-p.done:
		return
	case <-time.After(drain):
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(grace):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-p.done
	}
}
