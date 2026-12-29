package childproc

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/choriconnect/chori-core/pkg/applog"
)

func prepare(*exec.Cmd) {}

func adopt(p *os.Process) { Adopt(p.Pid) }

func disown(p *os.Process) { Disown(p.Pid) }

// reaper kills the programs in its list when its input ends. macOS cannot do
// that by itself when chori-core crashes.
const reaper = `live=" "
while read -r op pid; do
	case $op in
	+) live="$live$pid " ;;
	-) live="${live%% $pid *} ${live#* $pid }" ;;
	esac
done
[ "$live" = " " ] || kill -9 $live 2>/dev/null`

var (
	reaperMu sync.Mutex
	toReaper = sync.OnceValue(func() io.Writer {
		cmd := exec.Command("/bin/sh", "-c", reaper)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		in, err := cmd.StdinPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			applog.Logf("helper programs would outlive a crash: %v", err)
			return io.Discard
		}
		go cmd.Wait()
		return in
	})
)

func tellReaper(op string, pid int) {
	reaperMu.Lock()
	defer reaperMu.Unlock()
	_, _ = fmt.Fprintln(toReaper(), op, pid)
}

// Adopt makes sure that the process ends when this one does.
func Adopt(pid int) { tellReaper("+", pid) }

// Disown forgets a process that has ended, as its ID can be used again.
func Disown(pid int) { tellReaper("-", pid) }
