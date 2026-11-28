package subscription

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func outboundsByTag(t *testing.T, body string) (map[string]map[string]any, int) {
	t.Helper()
	list, skipped, err := Outbounds(body)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, o := range list {
		out[o["tag"].(string)] = o
	}
	return out, skipped
}

func tlsBlock(o map[string]any) map[string]any {
	tls, _ := o["tls"].(map[string]any)
	return tls
}

// sing-box's SOCKS outbound has no TLS: a node asking for it is refused,
// not sent in the clear. The HTTP outbound has TLS and keeps it.
func TestSocksTLSRefused(t *testing.T) {
	byTag, skipped := outboundsByTag(t, `proxies:
  - {name: socks-tls, type: socks5, server: s.example, port: 1080, username: u, password: p, tls: true}
  - {name: socks, type: socks5, server: s.example, port: 1080}
  - {name: http-tls, type: http, server: h.example, port: 443, tls: true, sni: h.example}
`)
	if skipped != 1 || byTag["socks-tls"] != nil {
		t.Errorf("skipped %d, socks-tls %v", skipped, byTag["socks-tls"])
	}
	if o := byTag["socks"]; o == nil || o["tls"] != nil {
		t.Errorf("socks %v", o)
	}
	if tls := tlsBlock(byTag["http-tls"]); tls["enabled"] != true || tls["server_name"] != "h.example" {
		t.Errorf("http-tls %v", byTag["http-tls"])
	}
	if p, _ := clashProxy(map[string]any{"name": "x", "type": "socks5", "server": "s", "port": float64(1), "tls": true}); p.convertible() == nil || p.convertible().Error() != "sing-box's socks outbound has no TLS" {
		t.Errorf("convertible %v", p.convertible())
	}
	result, _ := ParseSingBoxConfig(`{"outbounds":[{"type":"socks","tag":"a","server":"s.example","server_port":1080,"tls":{"enabled":true}},
		{"type":"shadowsocks","tag":"b","server":"s.example","server_port":8388,"method":"aes-128-gcm","password":"p","tls":{"enabled":true}},
		{"type":"socks","tag":"c","server":"s.example","server_port":1080}]}`)
	if len(result.Nodes) != 1 || result.Nodes[0].Name != "c" || result.Skipped != 2 {
		t.Errorf("sing-box nodes %+v, skipped %d", result.Nodes, result.Skipped)
	}
}

// QUIC protocols take standard TLS: a uTLS fingerprint is dropped,
// REALITY refused.
func TestQUICProtocolsStandardTLS(t *testing.T) {
	byTag, skipped := outboundsByTag(t, `proxies:
  - {name: hy2, type: hysteria2, server: h.example, port: 443, password: pw, sni: h.example, client-fingerprint: chrome}
  - {name: tuic, type: tuic, server: t.example, port: 443, uuid: 2dd61d93-75d8-4da4-ac0e-6aece7eac365, password: pw, client-fingerprint: safari}
  - {name: hy, type: hysteria, server: y.example, port: 443, auth-str: a, up: 10, down: 50, client-fingerprint: chrome}
`)
	if skipped != 0 || len(byTag) != 3 {
		t.Fatalf("skipped %d, %v", skipped, byTag)
	}
	for tag, o := range byTag {
		tls := tlsBlock(o)
		if tls["enabled"] != true || tls["utls"] != nil || tls["reality"] != nil {
			t.Errorf("%s tls %v", tag, tls)
		}
	}
	p := &proxy{Type: "hysteria2", Host: "h", Port: 443, Password: "p", RealityKey: "k"}
	if p.convertible() != errQUICReality {
		t.Errorf("hysteria2 REALITY: %v", p.convertible())
	}
	result, _ := ParseSingBoxConfig(`{"outbounds":[
		{"type":"hysteria2","tag":"utls","server":"h.example","server_port":443,"password":"p","tls":{"enabled":true,"utls":{"enabled":true,"fingerprint":"chrome"}}},
		{"type":"tuic","tag":"reality","server":"t.example","server_port":443,"uuid":"u","tls":{"enabled":true,"reality":{"enabled":true,"public_key":"k"}}}]}`)
	if len(result.Nodes) != 1 || result.Skipped != 1 {
		t.Fatalf("nodes %+v, skipped %d", result.Nodes, result.Skipped)
	}
	if f := result.Nodes[0].Fields; f["tls.enabled"] != true || f["tls.utls.enabled"] != nil || f["tls.utls.fingerprint"] != nil {
		t.Errorf("hysteria2 fields %v", f)
	}
}

