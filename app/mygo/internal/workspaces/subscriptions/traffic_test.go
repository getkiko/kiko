package subscriptions

import (
	"testing"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

func TestFormatTraffic(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{3 * (1 << 30), "3.00 GB"},
		{100 * (1 << 30), "100 GB"},
		{0, "0.00 B"},
		{1536, "1.50 KB"},
		{1000 * (1 << 20), "1000 MB"},
	} {
		if got := formatTraffic(c.in); got != c.want {
			t.Errorf("formatTraffic(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatExpireDate(t *testing.T) {
	ts := time.Date(2027, 7, 28, 0, 0, 0, 0, time.Local).Unix()
	if got := formatExpireDate(float64(ts)); got != "2027-07-28" {
		t.Errorf("got %q", got)
	}
	if formatExpireDate(0) != "" {
		t.Error("zero expiry formatted")
	}
}

// Convert's errors are said in the app's language (Simplified Chinese in
// tests); the traffic header converts to the document's type.
func TestConvertErrorAndTraffic(t *testing.T) {
	for body, want := range map[string]string{"  ": "订阅正文为空", "hello world": "没有识别到支持的订阅节点",
		"proxies:\n  - {name: s, type: snell, server: a.example, port: 1, psk: x}": "订阅节点无法转换为 sing-box 出站"} {
		_, err := subscription.Convert(body)
		if err = convertError(err); err == nil || err.Error() != want {
			t.Errorf("%q: %v", body, err)
		}
	}
	got := (*model.Traffic)(subscription.ParseInfo("upload=1; download=2; total=3; expire=4"))
	if got == nil || *got != (model.Traffic{Upload: 1, Download: 2, Total: 3, Expire: 4}) {
		t.Errorf("traffic %+v", got)
	}
	if (*model.Traffic)(subscription.ParseInfo("")) != nil {
		t.Error("empty header")
	}
}
