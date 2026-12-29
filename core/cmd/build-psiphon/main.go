// Command build-psiphon compiles Psiphon's console client from its official
// source and puts it into an app bundle.
//
//	go run ./cmd/build-psiphon windows <bundle folder>
//	go run ./cmd/build-psiphon linux <bundle folder>
//	go run ./cmd/build-psiphon macos <core folder in the app bundle>
//	go run ./cmd/build-psiphon android <app/android/app/src/main>
//
// The source and the results are cached in build/psiphon, so later builds are
// instant and work offline. Android needs ANDROID_NDK_HOME.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	version = "v2.0.44"
	commit  = "97c7eb11de4e7f5ebb3cfe7ee4c823764ca6aa21"
	repo    = "https://github.com/Psiphon-Labs/psiphon-tunnel-core"
	cache   = "build/psiphon"
	// Oldest Android the app runs on.
	androidAPI = "24"
)

type build struct {
	goos, goarch, goarm string
	clang               string // Android only
	dest                string // path inside the bundle
}

type bundle struct {
	builds  []build
	license string
}

var bundles = map[string]bundle{
	"windows": {[]build{{goos: "windows", goarch: "amd64", dest: "psiphon/psiphon-tunnel-core.exe"}}, "psiphon/licenses"},
	"linux":   {[]build{{goos: "linux", goarch: "amd64", dest: "psiphon/psiphon-tunnel-core"}}, "psiphon/licenses"},
	// scripts/build_macos.sh joins the two into one universal program.
	"macos": {[]build{
		{goos: "darwin", goarch: "arm64", dest: "psiphon/psiphon-tunnel-core.arm64"},
		{goos: "darwin", goarch: "amd64", dest: "psiphon/psiphon-tunnel-core.x86_64"},
	}, "psiphon/licenses"},
	// Android runs only programs named lib*.so that come out of the APK.
	"android": {[]build{
		{goos: "android", goarch: "arm64", clang: "aarch64-linux-android", dest: "jniLibs/arm64-v8a/libpsiphon.so"},
		{goos: "android", goarch: "arm", goarm: "7", clang: "armv7a-linux-androideabi", dest: "jniLibs/armeabi-v7a/libpsiphon.so"},
	}, "assets/licenses/psiphon"},
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: build-psiphon windows|linux|macos|android <folder>")
		os.Exit(2)
	}
	if err := install(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "build-psiphon:", err)
		os.Exit(1)
	}
}

func install(target, dest string) error {
	b, ok := bundles[target]
	if !ok {
		return fmt.Errorf("unknown target %q", target)
	}
	src, err := filepath.Abs(filepath.Join(cache, version, "src"))
	if err != nil {
		return err
	}
	for _, p := range b.builds {
		out := filepath.Join(filepath.Dir(src), p.goos+"-"+p.goarch, filepath.Base(p.dest))
		if _, err := os.Stat(out); err != nil {
			if err := fetch(src); err != nil {
				return err
			}
			if err := compile(p, src, out); err != nil {
				return err
			}
		}
		if err := copyFile(out, filepath.Join(dest, p.dest), 0o755); err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(src, "LICENSE"), filepath.Join(dest, b.license, "LICENSE.txt"), 0o644); err != nil {
		return err
	}
	source := fmt.Sprintf("Psiphon tunnel core %s, unmodified, under the GNU GPL v3.\nSource code: %s/tree/%s\n", version, repo, commit)
	return os.WriteFile(filepath.Join(dest, b.license, "SOURCE.txt"), []byte(source), 0o644)
}

// fetch checks out the pinned commit. Git verifies its content by the hash.
func fetch(src string) error {
	if head, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output(); err == nil && strings.TrimSpace(string(head)) == commit {
		return nil
	}
	if err := os.RemoveAll(src); err != nil {
		return err
	}
	if err := os.MkdirAll(src, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "core.longpaths", "true"},
		{"config", "core.autocrlf", "false"},
		{"fetch", "-q", "--depth", "1", repo + ".git", commit},
		{"checkout", "-q", commit},
	} {
		if err := run(src, nil, "git", args...); err != nil {
			return err
		}
	}
	return nil
}

func compile(p build, src, out string) error {
	env := []string{"GOFLAGS=-mod=vendor", "GOOS=" + p.goos, "GOARCH=" + p.goarch, "GOARM=" + p.goarm}
	args := []string{"build", "-trimpath"}
	ldflags := "-s -w"
	if p.goos == "android" {
		host := map[string]string{"windows": "windows-x86_64", "darwin": "darwin-x86_64"}[runtime.GOOS]
		if host == "" {
			host = "linux-x86_64"
		}
		clang := filepath.Join(os.Getenv("ANDROID_NDK_HOME"), "toolchains/llvm/prebuilt", host, "bin", p.clang+androidAPI+"-clang")
		if runtime.GOOS == "windows" {
			clang += ".cmd"
		}
		if _, err := os.Stat(clang); err != nil {
			return fmt.Errorf("set ANDROID_NDK_HOME to an Android NDK: %w", err)
		}
		env = append(env, "CGO_ENABLED=1", "CC="+clang)
		args = append(args, "-buildmode=pie")
		// A dependency links to a private function of the net package.
		ldflags += " -checklinkname=0"
	} else {
		env = append(env, "CGO_ENABLED=0")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	fmt.Printf("Building Psiphon %s for %s/%s\n", version, p.goos, p.goarch)
	partial := out + ".partial"
	if err := run(src, env, "go", append(args, "-ldflags", ldflags, "-o", partial, "./ConsoleClient")...); err != nil {
		return err
	}
	return os.Rename(partial, out)
}

func run(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return nil
}

func copyFile(from, to string, mode os.FileMode) error {
	raw, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, raw, mode)
}
