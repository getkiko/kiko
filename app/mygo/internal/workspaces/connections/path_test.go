package connections

import (
	"reflect"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"
)

// The path runs in traffic order, from this device outward: the detours
// the outbound dials through (a detour group after its chosen member),
// the outbound, then the groups that chose it.
func TestConnectionPath(t *testing.T) {
	conn := &api.Connection{Outbound: "自选", ChainList: []string{"自选", "马来西亚服务器"}}
	detours := map[string]string{"马来西亚服务器": "香港组", "香港 01": "上海中转", "无关": "x"}
	selected := map[string]string{"香港组": "香港 01", "自选": "马来西亚服务器"}
	want := []hop{{"上海中转", hopDetour}, {"香港 01", hopDetour}, {"香港组", hopDetour}, {"马来西亚服务器", hopOutbound}, {"自选", hopGroup}}
	if got := connectionPath(conn, detours, selected); !reflect.DeepEqual(got, want) {
		t.Fatalf("path %v", got)
	}
	if got := pathText(want); got != "上海中转 → 香港 01 → 香港组 → 马来西亚服务器 → 自选" {
		t.Fatalf("text %q", got)
	}
	if got := pathDetail(want[2:]); got != "香港组（前置代理） → 马来西亚服务器 → 自选（策略组）" {
		t.Fatalf("detail %q", got)
	}

	// A chain of several hops runs through copies, shown as their hops.
	chained := map[string]string{"X": "C ⛓1", "C ⛓1": "B ⛓1", "B ⛓1": "A", "C": "Z"}
	if got := pathText(connectionPath(&api.Connection{Outbound: "X", ChainList: []string{"X"}}, chained, nil)); got != "A → B → C → X" {
		t.Fatalf("copies %q", got)
	}

	// A server C with the chain [A, B] chosen by the group G: the detours
	// are C's, not G's.
	server := map[string]string{"G": "Z", "C": "B ⛓1", "B ⛓1": "A"}
	if got := pathDetail(connectionPath(&api.Connection{Outbound: "G", ChainList: []string{"G", "C"}}, server, nil)); got != "A（前置代理） → B（前置代理） → C → G（策略组）" {
		t.Fatalf("server chain %q", got)
	}
	// A virtual machine's shadow of its exit through its hop, by the
	// exit's name (tagNamer.path).
	vm := map[string]string{"⇢out_v 香港 01": "Mega"}
	vmConn := &api.Connection{Outbound: "⇢out_v 香港 01", ChainList: []string{"⇢out_v 香港 01"}}
	if got := pathDetail((tagNamer{}).path(connectionPath(vmConn, vm, nil))); got != "Mega（前置代理） → 香港 01" {
		t.Fatalf("vm %q", got)
	}

	// Without detours it is the chain the server sends, the other way.
	if got := chainName(conn); got != "马来西亚服务器 → 自选" {
		t.Fatalf("chain %q", got)
	}
	// A loop of detours stops where it returns.
	loop := map[string]string{"a": "b", "b": "a"}
	if got := pathText(connectionPath(&api.Connection{Outbound: "a", ChainList: []string{"a"}}, loop, nil)); got != "b → a" {
		t.Fatalf("loop %q", got)
	}
	// No chain falls back to the outbound; refused connections have none.
	if got := chainName(&api.Connection{Outbound: "直连"}); got != "直连" {
		t.Fatalf("outbound only %q", got)
	}
	if got := chainName(&api.Connection{}); got != "—" {
		t.Fatalf("empty %q", got)
	}
	if got := chainName(&api.Connection{RejectCount: 1, Outbound: "x"}); got != "拒绝" {
		t.Fatalf("rejected %q", got)
	}
}
