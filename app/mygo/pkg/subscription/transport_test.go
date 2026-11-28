package subscription

import (
	"encoding/json"
	"testing"
)

func vmessLink(t *testing.T, j map[string]any) string {
	t.Helper()
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	return "vmess://" + b64(string(b))
}

// An h2 transport with several hosts: TLS names the first.
func TestVmessH2HostsSNI(t *testing.T) {
	link := vmessLink(t, map[string]any{"v": "2", "ps": "h2", "add": "v.example", "port": "443",
		"id": "b831381d-6324-4d53-ad4f-8cda48b30811", "aid": "0", "net": "h2", "host": "a.example, b.example",
		"path": "/h2", "tls": "tls"})
	n := mustLink(t, link)
	if n.Fields["tls.server_name"] != "a.example" {
		t.Errorf("link SNI %v", n.Fields["tls.server_name"])
	}
	o, err := LinkOutbound(link)
	if err != nil {
		t.Fatal(err)
	}
	tls, _ := o["tls"].(map[string]any)
	tr, _ := o["transport"].(map[string]any)
	if tls["server_name"] != "a.example" || len(tr["host"].([]any)) != 2 {
		t.Errorf("outbound tls %v transport %v", tls, tr)
	}
	v := mustLink(t, "vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=http&host=a.example,b.example&security=tls#V")
	if v.Fields["tls.server_name"] != "a.example" {
		t.Errorf("vless SNI %v", v.Fields["tls.server_name"])
	}
}

// Transports sing-box lacks are refused, not read as tcp.
func TestTransportsSingBoxLacks(t *testing.T) {
	links := []string{
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=xhttp&path=%2Fx&security=tls#X",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=splithttp&security=tls#S",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=kcp#K",
		"trojan://pw@t.example:443?type=xhttp#T",
	}
	for _, net := range []string{"kcp", "xhttp", "splithttp"} {
		links = append(links, vmessLink(t, map[string]any{"v": "2", "ps": net, "add": "v.example", "port": "443",
			"id": "b831381d-6324-4d53-ad4f-8cda48b30811", "aid": "0", "net": net}))
	}
	for _, link := range links {
		if n, ok := ParseLink(link); ok {
			t.Errorf("%s parsed: %+v", link, n.Fields)
		}
		if o, err := LinkOutbound(link); err == nil {
			t.Errorf("%s converted: %v", link, o)
		}
	}
	for _, link := range []string{
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=tcp#T",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=raw#R",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443#none",
		vmessLink(t, map[string]any{"v": "2", "add": "v.example", "port": "443", "id": "b831381d-6324-4d53-ad4f-8cda48b30811", "net": "tcp"}),
		vmessLink(t, map[string]any{"v": "2", "add": "v.example", "port": "443", "id": "b831381d-6324-4d53-ad4f-8cda48b30811"}),
	} {
		o, err := LinkOutbound(link)
		if err != nil {
			t.Errorf("%s: %v", link, err)
		} else if _, ok := o["transport"]; ok {
			t.Errorf("%s: transport %v", link, o["transport"])
		}
	}
	outs, skipped, err := Outbounds("proxies:\n" +
		"  - {name: a, type: vless, server: v.example, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, network: xhttp}\n" +
		"  - {name: b, type: vmess, server: v.example, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, alterId: 0, cipher: auto, network: kcp}\n" +
		"  - {name: c, type: vmess, server: v.example, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, alterId: 0, cipher: auto, network: ws}\n")
	if err != nil || len(outs) != 1 || outs[0]["tag"] != "c" || skipped != 2 {
		t.Errorf("clash: %v skipped %d %v", outs, skipped, err)
	}
}

