package machelper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Install puts this program in place as the helper of the user with this ID.
func Install(uid string) error {
	if os.Geteuid() != 0 {
		return errors.New("installing the VPN helper needs an administrator")
	}
	if n, err := strconv.Atoi(uid); err != nil || n <= 0 {
		return fmt.Errorf("%q is not a user", uid)
	}
	gid, err := makeGroup()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(Path), 0o755); err != nil {
		return err
	}
	if err := place(self, gid); err != nil {
		return err
	}
	old, _ := os.ReadFile(PlistPath)
	_, users := installedFor(old)
	if !slices.Contains(users, uid) {
		users = append(users, uid)
	}
	if err := os.WriteFile(PlistPath, []byte(service(users)), 0o644); err != nil {
		return err
	}
	if err := errors.Join(os.Chown(PlistPath, 0, 0), os.Chmod(PlistPath, 0o644)); err != nil {
		return err
	}
	stop()
	for range 20 {
		// The old job needs a moment to go away.
		if err = run("/bin/launchctl", "bootstrap", "system", PlistPath); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// place copies the program with the group bit, which lets Run pass the group on
// to chori-core without root.
func place(self string, gid int) error {
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	next := Path + ".new"
	_ = os.Remove(next)
	out, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	// Changing the owner clears the group bit, so the mode comes last.
	if err := os.Chown(next, 0, gid); err != nil {
		return err
	}
	if err := unix.Chmod(next, 0o2755); err != nil {
		return err
	}
	return os.Rename(next, Path)
}

func stop() { _ = run("/bin/launchctl", "bootout", "system/"+Label) }

func groupID() (int, bool) {
	out, err := output("/usr/bin/dscl", ".", "-read", "/Groups/"+GroupName, "PrimaryGroupID")
	if err != nil {
		return 0, false
	}
	_, value, _ := strings.Cut(out, ":")
	gid, err := strconv.Atoi(strings.TrimSpace(value))
	return gid, err == nil && gid > 0
}

func makeGroup() (int, error) {
	if gid, ok := groupID(); ok {
		return gid, nil
	}
	list, err := output("/usr/bin/dscl", ".", "-list", "/Groups", "PrimaryGroupID")
	if err != nil {
		return 0, fmt.Errorf("list groups: %w", err)
	}
	taken := map[string]bool{}
	for _, line := range strings.Split(list, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			taken[fields[1]] = true
		}
	}
	// macOS hides groups below 500 from its settings.
	gid := 390
	for taken[strconv.Itoa(gid)] {
		if gid--; gid < 300 {
			return 0, errors.New("no free group ID")
		}
	}
	for _, args := range [][]string{
		{},
		{"PrimaryGroupID", strconv.Itoa(gid)},
		{"RealName", "chori VPN"},
		{"Password", "*"},
	} {
		if err := run("/usr/bin/dscl", append([]string{".", "-create", "/Groups/" + GroupName}, args...)...); err != nil {
			return 0, err
		}
	}
	return gid, nil
}

// Uninstall gives the network back and removes everything that Install made.
func Uninstall() error {
	if os.Geteuid() != 0 {
		return errors.New("removing the VPN helper needs an administrator")
	}
	stop()
	s := &session{}
	err := s.claim(6 * time.Second)
	if err == nil {
		err = s.release()
	}
	for _, path := range []string{PlistPath, Path, SocketPath, lockPath} {
		if gone := os.Remove(path); gone != nil && !errors.Is(gone, os.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}
	if _, ok := groupID(); ok {
		err = errors.Join(err, run("/usr/bin/dscl", ".", "-delete", "/Groups/"+GroupName))
	}
	return err
}

// Run becomes another program that the firewall lets out during a VPN session.
func Run(args []string) error {
	if len(args) == 0 {
		return errors.New("no program to run")
	}
	gid := os.Getegid()
	if err := unix.Setregid(gid, gid); err != nil {
		return err
	}
	return unix.Exec(args[0], args, os.Environ())
}
