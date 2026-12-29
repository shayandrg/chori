package childproc

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReaperKillsWhatIsLeft(t *testing.T) {
	start := func() *exec.Cmd {
		cmd := exec.Command("/bin/sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}
	kept, orphan := start(), start()
	script := exec.Command("/bin/sh", "-c", reaper)
	list := ""
	for _, line := range []string{"+ KEPT", "+ ORPHAN", "- KEPT"} {
		list += line + "\n"
	}
	script.Stdin = strings.NewReader(strings.NewReplacer(
		"KEPT", strconv.Itoa(kept.Process.Pid), "ORPHAN", strconv.Itoa(orphan.Process.Pid)).Replace(list))
	if err := script.Run(); err != nil {
		t.Fatal(err)
	}
	ended := func(cmd *exec.Cmd) bool {
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
			return true
		case <-time.After(time.Second):
			return false
		}
	}
	if !ended(orphan) {
		t.Error("the program is still running")
	}
	if ended(kept) {
		t.Error("a program that was taken off the list was killed")
	}
}
