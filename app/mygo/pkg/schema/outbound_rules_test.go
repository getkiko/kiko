package schema_test

import (
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// errorsByKey validates a whole form as on saving.
func errorsByKey(table []schema.Field, values map[string]any) map[string]string {
	out := map[string]string{}
	for _, e := range schema.FormValidationErrors(table, values, "linux") {
		out[e.Field.Key] = e.Message
	}
	return out
}

// REALITY needs uTLS whether the uTLS switch is off or absent.
func TestRealityRequiresUTLSWhenAbsent(t *testing.T) {
	for _, typ := range []string{"vless", "vmess", "trojan", "anytls", "http", "shadowtls", "naive"} {
		table := schema.OutboundSchema[typ]
		values := map[string]any{"tls.enabled": true, "tls.reality.enabled": true, "tls.reality.public_key": "key"}
		if got := errorsByKey(table, values)["tls.utls.enabled"]; got != "REALITY clients must enable uTLS" {
			t.Errorf("%s, uTLS absent: %q", typ, got)
		}
		values["tls.utls.enabled"] = false
		if got := errorsByKey(table, values)["tls.utls.enabled"]; got != "REALITY clients must enable uTLS" {
			t.Errorf("%s, uTLS off: %q", typ, got)
		}
		values["tls.utls.enabled"], values["tls.utls.fingerprint"] = true, "chrome"
		if got := errorsByKey(table, values)["tls.utls.enabled"]; got != "" {
			t.Errorf("%s, uTLS on: %q", typ, got)
		}
		// Neither REALITY nor TLS: nothing to say.
		if got := errorsByKey(table, map[string]any{"tls.enabled": true})["tls.utls.enabled"]; got != "" {
			t.Errorf("%s, no REALITY: %q", typ, got)
		}
		if got := errorsByKey(table, map[string]any{"tls.reality.enabled": true})["tls.utls.enabled"]; got != "" {
			t.Errorf("%s, TLS off: %q", typ, got)
		}
	}
}

// sing-box's QUIC clients and servers take standard TLS only.
func TestQUICProtocolsHaveNoUTLSOrReality(t *testing.T) {
	for kind, tables := range map[string]map[string][]schema.Field{"inbound": schema.InboundSchema, "outbound": schema.OutboundSchema} {
		for _, typ := range []string{"hysteria", "hysteria2", "tuic"} {
			if len(tables[typ]) == 0 {
				t.Fatalf("%s %s: no table", kind, typ)
			}
			for _, f := range tables[typ] {
				if strings.HasPrefix(f.Key, "tls.utls.") || strings.HasPrefix(f.Key, "tls.reality.") {
					t.Errorf("%s %s has %s", kind, typ, f.Key)
				}
			}
			if _, i := byKey(tables[typ], "tls.enabled"); i < 0 {
				t.Errorf("%s %s lost tls.enabled", kind, typ)
			}
		}
	}
	// Hysteria 2's realm HTTP client runs over TCP and keeps them.
	if _, i := byKey(schema.OutboundSchema["hysteria2"], "realm.http_client.tls.utls.enabled"); i < 0 {
		t.Error("realm HTTP client lost uTLS")
	}
}

func TestQUICTransportNeedsStandardTLS(t *testing.T) {
	tables := map[string][]schema.Field{}
	for _, typ := range []string{"vless", "vmess", "trojan"} {
		tables["outbound "+typ] = schema.OutboundSchema[typ]
		tables["inbound "+typ] = schema.InboundSchema[typ]
	}
	for name, table := range tables {
		values := map[string]any{"transport.type": "quic"}
		if got := errorsByKey(table, values)["transport.type"]; got != "The QUIC transport needs TLS" {
			t.Errorf("%s, TLS absent: %q", name, got)
		}
		values["tls.enabled"] = true
		if got := errorsByKey(table, values)["transport.type"]; got != "" {
			t.Errorf("%s, TLS on: %q", name, got)
		}
		values["tls.reality.enabled"] = true
		if got := errorsByKey(table, values)["transport.type"]; !strings.HasPrefix(got, "The QUIC transport takes standard TLS") {
			t.Errorf("%s, REALITY: %q", name, got)
		}
		if got := errorsByKey(table, map[string]any{"transport.type": "ws"})["transport.type"]; got != "" {
			t.Errorf("%s, ws: %q", name, got)
		}
	}
	vmess := schema.OutboundSchema["vmess"]
	values := map[string]any{"transport.type": "quic", "tls.enabled": true, "tls.utls.enabled": true, "tls.utls.fingerprint": "chrome"}
	if got := errorsByKey(vmess, values)["transport.type"]; !strings.HasPrefix(got, "The QUIC transport takes standard TLS") {
		t.Errorf("uTLS: %q", got)
	}
}

// Every outbound type with a server address needs one and a port from 1,
// as sing-box dials them.
func TestOutboundServersRequired(t *testing.T) {
	for typ, table := range schema.OutboundSchema {
		server, i := byKey(table, "server")
		if i < 0 {
			if schema.HasServer(typ) && typ != "burrow" {
				t.Errorf("%s has no server", typ)
			}
			continue
		}
		port, j := byKey(table, "server_port")
		if j < 0 || !server.Required || !port.Required || port.Min == nil || *port.Min != 1 || port.Max == nil || *port.Max != 65535 {
			t.Errorf("%s: server %+v, port %+v", typ, server, port)
		}
		errs := errorsByKey(table, map[string]any{"server_port": float64(0)})
		if errs["server"] != "Required" || errs["server_port"] != "Minimum is 1" {
			t.Errorf("%s: %v", typ, errs)
		}
	}
	errs := errorsByKey(schema.OutboundSchema["snell"], map[string]any{"version": "4"})
	if errs["server"] != "Required" || errs["server_port"] != "Required" {
		t.Errorf("snell: %v", errs)
	}
}

// Port hopping's server_ports stand in for Hysteria's server_port; a
// Hysteria 2 realm for its server and ports.
func TestHysteriaPortHopping(t *testing.T) {
	for _, typ := range []string{"hysteria", "hysteria2"} {
		table := schema.OutboundSchema[typ]
		port, _ := byKey(table, "server_port")
		errs := errorsByKey(table, map[string]any{"server": "h.example"})
		if errs["server_port"] != "Required" || !schema.FieldRequired(port, map[string]any{}) {
			t.Errorf("%s, no port: %v", typ, errs)
		}
		hopping := map[string]any{"server": "h.example", "server_ports": []any{"20000:30000"}}
		if errs := errorsByKey(table, hopping); errs["server_port"] != "" || schema.FieldRequired(port, hopping) {
			t.Errorf("%s, hopping: %v", typ, errs)
		}
		if got := errorsByKey(table, map[string]any{"server": "h.example", "server_port": float64(0)})["server_port"]; got != "Minimum is 1" {
			t.Errorf("%s, port 0: %q", typ, got)
		}
	}
	realm := map[string]any{"realm.server_url": "https://realm.example"}
	if errs := errorsByKey(schema.OutboundSchema["hysteria2"], realm); errs["server"] != "" || errs["server_port"] != "" {
		t.Errorf("realm: %v", errs)
	}
	if errs := errorsByKey(schema.OutboundSchema["hysteria"], realm); errs["server"] != "Required" {
		t.Errorf("hysteria has no realm: %v", errs)
	}
}

func TestJSONPath(t *testing.T) {
	for key, want := range map[string]string{
		"transport.path_http": "transport.path", "transport.path_hu": "transport.path", "transport.host_hu": "transport.host",
		"transport.path": "transport.path", "transport.host": "transport.host", "tls.server_name": "tls.server_name", "server": "server",
	} {
		if got := schema.JSONPath(key); got != want {
			t.Errorf("JSONPath(%q) = %q, want %q", key, got, want)
		}
	}
	// Fields sharing a path never show together.
	for typ, table := range schema.OutboundSchema {
		for _, transport := range []string{"", "ws", "grpc", "http", "quic", "httpupgrade"} {
			values := map[string]any{"transport.type": transport}
			seen := map[string]string{}
			for _, f := range table {
				if !schema.FieldVisible(f, table, values) {
					continue
				}
				path := schema.JSONPath(f.Key)
				if !strings.HasPrefix(path, "transport.") {
					continue
				}
				if other, ok := seen[path]; ok {
					t.Errorf("%s %s: %s and %s both write %s", typ, transport, other, f.Key, path)
				}
				seen[path] = f.Key
			}
		}
	}
}
