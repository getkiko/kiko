// Package l10n says kiko-server's messages in the language of the app that
// asks: the server writes them in English, its source language, and the
// API translates what it answers into Simplified or Traditional Chinese
// for a request whose Accept-Language prefers one. The CLI and the logs
// stay English.
//
// The catalog lists each English message, a plain text or a printf
// format, with its translations. Translate finds the message a text was
// made from, translates the values it was made with the same way (as an
// error wrapping another), and makes the text again in the language.
package l10n

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:embed catalog.json
var catalogJSON []byte

// Languages are the languages the server says its messages in besides
// English.
var Languages = []string{"zh-Hans", "zh-Hant"}

// entry is a message of the catalog.
type entry struct {
	EN   string `json:"en"`
	Hans string `json:"zh-Hans"`
	Hant string `json:"zh-Hant"`
}

func (e *entry) in(lang string) string {
	switch lang {
	case "zh-Hans":
		return e.Hans
	case "zh-Hant":
		return e.Hant
	}
	return e.EN
}

// template is a message with verbs: the expression that matches texts it
// made, the order of its arguments and the literal text it holds.
type template struct {
	entry   *entry
	re      *regexp.Regexp
	order   []int    // argument of each verb, as written
	parts   []string // the literal pieces, to rule out texts quickly
	literal int      // the length of the literal text, to prefer the longest
}

type catalog struct {
	plain     map[string]*entry
	templates []template
}

var (
	loadOnce sync.Once
	loaded   *catalog
)

func get() *catalog {
	loadOnce.Do(func() {
		c := &catalog{plain: map[string]*entry{}}
		var entries []*entry
		if err := json.Unmarshal(catalogJSON, &entries); err != nil {
			panic("l10n: catalog: " + err.Error())
		}
		for _, e := range entries {
			if t, ok := compile(e); ok {
				c.templates = append(c.templates, t)
			} else {
				c.plain[e.EN] = e
			}
		}
		loaded = c
	})
	return loaded
}

// verb matches a printf verb, with an explicit argument index or not.
var verb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*\d*(?:\.\d+)?[a-zA-Z%]`)

// compile makes the template of a message with verbs; ok is false for
// plain text.
func compile(e *entry) (template, bool) {
	locs := verb.FindAllStringSubmatchIndex(e.EN, -1)
	t := template{entry: e}
	var pattern strings.Builder
	pattern.WriteString(`(?s)^`)
	last, next := 0, 0
	for _, loc := range locs {
		v := e.EN[loc[0]:loc[1]]
		if v == "%%" {
			continue
		}
		piece := e.EN[last:loc[0]]
		pattern.WriteString(regexp.QuoteMeta(strings.ReplaceAll(piece, "%%", "%")))
		t.parts = append(t.parts, strings.ReplaceAll(piece, "%%", "%"))
		t.literal += len(piece)
		pattern.WriteString(`(.+?)`)
		index := next
		if loc[2] >= 0 {
			index, _ = strconv.Atoi(e.EN[loc[2]+1 : loc[3]-1])
			index--
		}
		t.order = append(t.order, index)
		next = index + 1
		last = loc[1]
	}
	if len(t.order) == 0 {
		return template{}, false
	}
	if letters(e.EN) < minLetters {
		// Too little text to tell it from another's ("(%s)"): such a
		// message is said only where it is the whole text.
		return template{}, false
	}
	tail := e.EN[last:]
	pattern.WriteString(regexp.QuoteMeta(strings.ReplaceAll(tail, "%%", "%")))
	pattern.WriteString(`$`)
	t.parts = append(t.parts, strings.ReplaceAll(tail, "%%", "%"))
	t.literal += len(tail)
	t.re = regexp.MustCompile(pattern.String())
	return t, true
}

// minLetters is the least literal text a format holds to be matched
// inside other texts.
const minLetters = 6

func letters(format string) int {
	n := 0
	for _, r := range verb.ReplaceAllString(format, "") {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// Translate says text, a message of the server in English, in lang, as
// "zh-Hans" or "zh-Hant"; any other language, or a text that is no
// message of the catalog, comes back as it is.
func Translate(text, lang string) string {
	if text == "" || (lang != "zh-Hans" && lang != "zh-Hant") {
		return text
	}
	return get().translate(text, lang, 0)
}

func (c *catalog) translate(text, lang string, depth int) string {
	if e, ok := c.plain[text]; ok {
		return e.in(lang)
	}
	if depth > 8 {
		return text
	}
	var best *template
	var args []string
	for i := range c.templates {
		t := &c.templates[i]
		if best != nil && t.literal <= best.literal {
			continue
		}
		if !t.contains(text) {
			continue
		}
		m := t.re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		best, args = t, m[1:]
	}
	if best == nil {
		return text
	}
	// The values a verb took, by argument: each translated in turn.
	values := map[int]string{}
	for i, index := range best.order {
		if _, ok := values[index]; !ok {
			values[index] = c.translate(args[i], lang, depth+1)
		}
	}
	return render(best.entry.in(lang), values)
}

// contains reports whether text holds the template's literal pieces, in
// order, before the expression runs.
func (t *template) contains(text string) bool {
	rest := text
	for _, p := range t.parts {
		i := strings.Index(rest, p)
		if i < 0 {
			return false
		}
		rest = rest[i+len(p):]
	}
	return true
}

// render writes a translated format with the values of its arguments.
func render(format string, values map[int]string) string {
	next := 0
	return verb.ReplaceAllStringFunc(format, func(v string) string {
		if v == "%%" {
			return "%"
		}
		index := next
		if m := verb.FindStringSubmatch(v); m[1] != "" {
			index, _ = strconv.Atoi(m[1][1 : len(m[1])-1])
			index--
		}
		next = index + 1
		return values[index]
	})
}

// Preferred is the language of the catalog an Accept-Language header
// prefers, "" for English or none of them.
func Preferred(header string) string {
	for _, part := range strings.Split(header, ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case tag == "":
			continue
		case tag == "zh-hant" || strings.HasPrefix(tag, "zh-hant-") || tag == "zh-tw" || tag == "zh-hk" || tag == "zh-mo":
			return "zh-Hant"
		case tag == "zh" || strings.HasPrefix(tag, "zh-"):
			return "zh-Hans"
		case tag == "en" || strings.HasPrefix(tag, "en-"):
			return ""
		}
	}
	return ""
}
