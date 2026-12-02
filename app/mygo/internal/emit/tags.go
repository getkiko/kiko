package emit

import (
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
// as Kiko shows them: by the exit's tag now while the shadow is in the
// document (model.ShownTag), else by the exit's tag the tag holds, so a
// closed connection, a usage record or a log line of a shadow since gone
// shows its exit too. No such tag is shown or exported as it is.
type Shadows struct {
	// names are the document's shadows' exits' tags by shadow ID.
	names map[string]string
}

// ShadowNames are doc's Shadows.
func ShadowNames(doc *model.Doc) Shadows {
	var s Shadows
	for _, o := range doc.Outbounds {
		if model.IsShadow(o) {
			if s.names == nil {
				s.names = map[string]string{}
			}
			s.names[o.ID] = model.ShownTag(doc, model.Target{Outbound: o})
		}
	}
	return s
}

// Name is the name of the shadow tagged tag; ok is false for a tag that
// is no shadow's.
func (s Shadows) Name(tag string) (string, bool) {
	id, exit, ok := model.ShadowOf(tag)
	if !ok {
		return "", false
	}
	if name := s.names[id]; name != "" {
		return name, true
	}
	return exit, true
}

// Text is tag as Kiko shows it: a shadow's by its name, any other as it
// is.
func (s Shadows) Text(tag string) string {
	if name, ok := s.Name(tag); ok {
		return name
	}
	return tag
}

// Replace names the shadows in a text (a rule, a log line), where the
// end of a tag is not known: by the exit's tag each holds.
func (s Shadows) Replace(text string) string { return model.StripShadowMarks(text) }