// Hysteria's port hopping stands in for server_port.
func TestHysteriaHoppingWithoutPort(t *testing.T) {
	byTag, skipped := outboundsByTag(t, `proxies:
  - {name: hop, type: hysteria2, server: h.example, ports: 20000-30000, password: pw}
  - {name: none, type: hysteria2, server: h.example, password: pw}
`)
	o := byTag["hop"]
	if skipped != 1 || o == nil || o["server_port"] != nil {
		t.Fatalf("skipped %d, hop %v", skipped, o)
	}
	if ports, _ := o["server_ports"].([]any); len(ports) != 1 || ports[0] != "20000:30000" {
		t.Errorf("server_ports %v", o["server_ports"])
	}
	result, _ := ParseSingBoxConfig(`{"outbounds":[{"type":"hysteria","server":"h.example","server_ports":["20000:30000"],"tls":{"enabled":true}},
		{"type":"hysteria","server":"h.example","tls":{"enabled":true}}]}`)
	if len(result.Nodes) != 1 || result.Skipped != 1 || result.Nodes[0].Name != "h.example" || result.Nodes[0].Fields["server_port"] != nil {
		t.Errorf("nodes %+v, skipped %d", result.Nodes, result.Skipped)
	}
}

// coreCases are bodies whose outbounds the Kiko core must accept, with
// the number of nodes each must refuse.
var coreCases = []struct {
	name    string
	body    string
	skipped int
}{
	{"clash", `proxies:
  - {name: socks-tls, type: socks5, server: s.example, port: 1080, username: u, password: p, tls: true}
  - {name: socks, type: socks5, server: s.example, port: 1080, username: u, password: p}
  - {name: http-tls, type: http, server: h.example, port: 443, username: u, password: p, tls: true, sni: h.example, client-fingerprint: chrome}
  - {name: http, type: http, server: h.example, port: 8080}
  - {name: hy2-fp, type: hysteria2, server: h.example, port: 443, password: pw, sni: h.example, client-fingerprint: chrome}
  - {name: hy2-hop, type: hysteria2, server: h.example, ports: 20000-30000, password: pw}
  - {name: tuic-fp, type: tuic, server: t.example, port: 443, uuid: 2dd61d93-75d8-4da4-ac0e-6aece7eac365, password: pw, client-fingerprint: safari}
  - {name: hy-fp, type: hysteria, server: y.example, port: 443, auth-str: a, up: 10, down: 50, client-fingerprint: chrome}
  - {name: hy-hop, type: hysteria, server: y.example, ports: 20000-30000, auth-str: a, up: 10, down: 50}
  - {name: vmess-quic, type: vmess, server: v.example, port: 443, uuid: 2dd61d93-75d8-4da4-ac0e-6aece7eac365, alterId: 0, cipher: auto, network: quic, client-fingerprint: chrome}
  - {name: vless-quic-reality, type: vless, server: v.example, port: 443, uuid: 2dd61d93-75d8-4da4-ac0e-6aece7eac365, network: quic, reality-opts: {public-key: jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0}}
  - {name: vless-reality, type: vless, server: v.example, port: 443, uuid: 2dd61d93-75d8-4da4-ac0e-6aece7eac365, servername: www.example.com, reality-opts: {public-key: jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0, short-id: ab}}
  - {name: trojan-ws, type: trojan, server: t.example, port: 443, password: pw, network: ws, ws-opts: {path: /ws, headers: {Host: cdn.example}}}
`, 2},
	{"links", strings.Join([]string{
		"hy2://pw@h.example:443?sni=h.example&insecure=1#hy2",
		"tuic://2dd61d93-75d8-4da4-ac0e-6aece7eac365:pw@t.example:443?sni=t.example&congestion_control=bbr#tuic",
		"hysteria://y.example:443?auth=a&peer=y.example&upmbps=10&downmbps=50#hy",
		"vless://2dd61d93-75d8-4da4-ac0e-6aece7eac365@v.example:443?type=quic&security=tls&sni=v.example&fp=chrome#vless-quic",
		"vless://2dd61d93-75d8-4da4-ac0e-6aece7eac365@v.example:443?type=quic&security=none#vless-quic-plain",
		"vless://2dd61d93-75d8-4da4-ac0e-6aece7eac365@v.example:443?type=http&path=/h2&host=a.example&security=tls#vless-h2",
		"vless://2dd61d93-75d8-4da4-ac0e-6aece7eac365@v.example:443?type=httpupgrade&path=/hu&host=a.example&security=tls#vless-hu",
		"socks5://u:p@s.example:1080#socks",
		"https://u:p@h.example:443#https",
	}, "\n"), 0},
}

