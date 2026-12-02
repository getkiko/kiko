package connections

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// tagNamer names inbounds and outbounds by their tags as the host does
// (Options.TagName): its name where it has one, the tag else. A shadow of
// an exit (emit.ShadowNames) is the exit, by its name alone.
type tagNamer struct {
	name         func(tag string) (string, bool)
	inboundTitle string
	shadows      shadowSource
}

// shadowSource names shadows by the document of store (Store.Shadows),
// by the tags alone without one.
type shadowSource struct{ store *store.Store }

// get are the Shadows now; call it on the UI thread.
func (s shadowSource) get() emit.Shadows {
	if s.store == nil {
		return emit.Shadows{}
	}
	return s.store.Shadows()
}

// of is the name of the shadow tagged tag.
func (s shadowSource) of(tag string) (string, bool) { return s.get().Name(tag) }

// replace names the shadows in a text.
func (s shadowSource) replace(text string) string { return s.get().Replace(text) }

// named is the host's name of tag, or a shadow's.
func (t tagNamer) named(tag string) (string, bool) {
	if name, ok := t.shadows.of(tag); ok {
		return name, true
	}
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
	// A text naming a shadow, as a DNS server's shadow through it.
	return t.shadows.replace(tag)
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
	if name, ok := t.shadows.of(tag); ok {
		kit.Cell(c, strings.TrimSpace(name+" "+kind), "")
		return
	}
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
	if name, ok := t.shadows.of(tag); ok {
		property(c, label, strings.Replace(plain, tag, name, 1))
		return
	}
	if name, ok := t.named(tag); ok {
		kit.NamedProperty(c, label, name, tag)
		return
	}
	property(c, label, plain)
}

// chain is an outbound chain, in the order given, with its hops named.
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
	if text == "" {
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
	text = t.shadows.replace(text)
	if t.name == nil {
		return text
	}
	return tagToken.ReplaceAllStringFunc(text, t.text)
}

// path is a connection's path with the hops named.
func (t tagNamer) path(path []hop) []hop {
	out := make([]hop, len(path))
	for i, h := range path {
		out[i] = hop{Tag: t.text(h.Tag), Role: h.Role}
	}
	return out
}

// shownConnection is c with its shadows' tags as Kiko shows them
// (Shadows): for what the page copies and exports, value by value.
func shownConnection(c api.Connection, s emit.Shadows) api.Connection {
	c.Outbound, c.FromOutbound = s.Text(c.Outbound), s.Text(c.FromOutbound)
	c.Rule, c.CoreRule = s.Text(c.Rule), s.Text(c.CoreRule)
	if len(c.ChainList) > 0 {
		chain := make([]string, len(c.ChainList))
		for i, tag := range c.ChainList {
			chain[i] = s.Text(tag)
		}
		c.ChainList = chain
	}
	return c
}

// shownDNSQuery is q with its shadows' tags as Kiko shows them, for what
// the page copies and exports, its raw record too; q itself is left as
// it is.
func shownDNSQuery(q api.DNSQuery, s emit.Shadows) api.DNSQuery {
	texts := func(values []string) []string {
		if len(values) == 0 {
			return values
		}
		out := make([]string, len(values))
		for i, v := range values {
			out[i] = s.Text(v)
		}
		return out
	}
	q.Resolver, q.Candidates, q.Policy = s.Text(q.Resolver), texts(q.Candidates), texts(q.Policy)
	if len(q.Attempts) > 0 {
		attempts := slices.Clone(q.Attempts)
		for i, a := range attempts {
			attempts[i].Resolver = s.Text(a.Resolver)
			if a.Connection != nil {
				conn := *a.Connection
				conn.Outbound = texts(conn.Outbound)
				attempts[i].Connection = &conn
			}
		}
		q.Attempts = attempts
	}
	if len(q.Raw) > 0 {
		q.Raw = shownJSON(q.Raw, s)
	}
	return q
}

// shownJSON is a JSON document with every string in it as Kiko shows it
// (Shadows.Text), decoded and encoded again; raw itself when it does not
// name a shadow or does not decode.
func shownJSON(raw json.RawMessage, s emit.Shadows) json.RawMessage {
	if !bytes.Contains(raw, []byte(model.ShadowMark)) {
		return raw
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return raw
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return s.Text(v)
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		}
		return v
	}
	out, err := json.Marshal(walk(value))
	if err != nil {
		return raw
	}
	return out
}
