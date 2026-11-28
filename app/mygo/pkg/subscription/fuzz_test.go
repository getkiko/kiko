package subscription

import (
	"testing"
	"time"
)

// FuzzConvert feeds arbitrary bodies to the subscription readers, which
// must return (with nodes or an error) and never hang or panic.
func FuzzConvert(f *testing.F) {
	for _, seed := range []string{
		"proxies:\n  - {a: [b}\n",
		"proxies:\n  - {name: a, typ\te: ss, server: 1.2.3.4, port: 1\xa2 cipher: aes-128-gcm, pa[]ssword: p}\n",
		"proxies:\n  - {name: a, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: p}\n",
		"proxies:\n  - name: b\n    type: trojan\n    server: h\n    port: 443\n    password: p\n",
		"ss://YWVzLTEyOC1nY206cA@1.2.3.4:8388#a\n",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@v.example:443?type=quic&security=tls#q\n",
		`{"outbounds":[{"type":"shadowsocks","tag":"a","server":"h","server_port":1,"method":"aes-128-gcm","password":"p"}]}`,
		`{"version":1,"servers":[{"server":"h","server_port":1,"method":"aes-128-gcm","password":"p"}]}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body string) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			Outbounds(body)
			ParseSubscription(body)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q did not return", body)
		}
	})
}
