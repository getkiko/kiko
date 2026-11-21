package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The API says its messages in the language the app asks for, and leaves
// the user's data as it is.
func TestTranslateResponses(t *testing.T) {
	h := translateResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			writeJSON(w, 409, map[string]any{"error": "The core is not running", "tag": "The core is not running"})
		case "/text":
			http.Error(w, "Private network addresses are not allowed", 403)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: runtime\ndata: {\"lastError\":\"The core is not running\"}\n\n")
		}
	}))
	get := func(path, lang string) string {
		r := httptest.NewRequest("GET", path, nil)
		if lang != "" {
			r.Header.Set("Accept-Language", lang)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	if body := get("/json", "zh-Hans"); !strings.Contains(body, `"error":"核心未运行"`) || !strings.Contains(body, `"tag":"The core is not running"`) {
		t.Errorf("json: %s", body)
	}
	if body := get("/json", "en"); !strings.Contains(body, `"error":"The core is not running"`) {
		t.Errorf("json in English: %s", body)
	}
	if body := get("/text", "zh-TW"); strings.TrimSpace(body) != "不允許存取內網位址" {
		t.Errorf("text: %q", body)
	}
	if body := get("/events", "zh-Hans"); !strings.Contains(body, `"lastError":"核心未运行"`) || !strings.HasPrefix(body, "event: runtime\n") {
		t.Errorf("events: %q", body)
	}
}
