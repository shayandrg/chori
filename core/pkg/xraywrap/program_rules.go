package xraywrap

import (
	"path/filepath"
	"regexp"
	"strings"
)

// On macOS the tunnel notes the program of each connection in these attributes.
// The program attribute is empty for an unknown program.
const (
	programAttribute = "program"
	ownAttribute     = "own"
)

// programPattern matches the program attribute, which has one path per line,
// for the names, paths and folders (with a slash at the end) of a rule.
func programPattern(programs []string) string {
	var options []string
	for _, p := range programs {
		p = filepath.ToSlash(strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"'`)))
		switch {
		case p == "":
		case strings.HasSuffix(p, "/"):
			options = append(options, regexp.QuoteMeta(p)+".*")
		case strings.Contains(p, "/"):
			options = append(options, regexp.QuoteMeta(p))
		default:
			options = append(options, "(?:.*/)?"+regexp.QuoteMeta(p))
		}
	}
	if len(options) == 0 {
		return ""
	}
	return "(?im)^(?:" + strings.Join(options, "|") + ")$"
}
