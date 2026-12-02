package components

import (
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// HiddenBy is the app VirtualOutbound hides its outbounds for
// (model.FieldHidden).
const HiddenBy = "kikospace"

// IsHidden reports whether o is an outbound an app keeps for itself:
// Kiko offers it nowhere, emits it after every other and shows it by its
// tag where it is chosen.
func IsHidden(o *Outbound) bool { return model.IsHidden(o) }

// SetHidden hides o for app, or shows it again for "".
func SetHidden(o *Outbound, app string) { model.SetHidden(o, app) }

// VirtualOutbound is a shadow of the outbound exitID of doc as it is
// now, dialing through hops (ids, the hop nearest this host first)
// instead of its own chain: ID id, no subscription, enabled and hidden
// (HiddenBy), without the exit's bookkeeping ("__" fields), recording the
// exit (VirtualOf). It has the exit's name: Kiko shows it by the exit's
// tag now wherever it shows it, its tag repeats no other's in Kiko's
// checks and the configuration gives it a tag of its own; several may
// shadow one exit. Rebuild it when the exit changes. Kiko's chain checks
// refuse it in their words: an exit that is gone, off, hidden, no
// outbound or a group, or with hops one that cannot dial through a chain
// (TakesChain); a hop that is gone, disabled or may not stand where it
// is; a chain leading back. It is not added to doc.
func VirtualOutbound(doc *Doc, id, exitID string, hops []string) (*Outbound, error) {
	exit, problem := exitOf(doc, exitID, len(hops) > 0)
	if problem != "" {
		return nil, errors.New(problem)
	}
	if issue, ok := model.ChainError(doc, []string{exitID, id}, hops); !ok {
		return nil, errors.New(issue.Message)
	}
	o := model.Clone(exit)
	for k := range o.Fields {
		if strings.HasPrefix(k, "__") {
			delete(o.Fields, k)
		}
	}
	o.ID, o.SubID, o.Enabled = id, "", true
	o.Chain = slices.Clone(hops)
	model.SetHidden(o, HiddenBy)
	o.Fields[model.FieldVirtualOf] = exitID
	return o, nil
}

// TakesChain reports whether outbound id of doc can be the exit of a
// VirtualOutbound with hops: an enabled outbound, not hidden, that dials
// through a chain (a node; no group, direct, block, DNS or endpoint).
func TakesChain(doc *Doc, id string) bool {
	_, problem := exitOf(doc, id, true)
	return problem == ""
}

// exitOf is the outbound exitID of doc as an exit of VirtualOutbound,
// with hops when chained, or why it cannot be one, in Kiko's words.
func exitOf(doc *Doc, exitID string, chained bool) (*Outbound, string) {
	exit := model.FindOutboundTarget(doc, exitID)
	switch {
	case !exit.Valid():
		return nil, locales.EmitRouteTargetDeleted()
	case exit.Outbound == nil || model.IsGroup(exit.Outbound.Type) || model.IsHidden(exit.Outbound) ||
		chained && !model.ChainMiddleHop(exit):
		return nil, locales.ModelChainHopInvalid(exit.Tag())
	case !model.IsOutboundUsable(doc, exitID):
		return nil, locales.ModelChainHopDisabled(exit.Tag())
	}
	return exit.Outbound, ""
}

// ShadowTag is the tag the configuration gives the shadow id of the exit
// tagged exit (as the exit's tag is emitted): the running core names it
// so; Kiko shows it by the exit's tag alone.
func ShadowTag(id, exit string) string { return model.ShadowTag(id, exit) }

// ShadowOf reads a shadow's tag in the configuration: its ID and its
// exit's tag; ok is false for any other tag.
func ShadowOf(tag string) (id, exit string, ok bool) { return model.ShadowOf(tag) }

// VirtualOf is the ID of the exit o is a shadow of (VirtualOutbound), ""
// for none.
func VirtualOf(o *Outbound) string { return model.VirtualOf(o) }

// ChainEditorOptions name the ends of ChainEditor's chain: Start where
// traffic starts ("This device" when empty), End the exit (its tag when
// empty). OutboundID is the virtual outbound the chain is of, when made,
// which the chain may not lead back to.
type ChainEditorOptions struct {
	Start, End string
	OutboundID string
	// NoTitle leaves out the editor's "Proxy chain" title, under a label
	// of the host's that names the chain already.
	NoTitle bool
}

// ChainEditor edits *hops, the chain a virtual outbound of the exit
// exitID dials through (VirtualOutbound), as Kiko's chain editor: shown
// in traffic order, "Start → the first hop … the last → + Add → End",
// offering what may stand next to each, a hop at fault marked with its
// problem below. It reports whether the chain changed.
func ChainEditor(c *ui.Context, key any, doc *Doc, exitID string, hops *[]string, o ChainEditorOptions) bool {
	theme := c.Theme()
	kit.Apply(c)
	defer c.SetTheme(theme)
	owners := []string{exitID}
	if o.OutboundID != "" {
		owners = append(owners, o.OutboundID)
	}
	end := o.End
	if end == "" {
		end = model.FindOutboundTarget(doc, exitID).Tag()
	}
	return forms.ChainEditorWith(c, key, doc, hops, owners, forms.ChainOptions{Start: o.Start, End: end, NoTitle: o.NoTitle})
}
