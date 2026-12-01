// Package httpeditors opens the Rewrites workspace's editors from a
// request of the HTTP Requests monitor (connections.HTTPActions): a URL
// rewrite, a local mapping or a script made from it, and a script a
// request ran. The console hands them to the Connections workspace; a
// page that shows requests without the Rewrites workspace goes without.
package httpeditors

import (
	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/httprules"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/workspaces/rewrites"
	"github.com/getkiko/kiko/app/mygo/internal/workspaces/scripts"
)

// Doc is the document the editors change.
type Doc interface {
	Doc() *model.Doc
	Update(fn func(doc *model.Doc)) error
}

// Editors are the rewrite rule and script editors of a document.
type Editors struct {
	env *env.Env
	doc Doc
	// Rewrites and Scripts are the dialogs, made as first used.
	Rewrites *rewrites.Editors
	Scripts  *scripts.Editors
}

// New returns the editors of doc.
func New(e *env.Env, doc Doc) *Editors { return &Editors{env: e, doc: doc} }

func (x *Editors) rewrites() *rewrites.Editors {
	if x.Rewrites == nil {
		x.Rewrites = rewrites.NewEditors(x.env, x.doc)
	}
	return x.Rewrites
}

func (x *Editors) scripts() *scripts.Editors {
	if x.Scripts == nil {
		x.Scripts = scripts.NewEditors(x.env, x.doc)
	}
	return x.Scripts
}

// AddURLRewrite opens the editor of a new URL rewrite matching url.
func (x *Editors) AddURLRewrite(url string) {
	x.rewrites().New(rewrites.KindURL, rewrites.Seed{Pattern: httprules.URLPattern(url), TestURL: url})
}

// SaveMapLocal opens the editor of a new local mapping of url answering
// with status, headers and body; notice says what of the response it
// lacks.
func (x *Editors) SaveMapLocal(url string, status int, headers []model.HeaderField, body []byte, notice string) {
	rule, err := rewrites.MapLocalFromResponse(url, status, headers, body)
	if err != nil {
		x.env.Toast(err.Error())
		rule.Body, rule.BodyBase64 = "", ""
	}
	x.rewrites().New(rewrites.KindMapLocal, rewrites.Seed{Pattern: rule.Pattern, TestURL: url, MapLocal: &rule, Notice: notice})
}

// AddScript opens the editor of a new script matching url, tested on the
// request record id: its response when response, else its request.
func (x *Editors) AddScript(url, id string, response bool) {
	seed := scripts.Seed{Pattern: httprules.URLPattern(url), TestURL: url, Type: model.ScriptHTTPRequest,
		Record: &scripts.TestSeed{ID: id, Side: api.HTTPSideRequest}}
	if response {
		seed.Type = model.ScriptHTTPResponse
		seed.Record.Side = api.HTTPSideResponse
	}
	x.scripts().New(seed)
}

// EditScript opens the script tagged tag; false when it is gone.
func (x *Editors) EditScript(tag string) bool {
	s := httprules.FindScript(x.doc.Doc(), tag)
	return s != nil && x.scripts().Edit(s.ID)
}

// View builds the open dialogs.
func (x *Editors) View(c *ui.Context) {
	if x.Rewrites != nil {
		x.Rewrites.View(c)
	}
	if x.Scripts != nil {
		x.Scripts.View(c)
	}
}

// TakeClosed reports that a dialog closed since the last call.
func (x *Editors) TakeClosed() bool {
	closed := x.Rewrites != nil && x.Rewrites.TakeClosed()
	if x.Scripts != nil && x.Scripts.TakeClosed() {
		closed = true
	}
	return closed
}

// Close closes the dialogs without saving.
func (x *Editors) Close() {
	if x.Rewrites != nil {
		x.Rewrites.Close()
	}
	if x.Scripts != nil {
		x.Scripts.Close()
	}
}
