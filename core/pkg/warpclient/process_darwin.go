package warpclient

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"github.com/choriconnect/chori-core/pkg/realcard"
)

func prepare(*exec.Cmd) {}

func adopt(p *os.Process) { childproc.Adopt(p.Pid) }

func disown(p *os.Process) { childproc.Disown(p.Pid) }

func keepReadable(string) {}

func markSocket(int) func(string, string, syscall.RawConn) error { return realcard.Control }
