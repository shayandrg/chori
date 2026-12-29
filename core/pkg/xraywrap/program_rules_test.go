package xraywrap

import (
	"regexp"
	"testing"
)

func TestProgramPattern(t *testing.T) {
	const safari = "/Applications/Safari.app/Contents/MacOS/Safari"
	const network = "/System/Library/Frameworks/WebKit.framework/XPCServices/com.apple.WebKit.Networking"
	for _, test := range []struct {
		programs []string
		program  string
		want     bool
	}{
		{[]string{"Safari"}, safari, true},
		{[]string{"safari"}, network + "\n" + safari, true},
		{[]string{"Safari"}, network, false},
		{[]string{"Safari"}, "/Applications/Not Safari", false},
		{[]string{safari}, safari, true},
		{[]string{"/Applications/Google Chrome.app/"}, "/Applications/Google Chrome.app/Contents/Frameworks/Helper", true},
		{[]string{"/Applications/Google Chrome.app/"}, "/Applications/Google ChromeXapp/a", false},
		{[]string{"Telegram", "Safari"}, "", false},
	} {
		if got := regexp.MustCompile(programPattern(test.programs)).MatchString(test.program); got != test.want {
			t.Errorf("%q matches %q: %v", test.programs, test.program, got)
		}
	}
	if programPattern([]string{" ", `""`}) != "" {
		t.Error("a rule without programs would match every program")
	}
}
