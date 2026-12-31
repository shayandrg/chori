// Command fetch-tor puts the Tor Project's pinned Linux programs, which the Tor
// method runs, into an app bundle. Windows uses scripts/prepare_tor_windows.ps1.
//
//	go run ./cmd/fetch-tor <bundle folder>
package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/choriconnect/chori-core/cmd/internal/fetch"
)

const (
	version = "16.0.3"
	archive = "tor-expert-bundle-linux-x86_64-" + version + ".tar.gz"
	digest  = "a3fae0d3c263b81ba09e3446bd2af92bc9f8f6edf5bd8f16ab666c6140dc29f7"
	url     = "https://archive.torproject.org/tor-package-archive/torbrowser/" + version + "/" + archive
)

var programs = []string{
	"tor/tor", "tor/libcrypto.so.3", "tor/libssl.so.3", "tor/libevent-2.1.so.7",
	"tor/pluggable_transports/lyrebird",
}

var data = []string{"tor/pluggable_transports/pt_config.json", "data/geoip", "data/geoip6"}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fetch-tor <folder>")
		os.Exit(2)
	}
	if err := install(filepath.Join(os.Args[1], "tor")); err != nil {
		fmt.Fprintln(os.Stderr, "fetch-tor:", err)
		os.Exit(1)
	}
}

func install(dest string) error {
	raw, err := fetch.Download("build/tor-linux", url, digest)
	if err != nil {
		return err
	}
	files, err := fetch.Unpack(archive, raw, path.Clean)
	if err != nil {
		return fmt.Errorf("%s: %w", archive, err)
	}
	for _, name := range programs {
		if err := fetch.Write(files, name, filepath.Join(dest, path.Base(name)), 0o755); err != nil {
			return err
		}
	}
	for _, name := range data {
		if err := fetch.Write(files, name, filepath.Join(dest, path.Base(name)), 0o644); err != nil {
			return err
		}
	}
	for name := range files {
		if strings.HasPrefix(name, "docs/") {
			if err := fetch.Write(files, name, filepath.Join(dest, "licenses", path.Base(name)), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
