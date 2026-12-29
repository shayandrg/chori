// Package childproc runs the helper programs that carry a tunnel. A helper
// never outlives chori-core, and Owns tells the VPN to leave its traffic alone.
package childproc

import (
	"os/exec"
	"runtime"
	"sync"
	"time"
)

var live sync.Map // pid (uint32) -> struct{}

// Owns reports whether pid is a running helper.
func Owns(pid uint32) bool {
	_, ok := live.Load(pid)
	return ok
}

type Process struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

func Start(cmd *exec.Cmd) (*Process, error) {
	prepare(cmd)
	cmd.WaitDelay = time.Second // its output pipe can outlive it
	p := &Process{cmd: cmd, exited: make(chan struct{})}
	started := make(chan error)
	go func() {
		// Linux ties the parent-death signal to the thread that forked, so
		// that thread has to live as long as the child.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		pid := uint32(cmd.Process.Pid)
		live.Store(pid, struct{}{})
		adopt(cmd.Process)
		started <- nil
		_ = cmd.Wait()
		live.Delete(pid)
		disown(cmd.Process)
		close(p.exited)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Process) Exited() <-chan struct{} { return p.exited }

// Kill ends the process and waits until it is gone.
func (p *Process) Kill() {
	_ = p.cmd.Process.Kill()
	<-p.exited
}
