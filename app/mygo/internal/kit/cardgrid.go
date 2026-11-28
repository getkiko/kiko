package kit

import (
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// The Components page's cards and their grids, shared by its sections
// and by package proxyui, which shows the same cards in other apps.

// CardHeight is the least height of the outbound and group cards: a
// title and a line of detail.
const CardHeight = 72

// ReorderGrid lays out the cards of ids in columns columns (HeroColumns
// when 0), their cells stretched to the same height in each row, and
// lets a card be dragged onto another: move(id, target) then reorders
// them (SortableList). The drag carries the card's id, so a list that
// changed during the drag moves the card that was dragged. tail, when
// set, builds the grid's last cell after the cards, as an AddCard,
// outside the reordering.
func ReorderGrid(c *ui.Context, key string, columns int, ids []string, move func(id, target string), card func(i int), tail func()) ui.Element {
	k := T(c)
	if columns <= 0 {
		columns = HeroColumns(c)
	}
	return ui.Grid(c.Key(key)).Columns(columns).Gap(12).FillWidth().Shrink(0).Children(func() {
		for i, id := range ids {
			// A one-column grid lets the card fill the cell.
			cell := ui.Grid(c.Key(id)).Columns(1).MinWidth(0).Radius(HeroRadius + 2).Drag(cardDrag{key, id})
			if cell.Dragging() {
				cell.Opacity(0.45)
			}
			if v, over := ui.DragOver[cardDrag](cell); over && v.grid == key && v.id != id {
				cell.Border(2, k.Accent.Alpha(0.55))
			}
			if v, ok := ui.Drop[cardDrag](cell); ok && v.grid == key && v.id != id && move != nil {
				move(v.id, id)
			}
			cell.Children(func() { card(i) })
		}
		if tail != nil {
			tail()
		}
	})
}

// cardDrag is a card dragged within a ReorderGrid.
type cardDrag struct {
	grid string
	id   string
}

// CardConfirm is a confirmation started from a card's more menu, shown
// at that card's more button (HeroCard's result) as last built.
type CardConfirm struct {
	State ConfirmState
	// ID is the card's, "" before a confirmation starts; Action is what
	// it confirms, for a card offering several.
	ID, Action string
	// at and title are the card's more button and title as last built.
	at    ui.Element
	title string
}

// Start opens the confirmation of action for the card id.
func (p *CardConfirm) Start(id, action string) {
	p.ID, p.Action, p.State = id, action, ConfirmState{Open: true}
}

// Showing tells that the card id's confirmation is open, which keeps
// its more button shown (HeroCardOptions.KeepMore).
func (p *CardConfirm) Showing(id string) bool { return p.ID == id && p.State.Open }

// Track records the more button and title of the card id as it is
// built.
func (p *CardConfirm) Track(id, title string, more ui.Element) {
	if p.ID == id {
		p.at, p.title = more, title
	}
}

// Anchor is the more button to show the confirmation at in this pass
// and the card's title; ok is false before one starts or when its card
// was not built.
func (p *CardConfirm) Anchor() (at ui.Element, title string, ok bool) {
	return p.at, p.title, p.ID != "" && p.at.Valid()
}

// HeroLink is a link on a hero card's bottom line, as "Switch": text in
// the accent color, underlined while hovered, label naming the button;
// it takes the click from the card around it. Busy, the work it started
// under way, it takes no clicks and shows the turning spinner before its
// text in Label3. Read Clicked on it.
func HeroLink(c *ui.Context, text, label string, busy bool) ui.Element {
	k := T(c)
	if busy {
		var cover ui.Element
		ui.Row(c).Height(19).PaddingX(3).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
			SpinnerIn(c, 12, k.Label2)
			ui.Text(c, text).FontSize(FontTable).TextColor(k.Label3).SingleLine()
			cover = BusyCover(c, label)
		})
		return cover
	}
	b := ui.ButtonBase(c).Height(19).PaddingX(3).Radius(5).AlignItems(ui.Center).Shrink(0).Label(label)
	if b.Pressed() {
		b.Opacity(0.6)
	}
	b.Children(func() {
		t := ui.Text(c, text).FontSize(FontTable).TextColor(k.Accent).SingleLine()
		if b.Hovered() {
			t.Underline()
		}
	})
	return b
}

