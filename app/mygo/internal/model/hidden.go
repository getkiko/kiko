package model

import (
	"regexp"
	"strings"
)

// FieldHidden marks an outbound an app keeps for itself, as Kiko Space a
// virtual machine's chain: its value is the app ("kikospace"). A hidden
// outbound is emitted as any other, after all the others so that it is
// never the core's default, but Kiko offers it nowhere: not in the
// outbounds list, the pickers of an outbound or a group's members, nor
// to filters and regions. Where it is chosen already, it shows by its
// tag.
const FieldHidden = "__hidden"

// FieldVirtualOf is the ID of the outbound a virtual outbound is a
// shadow of: its exit. A shadow is the exit dialing through hops of an
// app's own; Kiko shows it by the exit's name now, wherever it shows it.
const FieldVirtualOf = "__virtual_of"

// VirtualOf is the ID of the exit o is a shadow of (FieldVirtualOf), ""
// for none.
func VirtualOf(o *Outbound) string {
	if o == nil {
		return ""
	}
	id, _ := o.Fields[FieldVirtualOf].(string)
	return id
}

// IsShadow reports whether o is a hidden shadow of an exit: it has no
// name of its own, so the document's tags may repeat its tag.
func IsShadow(o *Outbound) bool { return IsHidden(o) && VirtualOf(o) != "" }

// ShownTag is the name t shows by: a shadow's exit's tag now (its own
// when the exit is gone), any other target's tag.
func ShownTag(doc *Doc, t Target) string {
	if IsShadow(t.Outbound) {
		if exit := FindOutboundTarget(doc, VirtualOf(t.Outbound)); exit.Valid() && !IsShadow(exit.Outbound) {
			return exit.Tag()
		}
	}
	return t.Tag()
}

// IsHidden reports whether o is hidden (FieldHidden).
func IsHidden(o *Outbound) bool {
	if o == nil {
		return false
	}
	app, _ := o.Fields[FieldHidden].(string)
	return app != ""
}

// SetHidden hides o for app, or shows it again for "".
func SetHidden(o *Outbound, app string) {
	if app == "" {
		delete(o.Fields, FieldHidden)
		return
	}
	if o.Fields == nil {
		o.Fields = Fields{}
	}
	o.Fields[FieldHidden] = app
}

// Hidden reports whether t is a hidden outbound (FieldHidden).
func (t Target) Hidden() bool { return IsHidden(t.Outbound) }

// ShadowMark starts the tag the configuration gives a shadow: the mark,
// the shadow's ID, a space and its exit's tag when the configuration was
// made ("⇢out_1a2b 香港 01"). No tag of the user's may start with it
// (TagValidationError), so a tag tells by itself whether it is a
// shadow's and which exit it stands for, after the shadow is gone too.
const ShadowMark = "⇢"

// shadowMarks finds the mark and ID of shadows' tags in a text.
var shadowMarks = regexp.MustCompile(ShadowMark + `[^\s` + ShadowMark + `]+ `)

// ShadowTag is the tag of the shadow id of the exit tagged exit.
func ShadowTag(id, exit string) string { return ShadowMark + id + " " + exit }

// ShadowOf reads a shadow's tag: its ID and its exit's tag; ok is false
// for any other tag.
func ShadowOf(tag string) (id, exit string, ok bool) {
	loc := shadowMarks.FindStringIndex(tag)
	if loc == nil || loc[0] != 0 {
		return "", tag, false
	}
	return tag[len(ShadowMark) : loc[1]-1], tag[loc[1]:], true
}

// StripShadowMarks is text with each shadow's tag in it shown as its
// exit's tag: the marks and IDs left out.
func StripShadowMarks(text string) string {
	if !strings.Contains(text, ShadowMark) {
		return text
	}
	return shadowMarks.ReplaceAllString(text, "")
}

// UserTag is a name given from outside (a subscription's node, an import,
// a region) as a tag of the user's: without the shadow mark, which only
// the configuration's shadows' tags hold (ShadowMark).
func UserTag(name string) string { return strings.ReplaceAll(name, ShadowMark, "") }
