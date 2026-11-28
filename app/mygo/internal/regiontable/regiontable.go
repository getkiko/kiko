// Package regiontable is the node region table of a document without
// one: seven regions and the patterns of subscription info nodes, after
// FlClash's defaultFilters (GPL-3.0). Importing it makes it the default
// (model.SetDefaultRegions); the app does at start. It is apart from
// model, whose code is all Kiko's own (see app/mygo/pkg/LICENSE).
//
// Go's regexp (RE2) has no lookaround, so the table writes FlClash's
// (?<![a-z])hk(?![a-z]) as (?:^|[^a-z])hk(?:[^a-z]|$).
package regiontable

import (
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

func init() { model.SetDefaultRegions(Defaults) }

const (
	wordBefore = `(?:^|[^a-z])`
	wordAfter  = `(?:[^a-z]|$)`
)

func word(w string) string { return wordBefore + w + wordAfter }

// Defaults is the table, its names in the language the app shows.
func Defaults() *model.RegionSettings {
	return &model.RegionSettings{
		Regions: []model.Region{
			{ID: "hk", Label: locales.CountryHongKong(), Flag: "🇭🇰", Pattern: `(?i)🇭🇰|港|` + word("hk") + `|hong\s*kong`},
			{ID: "tw", Label: locales.CountryTaiwan(), Flag: "🇹🇼", Pattern: `(?i)🇹🇼|台湾|台灣|台北|新北|彰化|` + word("tw") + `|taiwan`},
			{ID: "jp", Label: locales.CountryJapan(), Flag: "🇯🇵", Pattern: `(?i)🇯🇵|日本|东京|東京|大阪|埼玉|` + word("jp") + `|japan|tokyo|osaka`},
			{ID: "sg", Label: locales.CountrySingapore(), Flag: "🇸🇬", Pattern: `(?i)🇸🇬|新加坡|狮城|獅城|` + word("sg") + `|singapore`},
			{ID: "us", Label: locales.CountryUnitedStates(), Flag: "🇺🇸", Pattern: `(?i)🇺🇸|美国|美國|美西|美东|美東|洛杉矶|圣何塞|西雅图|硅谷|纽约|` + word("usa?") + `|united\s*states`},
			{ID: "kr", Label: locales.CountrySouthKorea(), Flag: "🇰🇷", Pattern: `(?i)🇰🇷|韩国|韓國|首尔|首爾|` + word("kr") + `|korea|seoul`},
			{ID: "uk", Label: locales.CountryUnitedKingdom(), Flag: "🇬🇧", Pattern: `(?i)🇬🇧|英国|英國|伦敦|倫敦|` + word("(?:uk|gb)") + `|united\s*kingdom|britain|london`},
		},
		Info: []model.Region{
			{ID: "traffic", Label: locales.ModelRegionTrafficLeft(), Flag: "", Pattern: `(?i)剩余|剩餘|已用|流量\s*[:：]|traffic|remaining`},
			{ID: "expire", Label: locales.CommonExpiry(), Flag: "", Pattern: `(?i)到期|过期|過期|有效期|expir`},
			{ID: "reset", Label: locales.ModelRegionReset(), Flag: "", Pattern: `(?i)重置|reset`},
			{ID: "notice", Label: locales.ModelRegionNotice(), Flag: "", Pattern: `(?i)官网|官網|网址|網址|域名|公告|套餐|客服|群组|群組|频道|頻道|website|telegram|` + word("tg")},
		},
	}
}
