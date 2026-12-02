package main

import (
	"regexp"
	"strings"
)

// shadowMark starts the tag Kiko's configuration gives a shadow of an
// exit, an outbound an app keeps for itself dialing through hops of its
// own: the mark, the shadow's ID, a space and the exit's tag ("⇢out_1a2b
// 香港 01"). No tag of the user's starts with it. It is the console's
// model.ShadowMark; the console's module is not this one's, and
// TestShadowTags here keeps the same cases as its TestShadowCodec.
const shadowMark = "⇢"

var shadowMarks = regexp.MustCompile(shadowMark + `[^\s` + shadowMark + `]+ `)

// shownTags is text with each shadow's tag in it shown as the exit's tag
// it holds, as Kiko shows it: no shadow's tag is exported as it is.
func shownTags(text string) string {
	if !strings.Contains(text, shadowMark) {
		return text
	}
	return shadowMarks.ReplaceAllString(text, "")
}
