// chori-helper does the few things of the VPN on macOS that need root.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/choriconnect/chori-core/pkg/machelper"
)

func main() {
	if err := do(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func do(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: chori-helper installed | install <user id> | uninstall | run <program> [arguments]")
	}
	switch args[0] {
	case "installed":
		if !machelper.Installed() {
			return errors.New("not installed")
		}
		return nil
	case "install":
		if len(args) != 2 {
			return errors.New("install needs a user ID")
		}
		return machelper.Install(args[1])
	case "uninstall":
		return machelper.Uninstall()
	case "serve":
		return machelper.Serve()
	case "run":
		return machelper.Run(args[1:])
	}
	return fmt.Errorf("unknown command %q", args[0])
}
