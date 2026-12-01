package connections

import (
	"slices"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/testkit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// consoleMenus are the row, More and DNS More menus the console shows.
func consoleMenus(t *testing.T) map[string][]string {
	h := newHarness(t, func(*testkit.Server) {})
	tt := h.tt
	h.w.conn.setMode(groupNone)
	testkit.UntilText(t, tt, "mtalk.google.com")
	menus := map[string][]string{}
	if err := tt.RightClick("mtalk.google.com"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	menus["row"] = tt.Menu()
	tt.CloseMenu()
	h.click(t, locales.CommonMoreActions())
	tt.Frame()
	menus["more"] = tt.Menu()
	tt.CloseMenu()
	h.click(t, locales.ConnViewDnsQueries())
	testkit.UntilText(t, tt, "example.org")
	h.click(t, locales.ConnDnsMoreActions())
	tt.Frame()
	menus["dns-more"] = tt.Menu()
	tt.CloseMenu()
	return menus
}

// The console's menus stay as they were before the page learned to leave
// out what a host lacks: the console shows every page.
func TestConsoleMenusUnchanged(t *testing.T) {
	want := map[string][]string{
		"row": {"只看此进程（Google Chrome Helper）", "只看此源地址（172.18.0.1）", "只看此出站（美国板瓦）", "只看此 App（Google Chrome 的全部进程）",
			"只看此进程（PID 100）", "-", "查看进程详情", "查看此进程的用量", "查看此域名的用量", "-", "添加到规则", "复制", "-", "关闭连接"},
		"more":     {"导出全部历史", "导出当前筛选结果", "-", "关闭全部连接", "关闭当前列表连接", "清空记录"},
		"dns-more": {"导出 DNS 查询", "-", "清空 DNS 历史"},
	}
	for name, got := range consoleMenus(t) {
		if !slices.Equal(got, want[name]) {
			t.Errorf("%s menu %q, want %q", name, got, want[name])
		}
	}
}
