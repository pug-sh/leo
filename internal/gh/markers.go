package gh

import (
	"regexp"
	"strings"
)

// Leo finds its own issues and comments by these hidden markers, and only trusts them on what it
// authored, since anyone can paste one into a public issue.
const (
	MarkerSecurity       = "leo:security"
	MarkerRelease        = "leo:release"
	MarkerProtos         = "leo:protos"
	MarkerProtosFailed   = "leo:protos-failed"
	MarkerProtosLocked   = "leo:protos-locked"
	MarkerDevicesFailed  = "leo:devices-failed"
	MarkerDevicesLocked  = "leo:devices-locked"
	MarkerDoctor         = "leo:doctor"
	MarkerDocsFailed     = "leo:docs-failed"
	MarkerDocsLocked     = "leo:docs-locked"
	MarkerCompatFailed   = "leo:compat-failed"
	MarkerCapturesFailed = "leo:captures-failed"
	MarkerCapture        = "leo:capture"
	MarkerCaptureLocked  = "leo:capture-locked"
)

func Marker(name string, args ...string) string {
	return "<!-- " + strings.Join(append([]string{name}, args...), " ") + " -->"
}

var markerRE = regexp.MustCompile(`<!--\s*(leo:[a-z-]+)((?:\s+[^\s>]+)*)\s*-->`)

// ParseMarker finds the first marker called name in body and returns its arguments.
func ParseMarker(body, name string) ([]string, bool) {
	for _, m := range markerRE.FindAllStringSubmatch(body, -1) {
		if m[1] == name {
			return strings.Fields(m[2]), true
		}
	}
	return nil, false
}

func HasMarker(body, name string) bool {
	_, ok := ParseMarker(body, name)
	return ok
}

// Unmarked breaks each comment opener in text with a zero-width space, since Leo trusts any marker
// in what it wrote, and text from others goes into that.
func Unmarked(text string) string {
	return strings.ReplaceAll(text, "<!--", "<\u200b!--")
}

// CodeFence is longer than any run of backticks in text, so text can't close it.
func CodeFence(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}
