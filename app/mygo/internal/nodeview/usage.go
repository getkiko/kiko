package nodeview

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/timefmt"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
)

// FormatTraffic writes bytes in binary units with three significant
// digits, as "3.00 GB" or "100 GB".
func FormatTraffic(value float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	bytes := value
	if !jsv.IsFinite(bytes) || bytes <= 0 {
		bytes = 0
	}
	exponent := 0
	if bytes >= 1 {
		exponent = min(int(math.Floor(math.Log2(bytes)/10)), len(units)-1)
	}
	amount := bytes / math.Pow(1024, float64(exponent))
	var text string
	if amount >= 1000 {
		text = strconv.FormatFloat(amount, 'f', 0, 64)
	} else {
		text = toPrecision3(amount)
	}
	return text + " " + units[exponent]
}

// toPrecision3 is Number.prototype.toPrecision(3) for 0 ≤ v < 1000.
func toPrecision3(v float64) string {
	if v == 0 {
		return "0.00"
	}
	digits := int(math.Floor(math.Log10(v))) + 1
	decimals := max(3-digits, 0)
	text := strconv.FormatFloat(v, 'f', decimals, 64)
	// Rounding up may add a digit (999.5 → "1000"): toPrecision then
	// switches to exponent notation, which amounts under 1000 avoid.
	if decimals > 0 && len(strings.ReplaceAll(strings.TrimLeft(text, "0."), ".", "")) > 3 {
		text = strconv.FormatFloat(v, 'f', decimals-1, 64)
	}
	return text
}

// FormatExpireDate writes an expiry in seconds as a local date,
// "2027-07-28"; empty when there is none.
func FormatExpireDate(value float64) string {
	if !jsv.IsFinite(value) || value <= 0 {
		return ""
	}
	return timefmt.FormatMilli(int64(value*1000), "2006-01-02")
}

// Usage is what a subscription's card and nodes sheet show of its
// traffic and expiry.
type Usage struct {
	// Fraction is the share of the total used, in [0, 1]; Bar whether
	// there is a total to draw it against.
	Fraction float64
	Bar      bool
	// Used and Total are the traffic used and the total, as "182 GB",
	// Total "" without one; Traffic is "182 GB / 300 GB", or "Used 3.00
	// GB" without a total; Expiry "Expires 2026-12-01 · 32 days" or
	// "Expired".
	Used, Total     string
	Traffic, Expiry string
	Expired         bool
}

// UsageOf is what sub's traffic tells at now: nothing without traffic.
func UsageOf(sub *model.Subscription, now time.Time) Usage {
	var u Usage
	t := sub.Traffic
	if t == nil {
		return u
	}
	used := t.Upload + t.Download
	if t.Total > 0 {
		u.Bar = true
		u.Fraction = math.Min(math.Max(used/t.Total, 0), 1)
		u.Used, u.Total = FormatTraffic(used), FormatTraffic(t.Total)
		u.Traffic = u.Used + " / " + u.Total
	} else if used > 0 {
		u.Used = FormatTraffic(used)
		u.Traffic = locales.SubTrafficUsed(u.Used)
	}
	if date := FormatExpireDate(t.Expire); date != "" {
		days := int(math.Ceil((t.Expire - float64(now.Unix())) / 86400))
		if days <= 0 {
			u.Expired, u.Expiry = true, locales.SubExpired()
		} else {
			u.Expiry = fmt.Sprintf(locales.SubExpiresIn(), date, days)
		}
	}
	return u
}

// UsageBar is the 4 DIP bar of a subscription's traffic used: accent,
// orange from 80 %, red from 95 % or once expired.
func UsageBar(c *ui.Context, u Usage) ui.Element {
	k := kit.T(c)
	color := k.Accent
	switch {
	case u.Fraction >= 0.95 || u.Expired:
		color = k.Danger
	case u.Fraction >= 0.8:
		color = k.Warning
	}
	f := float32(u.Fraction)
	return ui.Row(c).Height(4).Radius(2).Background(k.Fill).Grow(1).MinWidth(0).Clip().Children(func() {
		ui.Box(c).Height(4).Radius(2).Background(color).Grow(f).MinWidth(0)
		ui.Box(c).Height(4).Grow(1 - f).MinWidth(0)
	})
}
