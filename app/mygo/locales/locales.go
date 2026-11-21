// Package locales holds the app's messages in each language it ships: the
// catalogs en.json (the source language, which the others fall back to),
// zh-Hans.json and zh-Hant.json, and the functions mygo generate writes
// from them (catalog_gen.go). Code says a message with its function,
// locales.SettingsLanguage(), in the language the app shows.
package locales

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/i18n"
)

func init() {
	// Tests read the app in Simplified Chinese, the language its tests
	// are written in, unless they ask for another.
	if !testing.Testing() {
		return
	}
	if os.Getenv("MYGO_LOCALE") == "" {
		os.Setenv("MYGO_LOCALE", "zh-Hans")
	}
	// Package mygo tells the language; tests of packages that do not
	// link it read MYGO_LOCALE.
	if i18n.Locale() == "" {
		i18n.SetLocaleFunc(func() string { return i18n.Normalize(os.Getenv("MYGO_LOCALE")) })
	}
}

var (
	sourceOnce sync.Once
	sourceKeys map[string]string // Simplified Chinese message → key
)

// T says a message of static data, as a table of field labels keeps it in
// Simplified Chinese, in the language the app shows: the message of the
// catalogs whose Simplified Chinese is text, or text itself when none is.
// Code that says a message itself calls its function instead.
func T(text string) string {
	if text == "" {
		return ""
	}
	sourceOnce.Do(loadSourceKeys)
	key, ok := sourceKeys[escape(text)]
	if !ok {
		return text
	}
	return Catalog.Format(i18n.Locale(), key, nil)
}

// Has reports whether text is a Simplified Chinese message of the
// catalogs, which T says in other languages.
func Has(text string) bool {
	sourceOnce.Do(loadSourceKeys)
	_, ok := sourceKeys[escape(text)]
	return ok
}

func loadSourceKeys() {
	sourceKeys = map[string]string{}
	data, err := files.ReadFile("zh-Hans.json")
	if err != nil {
		return
	}
	var messages map[string]any
	if json.Unmarshal(data, &messages) != nil {
		return
	}
	for key, value := range messages {
		s, ok := value.(string)
		if !ok || strings.HasPrefix(key, "@") || strings.Contains(key, ".") {
			continue
		}
		if _, dup := sourceKeys[s]; !dup {
			sourceKeys[s] = key
		}
	}
}

// escape writes text in ICU MessageFormat as the catalogs do: two
// apostrophes stay two, and each run of braces is quoted.
func escape(s string) string {
	if !strings.ContainsAny(s, "{}'") {
		return s
	}
	s = strings.ReplaceAll(s, "''", "''''")
	return braces.ReplaceAllStringFunc(s, func(run string) string {
		if strings.HasPrefix(run, "'") {
			return "''" + run[1:] + "'"
		}
		return "'" + run + "'"
	})
}

var braces = regexp.MustCompile(`'?[{}]+`)

// Lazy returns a function that builds a value made of messages, as a
// table of column titles, in the language the app shows: once, and again
// after the language changes. A package keeps such tables in variables
// that hold the function.
func Lazy[T any](build func() T) func() T {
	var (
		mu     sync.Mutex
		locale string
		built  bool
		value  T
	)
	return func() T {
		tag := i18n.Locale()
		mu.Lock()
		defer mu.Unlock()
		if !built || tag != locale {
			value, locale, built = build(), tag, true
		}
		return value
	}
}

// Err returns an error whose message is text, a Simplified Chinese
// message of the catalogs, said in the language the app shows when it is
// read: a package's sentinel errors keep their identity for errors.Is.
func Err(text string) error { return &textError{text} }

type textError struct{ text string }

func (e *textError) Error() string { return T(e.text) }

// shipped are the languages of the catalogs.
var shipped = []string{"en", "zh-Hans", "zh-Hant"}

// Matches reports whether text is a message, as say says it, in any
// language the app ships: text another part of the app wrote down in the
// language it showed then, as the server keeps the names of rules.
func Matches(text string, say func(Messages) string) bool {
	for _, tag := range shipped {
		if text == say(In(tag)) {
			return true
		}
	}
	return false
}
