package model

// FieldHidden marks an outbound an app keeps for itself, as Kiko Space a
// virtual machine's chain: its value is the app ("kikospace"). A hidden
// outbound is emitted as any other, after all the others so that it is
// never the core's default, but Kiko offers it nowhere: not in the
// outbounds list, the pickers of an outbound or a group's members, nor
// to filters and regions. Where it is chosen already, it shows by its
// tag.
const FieldHidden = "__hidden"

// IsHidden reports whether o is hidden (FieldHidden).
func IsHidden(o *Outbound) bool {
	if o == nil {
		return false
	}
	app, _ := o.Fields[FieldHidden].(string)
	return app != ""
}

// SetHidden hides o for app, or shows it again for "".
func SetHidden(o *Outbound, app string) {
	if app == "" {
		delete(o.Fields, FieldHidden)
		return
	}
	if o.Fields == nil {
		o.Fields = Fields{}
	}
	o.Fields[FieldHidden] = app
}

// Hidden reports whether t is a hidden outbound (FieldHidden).
func (t Target) Hidden() bool { return IsHidden(t.Outbound) }

// TagTaken reports whether an inbound, outbound, endpoint or DNS server
// of doc other than exceptID has tag, the one namespace of tags.
func TagTaken(doc *Doc, tag, exceptID string) bool {
	for _, in := range doc.Inbounds {
		if in.Tag == tag && in.ID != exceptID {
			return true
		}
	}
	for _, o := range doc.Outbounds {
		if o.Tag == tag && o.ID != exceptID {
			return true
		}
	}
	for _, e := range doc.Endpoints {
		if e.Tag == tag && e.ID != exceptID {
			return true
		}
	}
	for _, s := range doc.DNS.Servers {
		if s.Tag == tag && s.ID != exceptID {
			return true
		}
	}
	return false
}
