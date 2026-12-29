package portproc

import (
	"encoding/xml"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func onDisk(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func installed() []App {
	home, _ := os.UserHomeDir()
	return appsIn("/Applications", filepath.Join(home, "Applications"), "/System/Applications", "/System/Cryptexes/App/System/Applications")
}

func appsIn(folders ...string) []App {
	var apps []App
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return fs.SkipDir
			}
			if filepath.Ext(path) != ".app" {
				if d.IsDir() && strings.Count(strings.TrimPrefix(path, folder), "/") > 2 {
					return fs.SkipDir
				}
				return nil
			}
			if program := bundleProgram(path); program != "" {
				apps = append(apps, App{
					Label:  strings.TrimSuffix(filepath.Base(path), ".app"),
					Path:   program,
					Icon:   path,
					ID:     strings.ToLower(filepath.Base(path)),
					System: strings.HasPrefix(path, "/System/Applications/"),
				})
			}
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		})
	}
	return apps
}

// bundleProgram finds the main program of an app bundle.
func bundleProgram(bundle string) string {
	info := filepath.Join(bundle, "Contents/Info.plist")
	data, err := os.ReadFile(info)
	if err != nil {
		return ""
	}
	name := xmlValue(data, "CFBundleExecutable")
	if name == "" {
		// Many apps have a binary list. A guess is much faster than plutil.
		name = strings.TrimSuffix(filepath.Base(bundle), ".app")
		if !onDisk(filepath.Join(bundle, "Contents/MacOS", name)) {
			out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", info).Output()
			if err != nil {
				return ""
			}
			name = strings.TrimSpace(string(out))
		}
	}
	path := filepath.Join(bundle, "Contents/MacOS", name)
	if !onDisk(path) {
		return ""
	}
	return path
}

// xmlValue reads a string from a property list in XML.
func xmlValue(data []byte, key string) string {
	decoder := xml.NewDecoder(strings.NewReader(string(data)))
	found := false
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" && start.Name.Local != "string" {
			continue
		}
		var text string
		if decoder.DecodeElement(&text, &start) != nil {
			return ""
		}
		if start.Name.Local == "key" {
			found = text == key
		} else if found {
			return strings.TrimSpace(text)
		}
	}
}
