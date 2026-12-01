// Package httprules names what the HTTP rewrite rules and scripts of a
// document did to a request, for the pages that show requests
// (Connections) as for the Rewrites workspace that edits them.
package httprules

import (
	"regexp"
	"strconv"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// URLPattern is the pattern matching url alone.
func URLPattern(url string) string { return "^" + regexp.QuoteMeta(url) + "$" }

// rulesOf returns the rewrite rules of doc, nil without any.
func rulesOf(doc *model.Doc) *model.HTTPRewrites {
	if doc == nil || doc.HTTPTools == nil {
		return nil
	}
	return doc.HTTPTools.Rewrites
}

// RuleName resolves the name of a rule by id from the document, the id
// itself when the rule is gone or has no name, a pattern standing for it
// when it has no name.
func RuleName(doc *model.Doc, id string) string {
	r := rulesOf(doc)
	if r == nil || id == "" {
		return id
	}
	for _, u := range r.URL {
		if u.ID == id {
			return firstText(u.Name, u.Pattern, id)
		}
	}
	for _, h := range r.Headers {
		if h.ID == id {
			return firstText(h.Name, h.Pattern, id)
		}
	}
	for _, m := range r.MapLocal {
		if m.ID == id {
			return firstText(m.Name, m.Pattern, id)
		}
	}
	for _, b := range r.Body {
		if b.ID == id {
			return firstText(b.Name, b.Pattern, id)
		}
	}
	return id
}

func firstText(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}
	return ""
}

// URLActionLabel is a URL rewrite action's name.
func URLActionLabel(action string) string {
	switch action {
	case model.URLActionReject:
		return locales.CommonReject()
	case model.URLActionReject200:
		return locales.RewritesReturn200Empty()
	case model.URLActionRejectImg:
		return locales.RewritesReturnTransparent()
	case model.URLActionTinyGIF:
		return locales.RewritesReturnGif()
	case model.URLActionRejectDict:
		return locales.RewritesReturnEmptyObject()
	case model.URLActionRejectArray:
		return locales.RewritesReturnEmptyArray()
	case model.URLActionFound:
		return locales.RewritesRedirect302()
	case model.URLActionTemporary:
		return locales.RewritesRedirect307()
	case model.URLActionHeader:
		return locales.RewritesRewriteHost()
	}
	return action
}

// HeaderActionLabel is a header operation's name.
func HeaderActionLabel(action string) string {
	switch action {
	case model.HeaderActionAdd:
		return locales.CommonAdd()
	case model.HeaderActionDelete:
		return locales.CommonDelete()
	case model.HeaderActionReplace:
		return locales.RewritesReplace()
	case model.HeaderActionReplaceRegex:
		return locales.RewritesRegexReplace()
	}
	return action
}

// BodyActionLabel is a body edit's name.
func BodyActionLabel(action string) string {
	switch action {
	case model.BodyActionReplaceRegex:
		return locales.RewritesRegexReplace()
	case model.BodyActionJSONSet:
		return locales.RewritesJsonSet()
	case model.BodyActionJSONDelete:
		return locales.RewritesJsonDelete()
	case model.BodyActionJSONAppend:
		return locales.RewritesJsonAppend()
	}
	return action
}

// ScriptActionLabel names what a script run did.
func ScriptActionLabel(action string) string {
	switch action {
	case api.ScriptActionModify:
		return locales.ScriptsResultModified()
	case api.ScriptActionRespond:
		return locales.ScriptsResultResponded()
	case api.ScriptActionAbort:
		return locales.ScriptsResultAborted()
	case api.ScriptActionNone:
		return locales.ScriptsResultUnmodified()
	case api.ScriptActionError:
		return locales.ScriptsResultError()
	case api.ScriptActionTimeout:
		return locales.ScriptsResultTimeout()
	case api.ScriptActionLimit:
		return locales.ScriptsResultResourceLimit()
	case api.ScriptActionPaused:
		return locales.CommonPaused()
	case api.ScriptActionSkipped:
		return locales.CommonNotRunning()
	}
	return action
}

// Duration formats a run time given in microseconds.
func Duration(us int64) string {
	if us < 1000 {
		return strconv.FormatInt(us, 10) + " µs"
	}
	if us < 1_000_000 {
		return strconv.FormatFloat(float64(us)/1000, 'f', 1, 64) + " ms"
	}
	return strconv.FormatFloat(float64(us)/1_000_000, 'f', 2, 64) + " s"
}

// SkipLabel names why a script or body rule left a message alone.
func SkipLabel(reason string) string {
	switch reason {
	case "stream":
		return locales.ScriptsStreaming()
	case "size":
		return locales.ScriptsBufferExceeded()
	case "timeout":
		return locales.ScriptsBufferTimeout()
	case "encoding":
		return locales.ScriptsUnsupportedEncoding()
	case "decode":
		return locales.ScriptsDecodeFailed()
	case "decoded-size":
		return locales.ScriptsTooLargeDecoded()
	case "busy":
		return locales.ScriptsBufferBusy()
	case "":
		return locales.CommonSkipped()
	}
	return reason
}

// FindScript returns the script of doc whose effective tag is tag.
func FindScript(doc *model.Doc, tag string) *model.HTTPScript {
	if tag == "" || doc == nil || doc.HTTPTools == nil {
		return nil
	}
	for _, s := range doc.HTTPTools.Scripts {
		if s != nil && s.EffectiveTag() == tag {
			return s
		}
	}
	return nil
}
