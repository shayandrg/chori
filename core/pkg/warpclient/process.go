package warpclient

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
)

var live sync.Map // pid (uint32) -> struct{}

// Owns reports whether pid is a WARP process of ours, whose traffic must stay
// outside the VPN that runs over it.
func Owns(pid uint32) bool {
	_, ok := live.Load(pid)
	return ok
}

type process struct {
	cmd    *exec.Cmd
	exited chan struct{}
	log    *logTail
}

func spawn(opts Options, args []string) (*process, error) {
	cmd := exec.Command(opts.Exe, args...)
	cmd.Dir = opts.Dir
	cmd.Env = childEnv()
	log := &logTail{onWarning: opts.OnLog}
	cmd.Stdout, cmd.Stderr = log, log
	prepare(cmd)
	cmd.WaitDelay = time.Second // its output pipe can outlive it
	p := &process{cmd: cmd, exited: make(chan struct{}), log: log}

	started := make(chan error)
	go func() {
		// Linux ties the parent-death signal to the thread that forked, so
		// that thread has to live as long as the child.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			started <- fmt.Errorf("start WARP: %w", err)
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

func (p *process) kill() {
	_ = p.cmd.Process.Kill()
	<-p.exited
}

func (p *process) lastLine() string { return p.log.last() }

// childEnv drops settings a user may have exported for their own Aether.
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AETHER_") && !strings.HasPrefix(kv, "RUST_LOG=") {
			env = append(env, kv)
		}
	}
	return env
}

var (
	logPrefix = regexp.MustCompile(`^\[\S+ +(INFO|WARN|ERROR|DEBUG) +[^\]]*\] *(\[[-+*]\] *)?`)
	edge      = regexp.MustCompile(`(?:using cloudflare edge|HTTP/2 \(TCP\) to|masque-in-masque ready:) (\S+:\d+)`)
	deviceID  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f-]{22}`)
)

// logTail keeps the last line Aether printed and passes its warnings on.
type logTail struct {
	onWarning func(string)

	mu      sync.Mutex
	partial []byte
	line    string
	edge    string
}

func (l *logTail) Write(b []byte) (int, error) {
	l.mu.Lock()
	var warnings []string
	l.partial = append(l.partial, b...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		raw := strings.TrimSpace(string(l.partial[:i]))
		l.partial = l.partial[i+1:]
		if raw == "" {
			continue
		}
		raw = deviceID.ReplaceAllString(raw, "<device>")
		applog.Foreign("aether", raw)
		if m := edge.FindStringSubmatch(raw); m != nil {
			l.edge = m[1]
		}
		level := logPrefix.FindStringSubmatch(raw)
		l.line = strings.TrimPrefix(logPrefix.ReplaceAllString(raw, ""), "Error: ")
		if level != nil && (level[1] == "WARN" || level[1] == "ERROR") {
			warnings = append(warnings, "WARP: "+l.line)
		}
	}
	if len(l.partial) > 8<<10 {
		l.partial = nil
	}
	l.mu.Unlock()
	for _, w := range warnings {
		l.onWarning(w)
	}
	return len(b), nil
}

func (l *logTail) gateway() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.edge
}

func (l *logTail) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.line == "" {
		return "no output"
	}
	return l.line
}
