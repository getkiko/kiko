package main

import "testing"

// The cases of the console's TestShadowCodec (model): a shadow's tag
// shows as the exit's tag it holds, alone and in a text; other text,
// exits with & < > " \ and a lone mark stay as they are.
func TestShadowTags(t *testing.T) {
	for in, want := range map[string]string{
		"⇢out_v1 香港 01":                            "香港 01",
		"inbound=[vm-a] => route(⇢out_v1 香港 01)":   "inbound=[vm-a] => route(香港 01)",
		"⇢out_v1 香港 01 → ⇢out_v2 A&B <\"x\"> \\ y": "香港 01 → A&B <\"x\"> \\ y",
		"⇢ 香港":    "⇢ 香港",
		"香港 01 ⇢": "香港 01 ⇢",
		"plain":   "plain",
	} {
		if got := shownTags(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
