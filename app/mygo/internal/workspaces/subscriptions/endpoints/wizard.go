package endpoints

import (
	"fmt"
	"strconv"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/schema"
	"github.com/getkiko/kiko/app/mygo/internal/schema/jsv"
)

var wizardSteps = locales.Lazy(func() []string {
	return []string{locales.EndpointWizardChooseRole(), locales.EndpointWizardChooseMethod(), locales.EndpointWizardConfirmCreate()}
})

// wizard is the USB/IP connection wizard: role, path,
// then a preview that creates the prefilled service.
type wizard struct {
	s      *Section
	isOpen bool
	step   int
	role   string
	path   string
}

func (w *wizard) open() {
	w.isOpen, w.step, w.role, w.path = true, 0, "", ""
}

func (w *wizard) view(c *ui.Context, doc *model.Doc) {
	if !w.isOpen {
		return
	}
	k := kit.T(c)
	platform := w.s.platform(doc)
	var plan *usbIPPlan
	if w.role != "" && w.path != "" {
		p := planUsbIP(doc, w.role, w.path)
		plan = &p
	}
	serverBlocked := !schema.ServiceAvailable("usbip-server", platform)
	canNext := w.step == 0 && w.role != "" || w.step == 1 && w.path != "" || w.step > 1
	kit.Dialog(c, &w.isOpen, locales.EndpointUsbipWizard(), 600, func() {
		stepper(c, wizardSteps(), w.step)
		switch {
		case w.step == 0:
			ui.Text(c, locales.EndpointWizardIntro()).
				FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
			ui.Column(c).Gap(8).Role(ui.RoleRadioGroup).Label(locales.EndpointRole()).Children(func() {
				reason := ""
				if serverBlocked {
					reason = locales.EndpointPlatformReason(schema.PlatformLabel[platform], schema.ServiceUnavailableReason("usbip-server", platform))
				}
				w.roleCard(c, "server", locales.EndpointRoleServerTitle(), locales.EndpointRoleServerDesc(), locales.EndpointRoleServerWhere(), kit.SymUpload, serverBlocked, reason)
				w.roleCard(c, "client", locales.EndpointRoleClientTitle(), locales.EndpointRoleClientDesc(), locales.EndpointRoleClientWhere(), kit.SymDownload, false, "")
			})
		case w.step == 1 && w.role != "":
			question := locales.EndpointQuestionClient()
			if w.role == "server" {
				question = locales.EndpointQuestionServer()
			}
			ui.Text(c, locales.EndpointQuestionTailscaleHint(question)).FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
			ui.Column(c).Gap(8).Role(ui.RoleRadioGroup).Label(locales.EndpointConnMethod()).Children(func() {
				for _, info := range usbIPPaths() {
					pathCard(c, info, w.path == info.ID, w.role, func() { w.path = info.ID })
				}
			})
		case w.step == 2 && plan != nil:
			w.preview(c, *plan)
		}
	}, func() {
		if w.step > 0 {
			kit.Button(c, locales.EndpointBack(), kit.ButtonOptions{}).OnClick(func() { w.step-- })
		}
		ui.Spacer(c)
		if w.step < 2 {
			kit.Button(c, locales.EndpointNext(), kit.ButtonOptions{Variant: kit.Primary, Disabled: !canNext}).OnClick(func() { w.step++ })
			return
		}
		kit.Button(c, locales.EndpointCreateAndEdit(), kit.ButtonOptions{Variant: kit.Primary, Disabled: plan == nil}).OnClick(func() {
			if plan != nil {
				w.isOpen = false
				w.s.editor.createFromPlan(*plan)
			}
		})
	})
}

