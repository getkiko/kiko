package main

import (
	"regexp"
	"strings"
)

var (
	ansiEscape = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
	// fatalLine is a line of the log the core wrote as it ended, after the
	// time it was logged at. Neither core formats it by the log options.
	// Kiko's own lines start with "[kiko]" and may quote one.
	fatalLine = regexp.MustCompile(`^\S+ FATAL\[[^\]]*\]\s*(.*)`)
)

// plainOutput is what the core wrote without its colors: both cores color
// the level even when no terminal reads it.
func plainOutput(text string) string { return ansiEscape.ReplaceAllString(text, "") }

// fatalReason is why the core started last ended, from the last lines it
// logged; "" when they do not say. s.mu is held.
func (s *server) fatalReason() string {
	lines := s.logs.since(s.coreLogMark)
	lines = lines[max(0, len(lines)-8):]
	for i := len(lines) - 1; i >= 0; i-- {
		if found := fatalLine.FindStringSubmatch(plainOutput(lines[i])); found != nil {
			return strings.TrimSpace(found[1])
		}
	}
	return ""
}
