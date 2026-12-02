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

// TagTaken reports whether an inbound, outbound, endpoint or DNS server
// of doc other than exceptID has tag: they share one namespace.
func TagTaken(doc *Doc, tag, exceptID string) bool { return model.TagTaken(doc, tag, exceptID) }

// VirtualOutbound is the outbound exitID of doc as it is now, dialing
// through hops (ids, the hop nearest this host first) instead of its own
// chain: ID id, tag tag, no subscription, enabled and hidden (HiddenBy),
// without the exit's bookkeeping ("__" fields). Rebuild it when the exit
// changes. Kiko's chain checks refuse it in their words: an exit that is
// gone, off, no outbound or a group, or with hops one that cannot dial
// through a chain (direct, block or DNS); a tag taken; a hop that is gone,
// disabled or may not stand where it is; a chain leading back. It is not
// added to doc.
func VirtualOutbound(doc *Doc, id, tag, exitID string, hops []string) (*Outbound, error) {
	exit := model.FindOutboundTarget(doc, exitID)
	if !exit.Valid() {
		return nil, errors.New(locales.EmitRouteTargetDeleted())
	}
	if exit.Outbound == nil || model.IsGroup(exit.Outbound.Type) || len(hops) > 0 && !model.ChainMiddleHop(exit) {
		return nil, errors.New(locales.ModelChainHopInvalid(exit.Tag()))
	}
	if !model.IsOutboundUsable(doc, exitID) {
		return nil, errors.New(locales.ModelChainHopDisabled(exit.Tag()))
	}
	if issue, ok := model.ChainError(doc, []string{exitID, id}, hops); !ok {
		return nil, errors.New(issue.Message)
	}
	if model.TagTaken(doc, tag, id) {
		return nil, errors.New(locales.ModelNameTaken(tag))
	}
	o := model.Clone(exit.Outbound)
	for k := range o.Fields {
		if strings.HasPrefix(k, "__") {
			delete(o.Fields, k)
		}
	}
	o.ID, o.Tag, o.SubID, o.Enabled = id, tag, "", true
	o.Chain = slices.Clone(hops)
	model.SetHidden(o, HiddenBy)
	return o, nil
}

// ChainEditorOptions name the ends of ChainEditor's chain: Start where
// traffic starts ("This device" when empty), End the exit (its tag when
// empty). OutboundID is the virtual outbound the chain is of, when made,
// which the chain may not lead back to.
type ChainEditorOptions struct {
	Start, End string
	OutboundID string
}

// ChainEditor edits *hops, the chain a virtual outbound of the exit
// exitID dials through (VirtualOutbound), as Kiko's chain editor: shown
// outbound first, "End → + Add → the last hop … the first → Start",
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
	return forms.ChainEditorWith(c, key, doc, hops, owners, forms.ChainOptions{Start: o.Start, End: end})
}
