// Command prepare adds an Android connection-owner callback to the pinned
// Xray process matcher. Only the Android build uses this local module copy.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	const module = "github.com/xtls/xray-core"
	const dst = "build/xray-android"
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", module).Output()
	if err != nil || len(strings.TrimSpace(string(dir))) == 0 {
		panic("download xray-core before preparing Android")
	}
	if err := os.RemoveAll(dst); err != nil {
		panic(err)
	}
	if err := os.CopyFS(dst, os.DirFS(strings.TrimSpace(string(dir)))); err != nil {
		panic(err)
	}
	// Preserve the flow's original destination even when TLS sniffing replaces it.
	patch("proxy/tun/handler.go", "Source:        source,", "Source:        source,\n        Local: destination,")
	const matcher = "func (m *ProcessNameMatcher) Apply(ctx routing.Context) bool {"
	patch("app/router/condition.go", matcher, `var AndroidPackages func(routing.Context) []string

`+matcher+`
 if AndroidPackages != nil && ctx.GetInboundTag() == "tun-in" {
    if len(m.ProcessNames)==0 { return false }
    for _, name := range AndroidPackages(ctx) {
       if slices.Contains(m.ProcessNames, name) { return true }
    }
    return false
 }`)
	if err := exec.Command("go", "mod", "edit", "-replace="+module+"=./"+dst).Run(); err != nil {
		panic(err)
	}
}

func patch(file, old, next string) {
	path := filepath.Join("build/xray-android", file)
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	if strings.Count(string(data), old) != 1 {
		panic(fmt.Sprintf("check Xray Android overlay for %s", file))
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, next, 1)), 0644); err != nil {
		panic(err)
	}
}
