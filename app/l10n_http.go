package main

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"strings"

	"github.com/getkiko/kiko/app/l10n"
)

// messageKeys are the JSON fields whose strings are the server's
// messages: they are said in the language the app asks for. Other
// strings, as tags and names, are the user's data and stay as they are.
var messageKeys = map[string]bool{
	"error": true, "errors": true, "message": true, "reason": true, "warning": true, "warnings": true,
	"lastError": true, "lastExit": true, "mitmError": true, "failures": true, "closeReason": true,
}

// lockOp is the field of the write lock (with a holder) that names, as a
// message, what the holder is doing.
const lockOp, lockHolder = "op", "holder"

// messageMarks are messageKeys as they appear in a body: a body without
// any is written as it is, unread.
var messageMarks = func() [][]byte {
	out := [][]byte{[]byte(`"` + lockHolder + `"`)}
	for key := range messageKeys {
		out = append(out, []byte(`"`+key+`"`))
	}
	return out
}()

// translateResponses says the API's messages in the language of the
// request's Accept-Language, when it prefers Simplified or Traditional
// Chinese: the server writes them in English.
func translateResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := l10n.Preferred(r.Header.Get("Accept-Language"))
		if lang == "" || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		tw := &translatingWriter{ResponseWriter: w, lang: lang}
		next.ServeHTTP(tw, r)
		tw.finish()
	})
}

const (
	modeUndecided = iota
	modeBuffer    // JSON or text: kept until the handler returns
	modeEvents    // an event stream: each event as it is written
	modeLines     // JSON lines: each line as it is written
	modePass      // anything else, or too long to keep
)

// maxTranslated is the longest body kept to translate.
const maxTranslated = 4 << 20

type translatingWriter struct {
	http.ResponseWriter
	lang   string
	status int
	mode   int
	buf    bytes.Buffer
}

func (w *translatingWriter) WriteHeader(status int) {
	if w.mode != modeUndecided {
		return
	}
	w.status = status
	media, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
	download := strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Content-Encoding") != ""
	switch {
	case download:
		// A file to save, as an export, is the user's data: sent as it is.
		w.mode = modePass
	case media == "text/event-stream":
		w.mode = modeEvents
	case media == "application/x-ndjson":
		w.mode = modeLines
	case media == "application/json" || (media == "text/plain" && status >= 400):
		w.mode = modeBuffer
		return
	default:
		w.mode = modePass
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *translatingWriter) Write(p []byte) (int, error) {
	if w.mode == modeUndecided {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", http.DetectContentType(p))
		}
		w.WriteHeader(http.StatusOK)
	}
	switch w.mode {
	case modeBuffer:
		if w.buf.Len()+len(p) > maxTranslated {
			w.mode = modePass
			w.ResponseWriter.WriteHeader(w.status)
			if _, err := w.ResponseWriter.Write(w.buf.Bytes()); err != nil {
				return 0, err
			}
			w.buf.Reset()
			return w.ResponseWriter.Write(p)
		}
		return w.buf.Write(p)
	case modeEvents, modeLines:
		var out []byte
		if w.mode == modeLines {
			out = translateLines(p, w.lang)
		} else {
			out = translateEvents(p, w.lang)
		}
		if _, err := w.ResponseWriter.Write(out); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

// Flush sends what was written of an event stream; a kept body waits for
// the handler to return.
func (w *translatingWriter) Flush() {
	if w.mode == modeBuffer {
		return
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection.
func (w *translatingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// finish writes a kept body, translated, when the handler returns.
func (w *translatingWriter) finish() {
	if w.mode != modeBuffer {
		return
	}
	body := w.buf.Bytes()
	media, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if media == "application/json" {
		body = translateJSON(body, w.lang)
	} else {
		text := strings.TrimRight(string(body), "\n")
		body = []byte(l10n.Translate(text, w.lang) + string(body[len(text):]))
	}
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(body)
}

// translateJSON says the messages of a JSON body in lang; a body without
// them, or that does not parse, comes back as it is.
func translateJSON(body []byte, lang string) []byte {
	if !hasMessage(body) {
		return body
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return body
	}
	v = translateValue(v, false, lang)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return body
	}
	if !bytes.HasSuffix(body, []byte("\n")) {
		return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	}
	return out.Bytes()
}

func hasMessage(body []byte) bool {
	for _, mark := range messageMarks {
		if bytes.Contains(body, mark) {
			return true
		}
	}
	return false
}

// translateValue translates the strings of v that are messages: those of
// a message field, alone or in a list.
func translateValue(v any, message bool, lang string) any {
	switch x := v.(type) {
	case string:
		if message {
			return l10n.Translate(x, lang)
		}
	case []any:
		for i := range x {
			x[i] = translateValue(x[i], message, lang)
		}
	case map[string]any:
		_, held := x[lockHolder]
		for k, e := range x {
			x[k] = translateValue(e, messageKeys[k] || (held && k == lockOp), lang)
		}
	}
	return v
}

// translateEvents translates the data lines of server-sent events.
func translateEvents(p []byte, lang string) []byte {
	if !hasMessage(p) {
		return p
	}
	lines := bytes.Split(p, []byte("\n"))
	for i, line := range lines {
		if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			lines[i] = append([]byte("data: "), translateJSON(data, lang)...)
		}
	}
	return bytes.Join(lines, []byte("\n"))
}

// translateLines translates the lines of a JSON lines stream.
func translateLines(p []byte, lang string) []byte {
	if !hasMessage(p) {
		return p
	}
	lines := bytes.Split(p, []byte("\n"))
	for i, line := range lines {
		if len(bytes.TrimSpace(line)) > 0 {
			lines[i] = translateJSON(line, lang)
		}
	}
	return bytes.Join(lines, []byte("\n"))
}
