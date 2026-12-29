package xraywrap

import (
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	xraylog "github.com/xtls/xray-core/common/log"
)

const maxCapturedLogs = 1000

// LogEntry holds a single captured Xray runtime diagnostic message.
type LogEntry struct {
	TimestampMs int64  `json:"timestampMs"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
}

type ringLogHandler struct {
	mu      sync.Mutex
	entries []LogEntry
}

var diagnosticLogs = &ringLogHandler{
	entries: make([]LogEntry, 0, maxCapturedLogs),
}

func (h *ringLogHandler) Handle(msg xraylog.Message) {
	gm, ok := msg.(*xraylog.GeneralMessage)
	if !ok || gm == nil || gm.Severity > xraylog.Severity_Warning {
		return
	}
	h.add(gm.Severity.String(), gm.String())
}

func (h *ringLogHandler) add(severity, message string) {
	applog.Foreign("xray", message)
	entry := LogEntry{TimestampMs: time.Now().UnixMilli(), Severity: severity, Message: message}
	h.mu.Lock()
	if len(h.entries) >= maxCapturedLogs {
		copy(h.entries, h.entries[1:])
		h.entries[len(h.entries)-1] = entry
	} else {
		h.entries = append(h.entries, entry)
	}
	h.mu.Unlock()
}

// LogInfo adds a line of our own to the captured diagnostics.
func LogInfo(message string) {
	diagnosticLogs.add(xraylog.Severity_Info.String(), message)
}

func registerDiagnosticLogHandler() {
	xraylog.RegisterHandler(diagnosticLogs)
}

// RecentXrayLogs returns a copy of the most recent captured Xray warning/error messages.
func RecentXrayLogs() []LogEntry {
	diagnosticLogs.mu.Lock()
	defer diagnosticLogs.mu.Unlock()
	out := make([]LogEntry, len(diagnosticLogs.entries))
	copy(out, diagnosticLogs.entries)
	return out
}
