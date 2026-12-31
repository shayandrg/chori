package xraywrap

import (
	"path/filepath"
	"regexp"
	"strings"
)

// On macOS and Linux the tunnel notes the program of each connection in these attributes.
// The program attribute is empty for an unknown program.
const (
	programAttribute = "program"
	ownAttribute     = "own"
)

// withLinkTargets adds where links lead, as macOS names running programs by that.
func withLinkTargets(programs []string) []string {
	var all []string
	for _, p := range programs {
		p = filepath.ToSlash(strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"'`)))
		all = append(all, p)
		if !strings.Contains(p, "/") {
			continue
		}
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		target = filepath.ToSlash(target)
		if strings.HasSuffix(p, "/") {
			target = strings.TrimSuffix(target, "/") + "/"
		}
		if target != p {
			all = append(all, target)
		}
	}
	return all
}

// programPattern matches the program attribute, which has one path per line,
// for the names, paths and folders (with a slash at the end) of a rule.
func programPattern(programs []string) string {
	var options []string
	for _, p := range withLinkTargets(programs) {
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
