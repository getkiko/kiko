package kit

import "github.com/egoist/mygo/ui"

// AttachPopover places panel, the root of a PopoverBase, below anchor or,
// where there is no room below, above it, gap DIPs apart: its self point
// on the anchor's at point, as AttachTo (the at and self of a popover
// below its anchor, as ui.AnchorBottomEnd and ui.AnchorTopEnd). MyGo
// flips such a popover to the other side but does not move it along that
// side, so its height is held to the room the window leaves on the larger
// side (PopoverRoom) and, when positive, to limit: it then lies whole in
// the window, its content scrolling in a ui.Scroll or a PopoverBody.
// Across, MyGo keeps it in the window.
func AttachPopover(c *ui.Context, panel, anchor ui.Element, at, self ui.Anchor, gap, limit float32) ui.Element {
	room := PopoverRoom(c, anchor, gap)
	if limit > 0 {
		room = min(room, limit)
	}
	return panel.AttachTo(anchor, at, self).Margin(gap, 0, 0, 0).MaxHeight(room)
}

// PopoverBody is the content of a popover AttachPopover places, gap DIPs
// apart: a column that scrolls when the popover is held shorter than it.
func PopoverBody(c *ui.Context, gap float32, fn func()) ui.Element {
	return ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).Gap(gap).Children(fn)
}

// popoverBase is ui.PopoverBase, counted while open (PopoversShown). Every
// popover of the kit opens through it.
//
// Of two popovers on one anchor the one built first in the pass keeps it,
// whichever opened first.
//
// MyGo keys a popover's panel by its anchor, so two popovers open on one
// anchor in the same pass (a card's more menu and the confirmation its item
// opens, built after it in the pass whose click closes the menu) would
// share one identity. The second waits a pass: by then the first has
// closed, as a menu does when its item runs. If it still finds the anchor
// taken a pass later (a press on the anchor opening a menu over an open
// confirmation), it closes instead of showing twice.
func popoverBase(c *ui.Context, anchor ui.Element, open *bool, fn func(panel ui.Element)) ui.Element {
	return slottedPopover(c, anchor, open, true, fn)
}

// PopoverBase is ui.PopoverBase for the popovers outside the kit: it shares
// the anchor's one slot with the kit's, as popoverBase does, so a popover
// of either kind on an anchor waits for the other. It is not counted
// (PopoversShown).
func PopoverBase(c *ui.Context, anchor ui.Element, open *bool, fn func(panel ui.Element)) ui.Element {
	return slottedPopover(c, anchor, open, false, fn)
}

// slottedPopover is ui.PopoverBase holding its anchor's slot, counted when
// count is set.
func slottedPopover(c *ui.Context, anchor ui.Element, open *bool, count bool, fn func(panel ui.Element)) ui.Element {
	if !*open {
		return ui.PopoverBase(c, anchor, open, fn)
	}
	slot := ui.Local(anchor, popoverSlotKey{}, func() popoverSlot { return popoverSlot{} })
	if slot != nil && slot.panel.Valid() && slot.open != open {
		// slot.panel is of this pass: an element handle expires with its pass.
		if slot.waiting == open {
			slot.waiting, *open = nil, false
		} else {
			slot.waiting = open
			c.Invalidate()
		}
		return ui.Element{}
	}
	if count {
		popoversShown++
	}
	panel := ui.PopoverBase(c, anchor, open, fn)
	if slot != nil {
		slot.panel, slot.open = panel, open
		if slot.waiting == open {
			slot.waiting = nil
		}
	}
	return panel
}

// popoverSlotKey keys the popover an anchor shows, in the anchor's state.
type popoverSlotKey struct{}

// popoverSlot is the popover an anchor shows: its panel, valid in the pass
// that built it, and the open flag it shows for. waiting is the flag of
// another popover held back for the anchor.
type popoverSlot struct {
	panel   ui.Element
	open    *bool
	waiting *bool
}

// popoversShown counts the popovers built open, as dialogsShown counts the
// dialogs. Views build on the UI thread only.
var popoversShown int

// PopoversShown is how many of the kit's popovers have been built open so
// far: one that grew between two frames' builds of a view had a popover of
// the kit open in that time. A press outside such a popover closes it and
// goes on to what is under the pointer (ui.PopoverBase); a host's own
// dialog under the popover keeps that press from closing it too.
func PopoversShown() int { return popoversShown }