func (w *wizard) roleCard(c *ui.Context, role, title, subtitle, where string, icon kit.Symbol, disabled bool, reason string) {
	k := kit.T(c)
	if choiceCard(c, role, w.role == role, disabled, title, func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(40, 40).Radius(12).Center().Background(k.Fill).TextColor(k.Label2).Shrink(0).Children(func() { kit.Icon(c, icon, 20) })
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(16).FontWeight(600)
				ui.Text(c, subtitle).FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
				ui.Text(c, where).FontSize(kit.FontTable).TextColor(k.Label3)
				if reason != "" {
					ui.Text(c, reason).FontSize(kit.FontTable).TextColor(k.Warning).Wrap()
				}
			})
		})
	}).Clicked() && !disabled {
		w.role = role
	}
}

func (w *wizard) preview(c *ui.Context, plan usbIPPlan) {
	k := kit.T(c)
	info := pathInfo(w.path)
	var shown, blockers []guideItem
	for _, item := range sortItems(analyzeService(plan.Doc, plan.Service, w.s.rt.guideContext())) {
		// Addresses and devices are filled in the editor after creating.
		if item.Level == levelOK || item.ID == "server" || item.ID == "devices" {
			continue
		}
		shown = append(shown, item)
		if item.Level == levelError {
			blockers = append(blockers, item)
		}
	}
	f := plan.Service.Fields
	ui.Column(c).Gap(8).Shrink(0).Children(func() {
		subHeading(c, locales.EndpointWillCreate(), "", nil)
		ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Padding(12).Gap(4).Shrink(0).FontSize(14).Children(func() {
			detail := fmt.Sprintf(locales.EndpointPortDetail(), jsv.StringOr(f["server_port"], "3240"))
			if jsv.Truthy(f["detour"]) {
				detail += locales.EndpointViaTailscaleDetail()
			}
			role := "Client"
			if w.role == "server" {
				role = "Server"
				detail = locales.EndpointListenDetail(jsv.StringOr(f["listen"], ""), jsv.StringOr(f["listen_port"], strconv.Itoa(3240)))
			}
			ui.Row(c).Wrap().Children(func() {
				ui.Text(c, locales.EndpointServicePreview(role, plan.Service.Tag))
				ui.Text(c, detail).TextColor(k.Label3)
			})
			if plan.Endpoint != nil {
				ui.Row(c).Wrap().Children(func() {
					ui.Text(c, locales.CommonTailscaleEndpoint())
					ui.Text(c, locales.EndpointNewSuffix()).TextColor(k.Label3)
				})
			} else if w.path == pathTailscale {
				ui.Text(c, locales.EndpointReuseTailscale()).TextColor(k.Label3)
			}
			ui.Text(c, locales.EndpointConnMethodLine(info.Title)).TextColor(k.Label3)
		})
	})
	ui.Column(c).Gap(8).Shrink(0).Children(func() {
		subHeading(c, locales.EndpointChecks(), "", nil)
		ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).PaddingX(12).Shrink(0).Children(func() {
			for _, item := range shown {
				checkRow(c, item, nil)
			}
		})
		message := locales.EndpointAfterCreateServerAddress()
		if w.role == "server" {
			message = locales.EndpointAfterCreateDeviceMatch()
		}
		note(c, kit.Neutral, message)
		if len(blockers) > 0 {
			note(c, kit.WarningTone, locales.EndpointActionNeededNoBlock())
		}
	})
	ui.Column(c).Gap(8).Shrink(0).Children(func() {
		subHeading(c, locales.EndpointNextSteps(), "", nil)
		ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Padding(12).Gap(4).Shrink(0).Children(func() {
			for i, line := range nextSteps(w.role, w.path) {
				ui.Text(c, strconv.Itoa(i+1)+". "+line).FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
			}
		})
		ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Padding(12).Gap(4).Shrink(0).Children(func() {
			peer, steps := locales.EndpointPeerServerNeeds(), info.Server
			if w.role == "server" {
				peer, steps = locales.EndpointPeerClientNeeds(), info.Client
			}
			ui.Text(c, peer).FontSize(kit.FontTable).TextColor(k.Label3)
			bulletList(c, steps, kit.Neutral)
		})
	})
}
