// Command fetch-tor puts the pinned Tor Expert Bundle for Android into the
// app bundle so the Tor route can run libtor.so and liblyrebird.so locally.
//
//	go run ./cmd/fetch-tor android <app/android/app/src/main>
//
// Downloads are checked against the digests from Tor Project's
// sha256sums-signed-build.txt and cached in build/tor-android, so later builds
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
	cache   = "build/tor-android"
)

type abiBundle struct {
	archive, sha256 string
	abi             string
}

var androidBundles = []abiBundle{
	{
		archive: "tor-expert-bundle-android-aarch64-" + version + ".tar.gz",
		sha256:  "9d052898c39e8aeaa2035df4db205ef7f6afadfd26e606ca42107d1f1f08f5a5",
		abi:     "arm64-v8a",
	},
	{
		archive: "tor-expert-bundle-android-armv7-" + version + ".tar.gz",
		sha256:  "07146c3c874e609591832465979d2347e4b9b80542ef720af99241e5acd74783",
		abi:     "armeabi-v7a",
	},
}

var sharedAssets = map[string]string{
	"data/geoip":                           "assets/tor/geoip",
	"data/geoip6":                          "assets/tor/geoip6",
	"tor/pluggable_transports/pt_config.json": "assets/tor/pt_config.json",
}

func main() {
	if len(os.Args) != 3 || os.Args[1] != "android" {
		fmt.Fprintln(os.Stderr, "usage: fetch-tor android <app/android/app/src/main>")
		os.Exit(2)
	}
	if err := installAndroid(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "fetch-tor:", err)
		os.Exit(1)
	}
}

func installAndroid(dest string) error {
	for i, b := range androidBundles {
		raw, err := download(b)
		if err != nil {
			return err
		}
		files, err := unpack(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", b.archive, err)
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
			licensesDir := filepath.Join(dest, "assets/licenses/tor")
			if err := os.MkdirAll(licensesDir, 0o755); err != nil {
				return err
			}
			wroteLicense := false
			for name, data := range files {
				if strings.HasPrefix(name, "docs/") && strings.HasSuffix(name, ".txt") {
					if err := os.WriteFile(filepath.Join(licensesDir, path.Base(name)), data, 0o644); err != nil {
						return err
					}
					wroteLicense = true
				}
			}
			if !wroteLicense {
				return errors.New("Tor license notices missing from archive")
			}
			source := fmt.Sprintf("Tor Expert Bundle for Android %s, unmodified.\nDownload: %s/%s/\n", version, baseURL, version)
			if err := os.WriteFile(filepath.Join(licensesDir, "SOURCE.txt"), []byte(source), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func download(b abiBundle) ([]byte, error) {
	file := filepath.Join(cache, version, b.archive)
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
