package connections

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// tagNamer names inbounds and outbounds by their tags as the host does
// (Options.TagName): its name where it has one, the tag else.
type tagNamer struct {
	name         func(tag string) (string, bool)
	inboundTitle string
}

// named is the host's name of tag.
func (t tagNamer) named(tag string) (string, bool) {
	if t.name == nil || tag == "" {
		return "", false
	}
	name, ok := t.name(tag)
	return name, ok && name != ""
}

// text is tag's name, or tag itself.
func (t tagNamer) text(tag string) string {
	if name, ok := t.named(tag); ok {
		return name
	}
	return tag
}

// inbound is the title of inbounds: the column, the filter, the property.
func (t tagNamer) inbound() string {
	if t.inboundTitle != "" {
		return t.inboundTitle
	}
	return locales.CommonInbound()
}

// facetLabel is a filter facet's title.
func (m *connMonitor) facetLabel(f facet) string {
	if f == facetInbound {
		return m.tags.inbound()
	}
	return facetLabels()[f]
}

// columnLabel is a column's title.
func (m *connMonitor) columnLabel(col Column) string {
	if col == colInbound {
		return m.tags.inbound()
	}
	return columnLabels()[col]
}

// cell is a list cell of tag: its name, with the tag as the hint.
func (t tagNamer) cell(c *ui.Context, tag, kind string) {
	name, ok := t.named(tag)
	if !ok {
		kit.Cell(c, firstNonEmpty(strings.TrimSpace(tag+" "+kind), "—"), "")
		return
	}
	kit.Hint(c, kit.Cell(c, name, ""), strings.TrimSpace(tag+" "+kind))
}

// property is an inspector row of tag: its name with the tag, or plain,
// the row as the page shows a tag without a name.
func (t tagNamer) property(c *ui.Context, label, tag, plain string) {
	if name, ok := t.named(tag); ok {
		kit.NamedProperty(c, label, name, tag)
		return
	}
	property(c, label, plain)
}

// chain is an outbound chain with its hops named.
func (t tagNamer) chain(tags []string) string {
	named := make([]string, len(tags))
	for i, tag := range tags {
		named[i] = t.text(tag)
	}
	return strings.Join(named, " → ")
}

// tagToken is a word of a rule's text a tag may be.
var tagToken = regexp.MustCompile(`[^\s\[\],=()]+`)

// search is what a filter option of value is found by: its shown text
// and value, value alone when nothing is named.
func search(shown, value string) string {
	if shown == value {
		return value
	}
	return shown + " " + value
}

// joined is a text of tags joined by seps (chains, candidates), each
// named.
func (t tagNamer) joined(text string, seps ...string) string {
	if t.name == nil || text == "" {
		return text
	}
	if len(seps) == 0 {
		return t.text(text)
	}
	parts := strings.Split(text, seps[0])
	for i, part := range parts {
		parts[i] = t.joined(part, seps[1:]...)
	}
	return strings.Join(parts, seps[0])
}

// rule is a rule's text with the tags it names named.
func (t tagNamer) rule(text string) string {
	if t.name == nil {
		return text
	}
	return tagToken.ReplaceAllStringFunc(text, t.text)
}

// path is a connection's path with the hops named.
func (t tagNamer) path(path []hop) []hop {
	if t.name == nil {
		return path
	}
	out := make([]hop, len(path))
	for i, h := range path {
		out[i] = hop{Tag: t.text(h.Tag), Role: h.Role}
	}
	return out
}
