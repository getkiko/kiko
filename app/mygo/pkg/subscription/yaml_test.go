package subscription

import (
	"testing"
	"time"
)

// within fails the test when f does not return in time: a malformed flow
// collection once kept the parser looping forever.
func within(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatal("did not return")
	}
}

func TestYAMLMismatchedFlowBrackets(t *testing.T) {
	for _, src := range []string{
		"proxies:\n  - {a: [b}\n",
		"proxies:\n  - {name: a, typ\te: ss, server: 1.2.3.4, port: 1\xa2 cipher: aes-128-gcm, pa[]ssword: p}\n",
		"a: [b}\n",
		"a: {b]\n",
		"a: [b c d\n",
		"a: {, b: 1}\n",
		"a: [, 1]\n",
	} {
		within(t, 2*time.Second, func() {
			if _, err := parseYAML(src); err == nil {
				t.Errorf("%q parses", src)
			}
		})
		within(t, 2*time.Second, func() { Outbounds(src) })
	}
}

func TestYAMLFlowStillParses(t *testing.T) {
	v, err := parseYAML("a: {b: 1, c: [x, {d: y}], e: }\nf: [1, 2,]\ng: {}\nh: []\n")
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if b := m["a"].(map[string]any); b["b"] != yamlPlain("1") || len(b["c"].([]any)) != 2 || b["e"] != nil {
		t.Errorf("a = %#v", m["a"])
	}
	if l := m["f"].([]any); len(l) != 2 {
		t.Errorf("f = %#v", m["f"])
	}
}
