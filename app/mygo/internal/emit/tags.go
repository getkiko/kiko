package emit

import (
	"slices"
	"strconv"
	"strings"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Tags are the tags Emit gives a document's enabled entities, by entity
// ID: empty tags fall back to the type ("<type>-in" for inbounds), tags
// are trimmed and duplicates are renamed "tag 2", "tag 3", ….
type Tags struct {
	// Outbounds holds outbounds and endpoints, which share one namespace.
	Outbounds map[string]string
	// Inbounds holds inbounds.
	Inbounds map[string]string
}

// EmittedTags returns the tags Emit gives doc's enabled outbounds,
// endpoints and inbounds, with exactly the naming Emit uses.
func EmittedTags(doc *model.Doc) Tags {
	out, _ := outboundTags(enabledOutbounds(doc), enabledEndpoints(doc))
	in, _ := inboundTags(enabledInbounds(doc))
	return Tags{Outbounds: out, Inbounds: in}
}

// enabledOutbounds are the enabled outbounds of enabled subscriptions (or
// none), in emitted order.
func enabledOutbounds(doc *model.Doc) []*model.Outbound {
	enabledSubscriptions := map[string]bool{}
	for _, s := range doc.Subscriptions {
		if s.Enabled {
			enabledSubscriptions[s.ID] = true
		}
	}
	var out []*model.Outbound
	for _, o := range model.OrderedOutbounds(doc) {
		if o.Enabled && (o.SubID == "" || enabledSubscriptions[o.SubID]) {
			out = append(out, o)
		}
	}
	return out
}

func enabledEndpoints(doc *model.Doc) []*model.Endpoint {
	var out []*model.Endpoint
	for _, ep := range doc.Endpoints {
		if ep.Enabled {
			out = append(out, ep)
		}
	}
	return out
}

func enabledInbounds(doc *model.Doc) []*model.Inbound {
	var out []*model.Inbound
	for _, in := range doc.Inbounds {
		if in.Enabled {
			out = append(out, in)
		}
	}
	return out
}

// tagNamer hands out unique tags in claim order.
type tagNamer struct {
	used orderedSet
}

// claim returns the unique tag of want (trimmed, or fallback when empty)
// and whether it had to be renamed.
func (n *tagNamer) claim(want, fallback string) (string, bool) {
	t := strings.TrimSpace(want)
	if t == "" {
		t = fallback
	}
	renamed := false
	if n.used.has(t) {
		i := 2
		for n.used.has(t + " " + strconv.Itoa(i)) {
			i++
		}
		t = t + " " + strconv.Itoa(i)
		renamed = true
	}
	n.used.add(t)
	return t, renamed
}

// outboundTags names outbounds, then endpoints, in one namespace. renamed
// lists the tags that were renamed, in claim order; a shadow, tagged by
// its ID and its exit (model.ShadowTag) once the others are named, is
// never one.
func outboundTags(outbounds []*model.Outbound, endpoints []*model.Endpoint) (tags map[string]string, renamed []string) {
	tags = map[string]string{}
	var n tagNamer
	var shadows []*model.Outbound
	for _, o := range outbounds {
		if model.IsShadow(o) {
			shadows = append(shadows, o)
			continue
		}
		t, r := n.claim(o.Tag, o.Type)
		if r {
			renamed = append(renamed, t)
		}
		tags[o.ID] = t
	}
	for _, ep := range endpoints {
		t, r := n.claim(ep.Tag, ep.Type)
		if r {
			renamed = append(renamed, t)
		}
		tags[ep.ID] = t
	}
	for _, o := range shadows {
		exit := tags[model.VirtualOf(o)]
		if exit == "" {
			exit = strings.TrimSpace(o.Tag)
		}
		tags[o.ID], _ = n.claim(model.ShadowTag(o.ID, exit), o.Type)
	}
	return tags, renamed
}

// inboundTags names inbounds; renamed lists the renamed tags in order.
func inboundTags(inbounds []*model.Inbound) (tags map[string]string, renamed []string) {
	tags = map[string]string{}
	var n tagNamer
	for _, ib := range inbounds {
		t, r := n.claim(ib.Tag, ib.Type+"-in")
		if r {
			renamed = append(renamed, t)
		}
		tags[ib.ID] = t
	}
	return tags, renamed
}

// Shadows name the tags the configuration gives shadows (model.ShadowTag)
// as Kiko shows them: a shadow's tag as the document would emit it now
// by the exit's tag now (model.ShownTag); any other, a shadow's since
// gone or one made before it changed exits, by the exit's tag it holds,
// so the records of a connection keep the exit it took. No such tag is
// shown or exported as it is.
type Shadows struct {
	// names are the shown names of the document's shadows, by the tag
	// the document gives them now; tags are those tags, the longest
	// first, as one may start another.
	names map[string]string
	tags  []string
}

// ShadowNames are doc's Shadows.
func ShadowNames(doc *model.Doc) Shadows {
	var s Shadows
	tags := EmittedTags(doc).Outbounds
	for _, o := range doc.Outbounds {
		if tag := tags[o.ID]; tag != "" && model.IsShadow(o) {
			if s.names == nil {
				s.names = map[string]string{}
			}
			s.names[tag] = model.ShownTag(doc, model.Target{Outbound: o})
			s.tags = append(s.tags, tag)
		}
	}
	slices.SortFunc(s.tags, func(a, b string) int { return len(b) - len(a) })
	return s
}

// Name is the name of the shadow tagged tag; ok is false for a tag that
// is no shadow's.
func (s Shadows) Name(tag string) (string, bool) {
	if name, ok := s.names[tag]; ok {
		return name, true
	}
	if _, exit, ok := model.ShadowOf(tag); ok {
		return exit, true
	}
	return "", false
}

// Text is a tag, or a text naming tags (a rule, a log line, a DNS
// server's shadow "shadow dns · <tag>"), as Kiko shows it.
func (s Shadows) Text(text string) string {
	if name, ok := s.Name(text); ok {
		return name
	}
	return s.Replace(text)
}

// Replace names the shadows in a text: the document's by their names,
// the others by the exit's tag each holds.
func (s Shadows) Replace(text string) string {
	if !strings.Contains(text, model.ShadowMark) {
		return text
	}
	for _, tag := range s.tags {
		if name := s.names[tag]; name != "" {
			text = strings.ReplaceAll(text, tag, name)
		}
	}
	return model.StripShadowMarks(text)
}
