package endpoints

import (
	"fmt"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// guideView is the connection guide in a service's editor: the path, address help, the checklist and usage
// notes.
type guideView struct {
	pathOpen   bool
	pathShown  string
	moreOpen   bool
	usageOpen  bool
	peerPicker bool
}

func (g *guideView) view(c *ui.Context, e *editor, doc *model.Doc, service *model.Service) {
	k := kit.T(c)
	s := e.s
	isServer := service.Type == "usbip-server"
	path := detectPath(doc, service)
	info := pathInfo(path)
	if g.pathShown != path {
		g.pathShown, g.pathOpen = path, true
	}
	ctx := s.rt.guideContext()
	items := sortItems(analyzeService(doc, service, ctx))
	var important, others []guideItem
	for _, item := range items {
		if item.Level == levelError || item.Level == levelWarn {
			important = append(important, item)
		} else {
			others = append(others, item)
		}
	}
	enabledTS := tailscaleEndpoints(doc, true)
	portKey := "server_port"
	if isServer {
		portKey = "listen_port"
	}
	port := text(service.Fields[portKey])
	if port == "" {
		port = "3240"
	}
	detourID := text(service.Fields["detour"])
	var detourEndpoint *model.Endpoint
	for _, ep := range doc.Endpoints {
		if ep.ID == detourID && ep.Type == "tailscale" {
			detourEndpoint = ep
		}
	}
	var addresses []addressOption
	if isServer {
		addresses = serverAddressOptions(doc, service, ctx)
	}
	patch := func(p map[string]any) {
		for key, v := range p {
			service.Fields[key] = v
		}
	}
	choosePath := func(next string) {
		if next == path && service.Fields["guide_path"] != nil && service.Fields["guide_path"] != "" {
			return
		}
		endpointID := ""
		if next == pathTailscale && len(enabledTS) == 0 {
			if existing := model.TailscaleEndpoint(doc); existing != nil {
				endpointID = existing.ID
			} else {
				endpointID = e.addPendingTailscale(doc, isServer)
				doc = e.editDoc(s.store.Doc())
			}
		}
		patch(applyPath(doc, service.Type, next, endpointID))
	}
	copied := func() { s.env.Toast(locales.CommonCommandCopied()) }

	ui.Column(c.Key("usbip-guide")).Gap(12).Margin(0, 0, 8).Shrink(0).Children(func() {
		side := locales.EndpointClientSideNote()
		if isServer {
			side = locales.EndpointServerSideNote()
		}
		note(c, kit.Neutral, locales.EndpointTwoMachinesNote(side))

		ui.Column(c).Gap(8).Shrink(0).Children(func() {
			subHeading(c, locales.EndpointConnMethod(), "", nil)
			selected := 0
			for i, p := range usbIPPaths() {
				if p.ID == path {
					selected = i
				}
			}
			segments := make([]kit.Segment, len(usbIPPaths()))
			for i, p := range usbIPPaths() {
				segments[i] = kit.Segment{Label: p.Short}
			}
			if kit.Segmented(c, "path", &selected, segments...).Label(locales.EndpointConnMethod()).Changed() {
				choosePath(usbIPPaths()[selected].ID)
			}
			sideName := "Client"
			if isServer {
				sideName = "Server"
			}
			collapsible(c, locales.EndpointSideTodo(info.Title, sideName), nil, &g.pathOpen, func() {
				ui.Text(c, info.Summary).Wrap().TextColor(k.Label2)
				steps := info.Client
				if isServer {
					steps = info.Server
				}
				bulletList(c, steps, kit.Neutral)
				ui.Grid(c).Columns(2).Gap(12).Margin(6, 0, 0).Children(func() {
					ui.Column(c).Gap(4).MinWidth(0).Children(func() {
						ui.Text(c, locales.EndpointPros()).FontSize(kit.FontTable).TextColor(k.Label3)
						bulletList(c, info.Pros, kit.SuccessTone)
					})
					ui.Column(c).Gap(4).MinWidth(0).Children(func() {
						ui.Text(c, locales.EndpointCaveats()).FontSize(kit.FontTable).TextColor(k.Label3)
						bulletList(c, info.Cons, kit.WarningTone)
					})
				})
			})
		})

		if path == pathTailscale && len(enabledTS) == 0 {
			if existing := model.TailscaleEndpoint(doc); existing != nil {
				note(c, kit.WarningTone, locales.EndpointTailscaleNeedsEnabled())
			} else {
				kit.Notice(c, kit.WarningTone, "", locales.EndpointTailscaleNoneYet(), func() {
					kit.Button(c, locales.EndpointAddTailscale(), kit.ButtonOptions{Small: true, Icon: kit.SymPlus}).OnClick(func() { choosePath(pathTailscale) })
				})
			}
		}

		if !isServer && path == pathTailscale && len(enabledTS) > 0 {
			ui.Column(c).Gap(8).Shrink(0).Children(func() {
				subHeading(c, locales.EndpointWhichTailscale(), "", nil)
				options := make([]kit.Option, len(enabledTS))
				for i, ep := range enabledTS {
					options[i] = kit.Option{Value: ep.ID, Label: ep.Tag}
				}
				value := detourID
				if kit.Select(c, "detour", &value, options, kit.SelectOptions{Placeholder: locales.EndpointChooseTailscale(), Label: locales.EndpointChooseTailscale()}).FillWidth().Changed() {
					patch(map[string]any{"detour": value})
				}
				ui.Row(c).Gap(8).Wrap().Children(func() {
					kit.Button(c, locales.EndpointChooseServerFromPeers(), kit.ButtonOptions{Small: true, Icon: kit.SymUsers, Disabled: detourEndpoint == nil}).
						OnClick(func() { g.peerPicker = true })
					ui.Text(c, locales.EndpointManualAddressHint()).FontSize(kit.FontTable).TextColor(k.Label3).Wrap()
				})
			})
		}

		if isServer {
			ui.Column(c).Gap(8).Shrink(0).Children(func() {
				subHeading(c, locales.EndpointTellClient(), "", nil)
				ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Padding(12).Gap(6).Shrink(0).Children(func() {
					if len(addresses) > 0 {
						for _, option := range addresses {
							ui.Row(c.Key(option.Address)).Gap(8).Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Children(func() {
									ui.Text(c, option.Label).FontSize(kit.FontTable).TextColor(k.Label3)
									ui.Text(c, option.Address+":"+port).FontSize(15).Selectable().Wrap().FontFeatures("tnum")
								})
								kit.IconButton(c, kit.SymCopy, locales.EndpointCopyAddress(option.Address), kit.IconButtonOptions{Size: 32, IconSize: 15}).
									OnClick(func() { s.copy(c, option.Address, locales.EndpointAddressCopied()) })
							})
						}
					} else {
						var message string
						switch path {
						case pathTailscale:
							message = locales.EndpointTailscaleAddressAppears()
						case pathLAN:
							message = locales.EndpointLanAddressHint(port)
						default:
							message = locales.EndpointVpnAddressHint(port)
						}
						ui.Text(c, message).FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
					}
					ui.Row(c).Gap(8).Wrap().Margin(6, 0, 0).Children(func() {
						first := ""
						if len(addresses) > 0 {
							first = addresses[0].Address
						}
						dnsName := ""
						for _, o := range addresses {
							if strings.HasSuffix(o.Address, ".ts.net") && o.Address != first {
								dnsName = o.Address
								break
							}
						}
						kit.Button(c, locales.EndpointCopyConnInfo(), kit.ButtonOptions{Small: true}).OnClick(func() {
							s.copy(c, clientConnectionText(path, first, port, dnsName), locales.EndpointConnInfoCopied())
						})
						kit.Button(c, locales.EndpointCopyClientSnippet(), kit.ButtonOptions{Small: true}).OnClick(func() {
							s.copy(c, clientConfigSnippet(path, first, port), locales.EndpointClientSnippetCopied())
						})
					})
				})
			})
		}

		ui.Column(c).Gap(8).Shrink(0).Children(func() {
			status := worstLevel(items)
			count := ""
			if status == "" && len(items) > 0 {
				count = locales.EndpointAllPassed()
			}
			subHeading(c, locales.EndpointChecklist(), count, func() {
				if status != "" {
					tone := kit.WarningTone
					if status == levelError {
						tone = kit.DangerTone
					}
					kit.Badge(c, fmt.Sprintf(locales.EndpointPendingCount(), len(important)), tone)
				}
				kit.IconButton(c, kit.SymRefreshCw, locales.EndpointRecheckEnv(), kit.IconButtonOptions{Size: 28, IconSize: 15, Disabled: s.rt.preflightLoading}).
					OnClick(s.rt.refreshPreflight)
			})
			ui.Column(c).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).PaddingX(12).Label(locales.EndpointChecklist()).Shrink(0).Children(func() {
				if len(important) == 0 {
					ui.Text(c, locales.EndpointNoIssues()).FontSize(kit.FontBody).TextColor(k.Label2).PaddingY(12)
				}
				for _, item := range important {
					checkRow(c, item, copied)
				}
			})
			switch {
			case s.rt.preflight == nil && !s.rt.preflightLoading:
				ui.Text(c, locales.EndpointNoPreflight()).FontSize(kit.FontTable).TextColor(k.Label3).Wrap().PaddingX(4)
			case s.rt.preflight != nil:
				ui.Row(c).Gap(6).PaddingX(4).Children(func() {
					statusDot(c, toneOK)
					ui.Text(c, locales.EndpointPreflightTarget(s.rt.preflight.OS, s.rt.preflight.Arch)).FontSize(kit.FontTable).TextColor(k.Label3).Wrap()
				})
			}
			if len(others) > 0 {
				collapsible(c, locales.EndpointMoreChecks(), func() { kit.Badge(c, fmt.Sprint(len(others)), kit.Neutral) }, &g.moreOpen, func() {
					for _, item := range others {
						checkRow(c, item, copied)
					}
				})
			}
		})

		usage := []string{
			locales.EndpointUsageRemoteDevice(),
			locales.EndpointUsageNoMountStatus(),
			locales.EndpointUsageStopDetaches(),
		}
		if isServer {
			usage = []string{
				locales.EndpointUsageServerWaits(port),
				locales.EndpointUsageDeviceYielded(),
				locales.EndpointUsageStopDisconnects(),
			}
		}
		collapsible(c, locales.EndpointUsageNotes(), nil, &g.usageOpen, func() { bulletList(c, usage, kit.Neutral) })
	})

	g.peerPickerView(c, s, service, detourEndpoint)
}

