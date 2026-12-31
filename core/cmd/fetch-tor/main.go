// Command fetch-tor puts the pinned Tor Expert Bundle, which the Tor method
// runs, into an app bundle. Windows uses scripts/prepare_tor_windows.ps1.
//
//	go run ./cmd/fetch-tor linux <bundle folder>
//	go run ./cmd/fetch-tor android <app/android/app/src/main>
//	go run ./cmd/fetch-tor macos <core folder in the app bundle>
//
// Downloads are checked against the digests from Tor Project's
// sha256sums-signed-build.txt and cached in build/tor-<system>, so later builds
// work offline.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	version = "16.0.3"
	baseURL = "https://archive.torproject.org/tor-package-archive/torbrowser"
)

type bundle struct {
	cache           string
	archive, sha256 string
	abi             string // Android only
}

var linuxBundle = bundle{
	cache:   "build/tor-linux",
	archive: "tor-expert-bundle-linux-x86_64-" + version + ".tar.gz",
	sha256:  "a3fae0d3c263b81ba09e3446bd2af92bc9f8f6edf5bd8f16ab666c6140dc29f7",
}

// linuxFiles maps each file to its mode. All of them land in one folder.
var linuxFiles = map[string]os.FileMode{
	"tor/tor":                                 0o755,
	"tor/libcrypto.so.3":                      0o755,
	"tor/libssl.so.3":                         0o755,
	"tor/libevent-2.1.so.7":                   0o755,
	"tor/pluggable_transports/lyrebird":       0o755,
	"tor/pluggable_transports/pt_config.json": 0o644,
	"data/geoip":                              0o644,
	"data/geoip6":                             0o644,
}

var androidBundles = []bundle{
	{
		cache:   "build/tor-android",
		archive: "tor-expert-bundle-android-aarch64-" + version + ".tar.gz",
		sha256:  "9d052898c39e8aeaa2035df4db205ef7f6afadfd26e606ca42107d1f1f08f5a5",
		abi:     "arm64-v8a",
	},
	{
		cache:   "build/tor-android",
		archive: "tor-expert-bundle-android-armv7-" + version + ".tar.gz",
		sha256:  "07146c3c874e609591832465979d2347e4b9b80542ef720af99241e5acd74783",
		abi:     "armeabi-v7a",
	},
}

// scripts/build_macos.sh joins the two into universal programs.
var macBundles = []bundle{
	{
		cache:   "build/tor-macos",
		archive: "tor-expert-bundle-macos-aarch64-" + version + ".tar.gz",
		sha256:  "0afc78ae11288edd5e5cbb6f3ca45ede0505f275aabd95ccccd620630ee59e28",
		abi:     "arm64",
	},
	{
		cache:   "build/tor-macos",
		archive: "tor-expert-bundle-macos-x86_64-" + version + ".tar.gz",
		sha256:  "57b86966733bc1abf7f2aedaad95a94f4dd79517bdadf9028260f2ac97204a8a",
		abi:     "x86_64",
	},
}

var macFiles = map[string]string{
	"tor/tor":                           "tor",
	"tor/libevent-2.1.7.dylib":          "libevent-2.1.7.dylib",
	"tor/pluggable_transports/lyrebird": "lyrebird",
}

var macAssets = []string{"data/geoip", "data/geoip6", "tor/pluggable_transports/pt_config.json"}

var sharedAssets = map[string]string{
	"data/geoip":  "assets/tor/geoip",
	"data/geoip6": "assets/tor/geoip6",
	"tor/pluggable_transports/pt_config.json": "assets/tor/pt_config.json",
}

func main() {
	install := map[string]func(string) error{"linux": installLinux, "android": installAndroid, "macos": installMac}
	if len(os.Args) != 3 || install[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: fetch-tor linux|android|macos <folder>")
		os.Exit(2)
	}
	if err := install[os.Args[1]](os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "fetch-tor:", err)
		os.Exit(1)
	}
}

