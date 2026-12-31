// Package fetch gets pinned release archives for the build tools.
package fetch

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

// Download returns the archive at url. It keeps a copy in the cache folder, so
// later builds work offline.
func Download(cache, url, digest string) ([]byte, error) {
	file := filepath.Join(cache, path.Base(url))
	if raw, err := os.ReadFile(file); err == nil && check(raw, digest) == nil {
		return raw, nil
	}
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
	if err := check(raw, digest); err != nil {
		return nil, fmt.Errorf("%s: %w", path.Base(url), err)
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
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

// Unpack returns the files of a .zip or .tar.gz under what key makes of their
// paths.
func Unpack(name string, raw []byte, key func(string) string) (map[string][]byte, error) {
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
			files[key(f.Name)], err = io.ReadAll(r)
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
			if files[key(h.Name)], err = io.ReadAll(t); err != nil {
				return nil, err
			}
		}
	}
}

// Write puts one file of an unpacked archive at dest.
func Write(files map[string][]byte, name, dest string, mode os.FileMode) error {
	raw, ok := files[name]
	if !ok {
		return fmt.Errorf("%s is missing from the archive", name)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, raw, mode)
}
