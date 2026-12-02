package exits

import "testing"

// A virtual machine's shadow tests its exit; other names are themselves.
func TestExitName(t *testing.T) {
	for in, want := range map[string]string{"⇢out_v 香港 01": "香港 01", "香港 01": "香港 01", "": ""} {
		if got := ExitName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if LastHop("自选", "⇢out_v 香港 01") != "⇢out_v 香港 01" || ExitName(LastHop("自选", "⇢out_v 香港 01")) != "香港 01" {
		t.Error("a connection's chain")
	}
}
