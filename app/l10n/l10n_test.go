package l10n

import "testing"

func TestTranslate(t *testing.T) {
	for _, c := range []struct{ text, lang, want string }{
		{"The core is not running", "zh-Hans", "核心未运行"},
		{"The core is not running", "zh-Hant", "核心未執行"},
		{"The core is not running", "", "The core is not running"},
		{"The core is not running", "de", "The core is not running"},
		// A format, its value translated in turn.
		{"Failed to connect to the core: The core is not running", "zh-Hans", "连接核心失败: 核心未运行"},
		// Two values, the second a user's name kept.
		{"Failed to read DHCP lease /var/lib/x: permission denied", "zh-Hans", "读取 DHCP 租约失败：/var/lib/x：permission denied"},
		{"Overrides of rule set “geoip-cn” changed; core restart required", "zh-Hant", "規則集「geoip-cn」的覆寫設定有變更，需要重新啟動核心"},
		// Not a message: as it is.
		{"dial tcp 1.2.3.4:443: i/o timeout", "zh-Hans", "dial tcp 1.2.3.4:443: i/o timeout"},
		// Too short a format to match inside another text.
		{"(timeout)", "zh-Hans", "(timeout)"},
		{"Authentication failed or permission denied: no write permission", "zh-Hans", "认证失败或没有权限：没有写入权限"},
		{"The bucket is in the us-east-1 region; change the region to us-east-1", "zh-Hant", "儲存貯體位於 us-east-1 區域，請把 Region 改為 us-east-1"},
		{"/", "zh-Hans", "/"},
	} {
		if got := Translate(c.text, c.lang); got != c.want {
			t.Errorf("Translate(%q, %q) = %q, want %q", c.text, c.lang, got, c.want)
		}
	}
}

func TestPreferred(t *testing.T) {
	for header, want := range map[string]string{
		"":                    "",
		"en":                  "",
		"zh-Hans":             "zh-Hans",
		"zh-CN,zh;q=0.9":      "zh-Hans",
		"zh-TW":               "zh-Hant",
		"zh-Hant-HK":          "zh-Hant",
		"de-DE,zh-Hans;q=0.8": "zh-Hans",
		"en-US,zh-Hans;q=0.8": "",
		"fr":                  "",
	} {
		if got := Preferred(header); got != want {
			t.Errorf("Preferred(%q) = %q, want %q", header, got, want)
		}
	}
}

// Every message's translations keep its verbs.
func TestCatalogVerbs(t *testing.T) {
	c := get()
	for _, tpl := range c.templates {
		n := len(verb.FindAllString(tpl.entry.EN, -1))
		for _, lang := range Languages {
			if m := len(verb.FindAllString(tpl.entry.in(lang), -1)); m != n {
				t.Errorf("%q in %s has %d verbs, want %d: %q", tpl.entry.EN, lang, m, n, tpl.entry.in(lang))
			}
		}
	}
}
