package schema

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Every message the package says has its English text.
func TestMessagesHaveEnglish(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`say\("([A-Za-z0-9]+)"`)
	used := map[string]bool{}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			used[m[1]] = true
		}
	}
	if len(used) < 40 {
		t.Fatalf("found %d messages", len(used))
	}
	for key := range used {
		if english[key] == "" {
			t.Errorf("%s has no English text", key)
		}
	}
	for key := range english {
		if !used[key] {
			t.Errorf("%s is never said", key)
		}
	}
}