// peerPickerView chooses the server among the tailnet's peers.
func (g *guideView) peerPickerView(c *ui.Context, s *Section, service *model.Service, detour *model.Endpoint) {
	if !g.peerPicker {
		return
	}
	k := kit.T(c)
	var peers []tailnetPeer
	if detour != nil {
		peers = tailnetPeers(s.rt.tailscaleStatus(detour.Tag))
	}
	kit.Dialog(c, &g.peerPicker, locales.EndpointChooseServerDevice(), 0, func() {
		if len(peers) == 0 {
			note(c, kit.WarningTone, locales.EndpointNoPeersHint())
			return
		}
		listCard(c, func() {
			for _, peer := range peers {
				row := ui.ButtonBase(c.Key(peer.Address)).MinHeight(56).PaddingX(12).Gap(12).FillWidth().Justify(ui.Start).Label(peer.Name).Transition(kit.HoverMotion)
				if row.Hovered() {
					row.Background(k.Fill)
				}
				row.Children(func() {
					tone := toneIdle
					if peer.Online {
						tone = toneOK
					}
					statusDot(c, tone)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, peer.Name).FontSize(15).SingleLine().Ellipsis("…")
						detail := peer.Address
						if peer.OS != "" {
							detail += " · " + peer.OS
						}
						if !peer.Online {
							detail += locales.EndpointOfflineSuffix()
						}
						ui.Text(c, detail).FontSize(kit.FontTable).TextColor(k.Label3).SingleLine().FontFeatures("tnum")
					})
				})
				if row.Clicked() {
					service.Fields["server"] = peer.Address
					g.peerPicker = false
				}
			}
		})
	}, nil)
}

// addPendingTailscale creates a Tailscale endpoint saved with the edit,
// for the guide's Tailscale path, and returns its id.
func (e *editor) addPendingTailscale(doc *model.Doc, server bool) string {
	created := model.MakeEndpoint("tailscale", model.TailscaleTagFor(e.editDoc(doc), ""), doc.IPv6Enabled)
	e.pending = append(e.pending, created)
	return created.ID
}
