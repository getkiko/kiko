package subscription

import "testing"

func TestParseInfo(t *testing.T) {
	got := ParseInfo("upload=1024; download=2048; total=104857600; expire=1780000000")
	want := Traffic{Upload: 1024, Download: 2048, Total: 104857600, Expire: 1780000000}
	if got == nil || *got != want {
		t.Errorf("got %+v", got)
	}
	if ParseInfo("  ") != nil {
		t.Error("blank header parsed")
	}
	if got := ParseInfo("upload=-5; total=abc"); got == nil || got.Upload != 0 || got.Total != 0 {
		t.Errorf("invalid numbers %+v", got)
	}
}
