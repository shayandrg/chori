// Command prepare patches the pinned Xray for Android: a connection-owner
// callback and a TUN inbound that stops. Only the Android build uses this copy.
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
	// Xray never stops the TUN inbound, so its reader outlives the session and
	// touches whatever file later reuses the descriptor number.
	patch("app/proxyman/inbound/always.go", "errs = append(errs, h.mux.Close())",
		"errs = append(errs, h.mux.Close(), common.Close(h.proxy))")
	patch("proxy/tun/handler.go", "// Network implements proxy.Inbound\n", `// Close stops reading from the TUN descriptor, which its owner then closes.
func (t *Handler) Close() error {
	if t.stack == nil {
		return nil
	}
	return t.stack.Close()
}

// Network implements proxy.Inbound
`)
	patch("proxy/tun/stack_gvisor.go", "\t\tendpoint.Abort()\n\t}\n",
		"\t\tendpoint.Abort()\n\t}\n\t// Late UDP replies would still be written to the descriptor.\n\t_ = t.stack.RemoveNIC(defaultNIC)\n")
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
