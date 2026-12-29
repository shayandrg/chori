//go:build cgo

package portproc

/*
#include <dlfcn.h>
#include <sys/types.h>

static pid_t responsible_for(pid_t pid) {
	pid_t (*lookup)(pid_t) = (pid_t (*)(pid_t))dlsym(RTLD_DEFAULT, "responsibility_get_pid_responsible_for_pid");
	return lookup ? lookup(pid) : 0;
}
*/
import "C"

// responsibleFor is the app that macOS holds responsible for a process, such as
// Safari for its network service. macOS has no public function for this.
func responsibleFor(pid int) int {
	if pid <= 0 {
		return 0
	}
	return int(C.responsible_for(C.pid_t(pid)))
}
