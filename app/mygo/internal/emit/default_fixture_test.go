package emit_test

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// The server's tests run the configuration of a new document through a real
// core; this keeps their copy of it current. KIKO_WRITE_FIXTURE=1 rewrites
// it.
func TestDefaultConfigFixture(t *testing.T) {
	const fixture = "../../../testdata/default-config.json"
	result := emit.Emit(model.EmptyDoc("darwin"), emit.Options{})
	if len(result.Errors) != 0 {
		t.Fatal(result.Errors)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, result.JSON, "", "  "); err != nil {
		t.Fatal(err)
	}
	// Identifiers are new in every document.
	got := regexp.MustCompile(`\b(dns|rg|in|out)-[A-Za-z0-9_-]{6,}`).ReplaceAll(append(bytes.TrimSpace(out.Bytes()), '\n'), []byte("$1-fixed"))
	if os.Getenv("KIKO_WRITE_FIXTURE") != "" {
		if err := os.WriteFile(fixture, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(fixture)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the default configuration changed; run with KIKO_WRITE_FIXTURE=1 (%v)\n%s", err, got)
	}
}
