package subscriptions

import (
	"slices"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Document operations of the workspace, the inbounds' part (the
// subscriptions' and outbounds' are proxyui's and model's). Each changes
// the copy that Store.Update hands it.

// reorderInbound moves inbound id to targetID's place.
func reorderInbound(doc *model.Doc, id, targetID string) {
	if id == targetID {
		return
	}
	from := slices.IndexFunc(doc.Inbounds, func(i *model.Inbound) bool { return i.ID == id })
	to := slices.IndexFunc(doc.Inbounds, func(i *model.Inbound) bool { return i.ID == targetID })
	if from < 0 || to < 0 {
		return
	}
	item := doc.Inbounds[from]
	doc.Inbounds = slices.Delete(doc.Inbounds, from, from+1)
	doc.Inbounds = slices.Insert(doc.Inbounds, to, item)
}

// removeInbound deletes an inbound, keeping detours to it dangling.
func removeInbound(doc *model.Doc, id string) {
	doc.Inbounds = slices.DeleteFunc(doc.Inbounds, func(i *model.Inbound) bool { return i.ID == id })
}

// putInbound replaces the inbound with in's id, or appends in.
func putInbound(doc *model.Doc, in *model.Inbound) {
	if i := slices.IndexFunc(doc.Inbounds, func(x *model.Inbound) bool { return x.ID == in.ID }); i >= 0 {
		doc.Inbounds[i] = in
		return
	}
	doc.Inbounds = append(doc.Inbounds, in)
}
