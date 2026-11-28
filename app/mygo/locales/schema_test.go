package locales_test

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/locales"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// Package schema says its messages and labels in the app's language
// (Simplified Chinese in tests) through the catalogs.
func TestSchemaLocalizer(t *testing.T) {
	fields := schema.OutboundSchema["shadowsocks"]
	errs := schema.FormValidationErrors(fields, map[string]any{"server": "", "server_port": float64(70000),
		"method": "2022-blake3-aes-128-gcm", "password": "c2hvcnQ="}, "linux")
	messages := map[string]string{}
	for _, e := range errs {
		messages[e.Field.Key] = e.Message
	}
	if messages["server"] != "必填" || messages["server_port"] != "最大值为 65535" ||
		messages["password"] != "Base64 解码后必须是 16 字节，当前为 5 字节" {
		t.Errorf("errors %v", messages)
	}
	if got := schema.ServiceUnavailableReason("usbip-client", "android"); got != "Android 不支持 USB/IP Client" {
		t.Errorf("reason %q", got)
	}
	if got := schema.ItemSpecs()[schema.ItemCIDR].Label; got != locales.SchemaSubnet() || got != "网段" {
		t.Errorf("item label %q", got)
	}
	if got := schema.UsbDevicesError("usbip-server", map[string]any{"devices": []any{map[string]any{"vendor_id": "70000"}}}); got != "第 1 项的 vendor_id 需为 0–65535 的十进制整数" {
		t.Errorf("usb %q", got)
	}
}