// InvalidBadge is the "Needs fix" chip of a card needing a fix.
func InvalidBadge(c *ui.Context) { Badge(c, locales.CommonNeedsFix(), DangerTone) }

// CardDetail is a line of detail under a card's title, in Label2, Label3
// while the card is muted.
func CardDetail(c *ui.Context, muted bool, text string) ui.Element {
	k := T(c)
	color := k.Label2
	if muted {
		color = k.Label3
	}
	return ui.Text(c, text).FontSize(FontTable).TextColor(color).FontFeatures("tnum").SingleLine().
		Ellipsis("…").Shrink(1).MinWidth(0)
}

// CardMono is CardDetail for an address.
func CardMono(c *ui.Context, muted bool, text string) ui.Element {
	return CardDetail(c, muted, text).Font(MonoFont)
}

// CardTitle is the title of an outbound or group card: lead (its flag or
// initial), the name and "Needs fix" when invalid.
func CardTitle(c *ui.Context, lead func(), name string, invalid bool) {
	lead()
	HeroName(c, name)
	if invalid {
		InvalidBadge(c)
	}
}

// TypeLabel is the display name of an inbound, outbound or endpoint
// type, in the language the app shows; the type itself without one.
func TypeLabel(t string) string {
	if label := locales.T(schema.TypeLabel[t]); label != "" {
		return label
	}
	return t
}

// PickerItem is a choice of a TypePicker.
type PickerItem struct {
	ID, Label, Search string
	Icon              Symbol
}

// PickerGroup is a titled group of a TypePicker.
type PickerGroup struct {
	Label string
	Items []PickerItem
}

// TypePicker is the searchable popover of an add button
// (AnchoredActionPopover) at anchor, menu's At: a search field over
// grouped choices. It returns the id chosen this frame and closes, or "".
func TypePicker(c *ui.Context, anchor ui.Element, menu *MenuAnchor, placeholder string, width float32, groups []PickerGroup) string {
	k := T(c)
	query := &menu.Query
	chosen := ""
	ui.PopoverBase(c, anchor, &menu.Open, func(panel ui.Element) {
		_, h := c.Size()
		Popup(c, panel).Margin(6, 0, 0, 0).Width(width).MaxHeight(min(h*2/3+48, PopoverRoom(c, anchor, 6))).
			Padding(6).Gap(6).Radius(16).Label(placeholder)
		panel.AttachTo(anchor, ui.AnchorBottomEnd, ui.AnchorTopEnd)
		Search(c, "picker-search", query, SearchOptions{Placeholder: placeholder}).AutoFocus()
		q := strings.ToLower(strings.TrimSpace(*query))
		any := false
		ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).Gap(1).Children(func() {
			for _, g := range groups {
				var items []PickerItem
				for _, it := range g.Items {
					if q == "" || strings.Contains(strings.ToLower(g.Label+" "+it.Label+" "+it.Search), q) {
						items = append(items, it)
					}
				}
				if len(items) == 0 {
					continue
				}
				any = true
				ui.Text(c.Key("group-"+g.Label), g.Label).FontSize(FontCaption).FontWeight(600).TextColor(k.Label3).
					Padding(6, 10, 2)
				for _, it := range items {
					if MenuItem(c.Key(g.Label+"/"+it.ID), it.Icon, it.Label, false).Clicked() {
						chosen = it.ID
					}
				}
			}
			if !any {
				ui.Text(c, locales.CommonNoMatches()).FontSize(FontBody).TextColor(k.Label3).Padding(18, 12).TextAlign(ui.Center).FillWidth()
			}
		})
	})
	if chosen != "" {
		menu.Open = false
	}
	return chosen
}
