// Command fetch-aether puts the pinned Aether release, which the WARP method
// runs, into an app bundle.
//
//	go run ./cmd/fetch-aether windows <bundle folder>
//	go run ./cmd/fetch-aether linux <bundle folder>
//	go run ./cmd/fetch-aether macos <core folder in the app bundle>
//	go run ./cmd/fetch-aether android <app/android/app/src/main>
//
// Downloads are checked against the digests below and cached in
// build/aether, so later builds work offline.
package main

import (
	"archive/tar"
	"archive/zip"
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
	"time"
)

const (
	version = "v2.5.0"
	repo    = "https://github.com/CluvexStudio/Aether"
	cache   = "build/aether"
)

type asset struct {
	archive, sha256 string
	binary          string // name inside the archive
	dest            string // path inside the bundle
}

type bundle struct {
	assets   []asset
	licenses string
}

var bundles = map[string]bundle{
	"windows": {[]asset{
		{"aether-windows-x86_64.zip", "5e1200abf0c4ad0ed26677d4af8622b08aa4adb8005abd9bd28ed1e03102ed0e", "aether.exe", "aether/aether.exe"},
	}, "aether/licenses"},
	// The musl build does not depend on the distribution's C library.
	"linux": {[]asset{
		{"aether-linux-x86_64-musl.tar.gz", "83e4461c42ce063cfa89e0c3ba4bebfbd9509fae539ca9b234c32bc3a574d465", "aether", "aether/aether"},
	}, "aether/licenses"},
	// scripts/build_macos.sh joins the two into one universal program.
	"macos": {[]asset{
		{"aether-macos-arm64.tar.gz", "5fc34b2d784584434363870ed80532a73c075f9cb8408613cf664ebf42816158", "aether", "aether/aether.arm64"},
		{"aether-macos-x86_64.tar.gz", "0658c11e825fa57c08476575c26ac6b8b612f9e122e863ff79dc4351796b69a4", "aether", "aether/aether.x86_64"},
	}, "aether/licenses"},
	// Android runs only programs named lib*.so that come out of the APK.
	"android": {[]asset{
		{"aether-android-arm64.tar.gz", "24e5ada7cab528da4c876c6686c3b67f3500a70e4a146139f18a620800c12c5f", "aether", "jniLibs/arm64-v8a/libaether.so"},
		{"aether-android-armv7.tar.gz", "15b30531c8357da2181f693cd4d5cc99f17db03b1b8c0f1f3493b41e73ea4581", "aether", "jniLibs/armeabi-v7a/libaether.so"},
	}, "assets/licenses/aether"},
}

var licenseFiles = []string{"aether-LICENSE.txt", "THIRD-PARTY-NOTICES.txt"}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: fetch-aether windows|linux|macos|android <folder>")
		os.Exit(2)
	}
	if err := install(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "fetch-aether:", err)
		os.Exit(1)
	}
}

func install(target, dest string) error {
	b, ok := bundles[target]
	if !ok {
		return fmt.Errorf("unknown target %q", target)
	}
	for _, a := range b.assets {
		raw, err := download(a)
		if err != nil {
			return err
		}
		files, err := unpack(a.archive, raw)
		if err != nil {
			return fmt.Errorf("%s: %w", a.archive, err)
		}
		if err := write(files, a.binary, filepath.Join(dest, a.dest), 0o755); err != nil {
			return err
		}
		for _, name := range licenseFiles {
			if err := write(files, name, filepath.Join(dest, b.licenses, name), 0o644); err != nil {
				return err
			}
		}
	}
	source := fmt.Sprintf("Aether %s, unmodified, under the GNU AGPL v3.\nSource code: %s/tree/%s\n", version, repo, version)
	return os.WriteFile(filepath.Join(dest, b.licenses, "SOURCE.txt"), []byte(source), 0o644)
}

func download(a asset) ([]byte, error) {
	file := filepath.Join(cache, version, a.archive)
	if raw, err := os.ReadFile(file); err == nil && check(raw, a.sha256) == nil {
		return raw, nil
	}
	url := fmt.Sprintf("%s/releases/download/%s/%s", repo, version, a.archive)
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
	if err := check(raw, a.sha256); err != nil {
		return nil, fmt.Errorf("%s: %w", a.archive, err)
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

// unpack returns the files of an archive by base name.
func unpack(name string, raw []byte) (map[string][]byte, error) {
	files := map[string][]byte{}
	if path.Ext(name) == ".zip" {
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			files[path.Base(f.Name)], err = io.ReadAll(r)
			r.Close()
			if err != nil {
				return nil, err
			}
		}
		return files, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	for t := tar.NewReader(gz); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			if files[path.Base(h.Name)], err = io.ReadAll(t); err != nil {
				return nil, err
			}
		}
	}
}

func write(files map[string][]byte, name, dest string, mode os.FileMode) error {
	raw, ok := files[name]
	if !ok {
		return fmt.Errorf("%s is missing from the archive", name)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, raw, mode)
}
