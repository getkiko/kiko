package main

import (
	"regexp"
	"strings"
)

var (
	ansiEscape = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
	fatalLevel = regexp.MustCompile(`FATAL\[[^\]]*\]\s*(.*)`)
)

// plainOutput is what the core wrote without its colors: both cores color
// the level even when no terminal reads it.
func plainOutput(text string) string { return ansiEscape.ReplaceAllString(text, "") }

// fatalReason is why the core ended, from the last lines it logged; "" when
// they do not say.
func (s *server) fatalReason() string {
	lines := s.logs.snapshot()
	lines = lines[max(0, len(lines)-8):]
	for i := len(lines) - 1; i >= 0; i-- {
		if found := fatalLevel.FindStringSubmatch(plainOutput(lines[i])); found != nil {
			return strings.TrimSpace(found[1])
		}
	}
	return ""
}