// V2Ray's QUIC transport: sing-box's quic transport, always with TLS.
func TestQUICTransport(t *testing.T) {
	const id = "b831381d-6324-4d53-ad4f-8cda48b30811"
	for _, c := range []struct {
		link     string
		sni      string
		insecure bool
	}{
		{"vless://" + id + "@v.example:443?type=quic&security=tls&sni=s.example#V", "s.example", false},
		{"vless://" + id + "@v.example:443?type=quic&security=tls&sni=s.example&fp=chrome#V", "s.example", false},
		{"vless://" + id + "@v.example:443?type=quic&quicSecurity=none&headerType=none&security=tls#V", "v.example", false},
		{"trojan://pw@t.example:443?type=quic&sni=s.example#T", "s.example", false},
		{"vmess://" + b64(`{"v":"2","ps":"q","add":"v.example","port":"443","id":"`+id+`","aid":"0","net":"quic","type":"none","host":"none","path":"","tls":"tls","sni":"s.example"}`), "s.example", false},
		{"vmess://" + b64(`{"v":"2","ps":"q","add":"v.example","port":"443","id":"`+id+`","net":"quic","host":"none","tls":"tls","fp":"chrome"}`), "v.example", false},
		// No TLS in the link: V2Ray's internal name, unverified.
		{"vless://" + id + "@v.example:443?type=quic&security=none#V", "quic.internal.v2fly.org", true},
		{"vmess://" + b64(`{"v":"2","add":"v.example","port":"443","id":"`+id+`","net":"quic"}`), "quic.internal.v2fly.org", true},
	} {
		n := mustLink(t, c.link)
		if n.Fields["transport.type"] != "quic" || n.Fields["tls.enabled"] != true || n.Fields["tls.server_name"] != c.sni ||
			n.Fields["tls.utls.enabled"] != nil {
			t.Errorf("%s: fields %v", c.link, n.Fields)
		}
		o, err := LinkOutbound(c.link)
		if err != nil {
			t.Errorf("%s: %v", c.link, err)
			continue
		}
		tr, _ := o["transport"].(map[string]any)
		tls, _ := o["tls"].(map[string]any)
		if len(tr) != 1 || tr["type"] != "quic" {
			t.Errorf("%s: transport %v", c.link, o["transport"])
		}
		if tls["enabled"] != true || tls["server_name"] != c.sni || (tls["insecure"] == true) != c.insecure || tls["utls"] != nil {
			t.Errorf("%s: tls %v", c.link, tls)
		}
	}
	// V2Ray's own QUIC encryption and header obfuscation: sing-box has neither.
	for _, link := range []string{
		"vless://" + id + "@v.example:443?type=quic&quicSecurity=aes-128-gcm&key=k&security=tls#V",
		"vless://" + id + "@v.example:443?type=quic&headerType=wechat-video&security=tls#V",
		// REALITY: QUIC cannot carry it.
		"vless://" + id + "@v.example:443?type=quic&security=reality&pbk=k#V",
		"vmess://" + b64(`{"v":"2","add":"v.example","port":"443","id":"`+id+`","net":"quic","host":"chacha20-poly1305","path":"k","tls":"tls"}`),
		"vmess://" + b64(`{"v":"2","add":"v.example","port":"443","id":"`+id+`","net":"quic","type":"srtp","tls":"tls"}`),
	} {
		if n, ok := ParseLink(link); ok {
			t.Errorf("%s parsed: %+v", link, n.Fields)
		}
		if o, err := LinkOutbound(link); err == nil {
			t.Errorf("%s converted: %v", link, o)
		}
	}
	// A Clash proxy whose network is quic.
	outs, skipped, err := Outbounds("proxies:\n" +
		"  - {name: a, type: vmess, server: v.example, port: 443, uuid: " + id + ", alterId: 0, cipher: auto, network: quic, tls: true, servername: s.example, client-fingerprint: chrome}\n" +
		"  - {name: b, type: vless, server: v.example, port: 443, uuid: " + id + ", network: quic}\n" +
		"  - {name: c, type: vless, server: v.example, port: 443, uuid: " + id + ", network: quic, reality-opts: {public-key: k}}\n")
	if err != nil || skipped != 1 || len(outs) != 2 {
		t.Fatalf("clash: %v skipped %d %v", outs, skipped, err)
	}
	for i, sni := range []string{"s.example", "quic.internal.v2fly.org"} {
		tr, _ := outs[i]["transport"].(map[string]any)
		tls, _ := outs[i]["tls"].(map[string]any)
		if tr["type"] != "quic" || tls["enabled"] != true || tls["server_name"] != sni || tls["utls"] != nil {
			t.Errorf("clash %d: transport %v tls %v", i, tr, tls)
		}
	}
	// The link written back keeps the transport.
	n := mustLink(t, "vless://"+id+"@v.example:443?type=quic&security=tls&sni=s.example#V")
	link, ok := FormatOutboundLink("vless", "V", n.Fields)
	if back := mustLink(t, link); !ok || back.Fields["transport.type"] != "quic" || back.Fields["tls.server_name"] != "s.example" {
		t.Errorf("%s → %v", link, back.Fields)
	}
	n = mustLink(t, "vmess://"+b64(`{"v":"2","add":"v.example","port":"443","id":"`+id+`","net":"quic","tls":"tls","sni":"s.example"}`))
	link, ok = FormatOutboundLink("vmess", "M", n.Fields)
	if back := mustLink(t, link); !ok || back.Fields["transport.type"] != "quic" || back.Fields["tls.server_name"] != "s.example" {
		t.Errorf("%s → %v", link, back.Fields)
	}
}

// Shadowrocket's VLESS links name WebSocket obfs=websocket, its host
// obfsParam: no longer refused as a transport sing-box lacks.
func TestShadowrocketVlessWebSocket(t *testing.T) {
	link := "vless://" + b64("auto:b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443") +
		"?remarks=R&obfs=websocket&obfsParam=ws.example&path=/ws&tls=1&peer=s.example"
	n := mustLink(t, link)
	if n.Fields["transport.type"] != "ws" || n.Fields["transport.path"] != "/ws" || n.Fields["tls.server_name"] != "s.example" {
		t.Errorf("fields %v", n.Fields)
	}
	if h, _ := n.Fields["transport.headers"].(map[string]any); h["Host"] != "ws.example" {
		t.Errorf("headers %v", n.Fields["transport.headers"])
	}
	o, err := LinkOutbound(link)
	if tr, _ := o["transport"].(map[string]any); err != nil || tr["type"] != "ws" {
		t.Errorf("outbound %v %v", o, err)
	}
}
