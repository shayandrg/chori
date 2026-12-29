// Package diag builds the log report that support can ask for.
package diag

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/engine"
)

const maxLog = 1 << 20

func base() string {
	if runtime.GOOS == "android" {
		return os.Getenv("CHORI_DATA_DIR")
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "chori")
}

// Dir is where dumps are saved, "" if there is no such place.
func Dir() string { return folder("diag") }

// OpenLog starts the log file.
func OpenLog() error { return applog.Open(folder("logs")) }

func folder(name string) string {
	if base := base(); base != "" {
		return filepath.Join(base, name)
	}
	return ""
}

// Report is the state now and the newest part of the log.
func Report(eng *engine.Engine) string {
	return fmt.Sprintf("chori logs, %s, %s/%s\n\n== status ==\n%s\n\n== log ==\n%s",
		time.Now().Format(time.RFC3339), runtime.GOOS, runtime.GOARCH,
		applog.HideAccess(Status(eng)), applog.Text(maxLog))
}

// Status can wait for the engine's lock, so it gives up after a while.
func Status(eng *engine.Engine) string {
	status := make(chan string, 1)
	go func() {
		st, _ := json.MarshalIndent(eng.Status(), "", "  ")
		status <- string(st)
	}()
	select {
	case st := <-status:
		return st
	case <-time.After(3 * time.Second):
		return "TIMED OUT after 3s (engine lock held or CPU starved)"
	}
}