// TestCoreAcceptsOutbounds runs the Kiko core's sing-box check on each
// converted outbound. KIKO_SINGBOX names the core binary; without it the
// test is skipped.
func TestCoreAcceptsOutbounds(t *testing.T) {
	core := os.Getenv("KIKO_SINGBOX")
	if core == "" {
		t.Skip("KIKO_SINGBOX is not set")
	}
	dir := t.TempDir()
	check := func(name string, raw []byte) ([]byte, error) {
		file := filepath.Join(dir, name+".json")
		if err := os.WriteFile(file, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return exec.Command(core, "check", "-c", file).CombinedOutput()
	}
	// The core refuses what the converter refuses or fixes.
	for name, refused := range map[string]string{
		"socks-tls":         `{"outbounds":[{"type":"socks","tag":"a","server":"s.example","server_port":1080,"tls":{"enabled":true}}]}`,
		"vmess-quic-no-tls": `{"outbounds":[{"type":"vmess","tag":"a","server":"v.example","server_port":443,"uuid":"2dd61d93-75d8-4da4-ac0e-6aece7eac365","transport":{"type":"quic"}}]}`,
	} {
		if out, err := check(name, []byte(refused)); err == nil {
			t.Errorf("the core accepts %s\n%s", name, out)
		}
	}
	for _, c := range coreCases {
		list, skipped, err := Outbounds(c.body)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if skipped != c.skipped {
			t.Errorf("%s: skipped %d, want %d", c.name, skipped, c.skipped)
		}
		for i, o := range list {
			raw, err := json.Marshal(map[string]any{"outbounds": []any{o}})
			if err != nil {
				t.Fatal(err)
			}
			if out, err := check(c.name+"-"+itoa(i), raw); err != nil {
				t.Errorf("%s %v: %v\n%s\n%s", c.name, o["tag"], err, out, raw)
			}
			// The core only refuses uTLS and REALITY over QUIC when it
			// dials, which check does not do.
			typ, _ := o["type"].(string)
			transport, _ := o["transport"].(map[string]any)
			if tls := tlsBlock(o); (quicType(typ) || transport["type"] == "quic") && (tls["utls"] != nil || tls["reality"] != nil) {
				t.Errorf("%s %v: QUIC with %v", c.name, o["tag"], tls)
			}
		}
	}
}

// Subscriptions bring no WireGuard and no endpoints: they are ignored,
// neither nodes nor skipped. A pasted WireGuard link is refused.
func TestNoWireGuard(t *testing.T) {
	ss := "ss://" + b64("aes-256-gcm:pw") + "@ss.example:8388#SS"
	singBox := `{"outbounds":[{"type":"wireguard","tag":"wg","local_address":["10.0.0.2/32"],"private_key":"k",
		"peers":[{"server":"wg.example","server_port":51820,"public_key":"p"}]},
		{"type":"shadowsocks","tag":"SS","server":"ss.example","server_port":8388,"method":"aes-256-gcm","password":"pw"}],
		"endpoints":[{"type":"wireguard","tag":"wg-ep","address":["10.0.0.2/32"],"private_key":"k","peers":[{"address":"wg.example","port":51820,"public_key":"p"}]},
		{"type":"tailscale","tag":"ts"}]}`
	bodies := map[string]string{
		"clash": "proxies:\n  - {name: wg, type: wireguard, server: wg.example, port: 51820, ip: 10.0.0.2, private-key: pk, public-key: pub}\n" +
			"  - {name: SS, type: ss, server: ss.example, port: 8388, cipher: aes-256-gcm, password: pw}\n",
		"links":   "wireguard://pk@wg.example:51820?publickey=pub&address=10.0.0.2/32#WG\nwg://pk@wg.example:51820?publickey=pub#WG2\n" + ss,
		"base64":  b64("wireguard://pk@wg.example:51820?publickey=pub#WG\n" + ss),
		"singbox": singBox,
	}
	for name, body := range bodies {
		list, skipped, err := Outbounds(body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(list) != 1 || list[0]["tag"] != "SS" || skipped != 0 {
			t.Errorf("%s: outbounds %v, skipped %d", name, list, skipped)
		}
		conv, _ := Convert(body)
		if strings.Contains(conv.Config, "wireguard") || strings.Contains(conv.Config, "endpoints") {
			t.Errorf("%s: config %s", name, conv.Config)
		}
		result, _ := ParseSingBoxConfig(conv.Config)
		if len(result.Nodes) != 1 || result.Skipped != 0 {
			t.Errorf("%s: nodes %+v, skipped %d", name, result.Nodes, result.Skipped)
		}
	}
	for name, body := range map[string]string{"links": bodies["links"], "base64": bodies["base64"], "singbox": singBox} {
		if r := ParseSubscription(body); len(r.Nodes) != 1 || r.Skipped != 0 {
			t.Errorf("ParseSubscription %s: %+v", name, r)
		}
	}
	for _, link := range []string{"wireguard://pk@wg.example:51820?publickey=pub#WG", "wg://pk@wg.example:51820#WG"} {
		if _, err := LinkOutbound(link); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("LinkOutbound(%s): %v", link, err)
		}
		if _, ok := ParseLink(link); ok {
			t.Errorf("ParseLink(%s) reads it", link)
		}
	}
}
