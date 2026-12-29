package tun

import (
	"errors"
	"os"
	"path/filepath"

	"golang.zx2c4.com/wintun"
)

// RemoveTraces undoes what chori changed in Windows, for the uninstaller.
func RemoveTraces() error {
	var errs []error
	m := New()
	if m.Blocked() {
		errs = append(errs, m.Teardown())
	}
	programs, err := ownPrograms()
	errs = append(errs, err)
	if exe, err := os.Executable(); err == nil {
		programs = append(programs, filepath.Join(filepath.Dir(exe), "chori.exe"))
	}
	for _, program := range programs {
		// Fails when there is no rule to delete.
		_ = deleteFirewallRules(program, "in")
		_ = deleteFirewallRules(program, "out")
	}
	// Windows refuses while another program has a card, and that is fine: the
	// driver is shared.
	_ = wintun.Uninstall()
	return errors.Join(errs...)
}
