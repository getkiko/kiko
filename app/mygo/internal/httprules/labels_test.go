package httprules

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

func TestRuleName(t *testing.T) {
	doc := &model.Doc{HTTPTools: &model.HTTPTools{Rewrites: &model.HTTPRewrites{
		URL:      []*model.URLRewrite{{ID: "u-ads", Name: "广告拦截", Pattern: "ads"}, {ID: "u-bad", Pattern: "("}},
		Headers:  []*model.HeaderRewrite{{ID: "h-cors", Name: "放开跨域"}},
		MapLocal: []*model.MapLocal{{ID: "m-cfg", Name: "本地配置"}},
		Body:     []*model.BodyRewrite{{ID: "b-x", Pattern: "^/x$"}},
	}}}
	for id, want := range map[string]string{"u-ads": "广告拦截", "h-cors": "放开跨域", "m-cfg": "本地配置", "u-bad": "(", "b-x": "^/x$", "gone": "gone", "": ""} {
		if got := RuleName(doc, id); got != want {
			t.Errorf("%q: %q", id, got)
		}
	}
	if RuleName(nil, "x") != "x" {
		t.Error("nil document")
	}
}

func TestFindScript(t *testing.T) {
	doc := &model.Doc{HTTPTools: &model.HTTPTools{Scripts: []*model.HTTPScript{nil, {ID: "s1", Tag: "fix"}, {ID: "s2"}}}}
	if s := FindScript(doc, "fix"); s == nil || s.ID != "s1" {
		t.Errorf("by tag: %+v", s)
	}
	if s := FindScript(doc, "s2"); s == nil || s.ID != "s2" {
		t.Errorf("by ID: %+v", s)
	}
	if FindScript(doc, "") != nil || FindScript(doc, "gone") != nil || FindScript(nil, "fix") != nil {
		t.Error("found what is not there")
	}
}