func installMac(dest string) error {
	dest = filepath.Join(dest, "tor")
	for _, b := range macBundles {
		files, err := open(b)
		if err != nil {
			return err
		}
		for src, name := range macFiles {
			if err := writeEntry(files, src, filepath.Join(dest, name+"."+b.abi), 0o755); err != nil {
				return err
			}
		}
		for _, src := range macAssets {
			if err := writeEntry(files, src, filepath.Join(dest, path.Base(src)), 0o644); err != nil {
				return err
			}
		}
		if err := writeLicenses(files, filepath.Join(dest, "licenses"), "macOS"); err != nil {
			return err
		}
	}
	return nil
}

func installLinux(dest string) error {
	files, err := open(linuxBundle)
	if err != nil {
		return err
	}
	dest = filepath.Join(dest, "tor")
	for name, mode := range linuxFiles {
		if err := writeEntry(files, name, filepath.Join(dest, path.Base(name)), mode); err != nil {
			return err
		}
	}
	return writeLicenses(files, filepath.Join(dest, "licenses"), "Linux")
}

func installAndroid(dest string) error {
	for i, b := range androidBundles {
		files, err := open(b)
		if err != nil {
			return err
		}
		// Android runs only programs named lib*.so from jniLibs/<abi>/.
		if err := writeEntry(files, "tor/libTor.so", filepath.Join(dest, "jniLibs", b.abi, "libtor.so"), 0o755); err != nil {
			return err
		}
		if err := writeEntry(files, "tor/pluggable_transports/lyrebird", filepath.Join(dest, "jniLibs", b.abi, "liblyrebird.so"), 0o755); err != nil {
			return err
		}
		if i == 0 {
			for src, dst := range sharedAssets {
				if err := writeEntry(files, src, filepath.Join(dest, dst), 0o644); err != nil {
					return err
				}
			}
			versionFile := filepath.Join(dest, "assets/tor/VERSION")
			if err := os.WriteFile(versionFile, []byte(version+"\n"), 0o644); err != nil {
				return err
			}
			if err := writeLicenses(files, filepath.Join(dest, "assets/licenses/tor"), "Android"); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeLicenses(files map[string][]byte, dest, system string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	found := false
	for name, data := range files {
		if strings.HasPrefix(name, "docs/") && strings.HasSuffix(name, ".txt") {
			if err := os.WriteFile(filepath.Join(dest, path.Base(name)), data, 0o644); err != nil {
				return err
			}
			found = true
		}
	}
	if !found {
		return errors.New("Tor license notices missing from archive")
	}
	source := fmt.Sprintf("Tor Expert Bundle for %s %s, unmodified.\nDownload: %s/%s/\n", system, version, baseURL, version)
	return os.WriteFile(filepath.Join(dest, "SOURCE.txt"), []byte(source), 0o644)
}

func open(b bundle) (map[string][]byte, error) {
	raw, err := download(b)
	if err != nil {
		return nil, err
	}
	files, err := unpack(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", b.archive, err)
	}
	return files, nil
}

func download(b bundle) ([]byte, error) {
	file := filepath.Join(b.cache, version, b.archive)
	if raw, err := os.ReadFile(file); err == nil && check(raw, b.sha256) == nil {
		return raw, nil
	}
	url := fmt.Sprintf("%s/%s/%s", baseURL, version, b.archive)
	fmt.Println("Downloading", url)
	var raw []byte
	var err error
	for try := range 3 {
		time.Sleep(time.Duration(try) * 3 * time.Second)
		if raw, err = get(url); err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if err := check(raw, b.sha256); err != nil {
		return nil, fmt.Errorf("%s: %w", b.archive, err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	return raw, os.WriteFile(file, raw, 0o644)
}

func get(url string) ([]byte, error) {
	client := http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func check(raw []byte, want string) error {
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("checksum is %s, expected %s", got, want)
	}
	return nil
}

func unpack(raw []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	files := map[string][]byte{}
	for t := tar.NewReader(gz); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			clean := strings.TrimPrefix(path.Clean(h.Name), "./")
			data, err := io.ReadAll(t)
			if err != nil {
				return nil, err
			}
			files[clean] = data
		}
	}
}

func writeEntry(files map[string][]byte, src, dst string, mode os.FileMode) error {
	raw, ok := files[src]
	if !ok {
		return fmt.Errorf("%s is missing from the archive", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, raw, mode)
}
