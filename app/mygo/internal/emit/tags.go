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

// ShadowTagPrefix starts the tag Emit gives a shadow of an exit
// (model.IsShadow), which has no name of its own: "shadow " and the
// exit's tag, numbered when several shadow it ("shadow 香港 01 2").
const ShadowTagPrefix = "shadow "

// outboundTags names outbounds, then endpoints, in one namespace. renamed
// lists the tags that were renamed, in claim order; a shadow, named after
// its exit (ShadowTagPrefix) once the others are named, is never one.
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
		tags[o.ID], _ = n.claim(ShadowTagPrefix+exit, o.Type)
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

// Shadows are the tags Emit gives a document's shadows (model.IsShadow),
// each with the name it shows by: its exit's tag now (model.ShownTag).
// No such tag is shown or exported as it is: pages name it, alone or in
// a text (a rule, a log line), with Name and Replace.
type Shadows struct {
	names map[string]string
	// tags are the shadows' tags, the longest first: one may start
	// another ("shadow a", "shadow a 2").
	tags []string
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

// Len is how many shadows there are.
func (s Shadows) Len() int { return len(s.names) }

// Name is the name of the shadow tagged tag.
func (s Shadows) Name(tag string) (string, bool) {
	name, ok := s.names[tag]
	return name, ok && name != ""
}

// Replace names the shadows in text.
func (s Shadows) Replace(text string) string {
	if len(s.tags) == 0 || !strings.Contains(text, ShadowTagPrefix) {
		return text
	}
	for _, tag := range s.tags {
		text = strings.ReplaceAll(text, tag, s.names[tag])
	}
	return text
}
