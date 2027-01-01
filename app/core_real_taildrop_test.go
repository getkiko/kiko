package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/sagernet/sing-box/daemon"
)

type tailnetStatus struct {
	Tailscale struct {
		Endpoints []struct {
			BackendState string
			UserGroups   []struct {
				Peers []struct {
					HostName, StableID string
					TailscaleIPs       []string
					CanReceiveFiles    bool
				}
			}
		}
	}
	Taildrop map[string]struct {
		Files []struct {
			Name, Size, SenderName string
		}
		Receiving []struct{ Name, SenderID string }
	}
}

// Files between two cores, and an SSH login that cannot work, through the
// routes the app uses: all in a tailnet on this machine, which
// KIKO_GO_TAILNET runs. Both cores run with the same calls.
func TestRealCoreTaildropAndSSH(t *testing.T) {
	binary, version := realCore(t)
	program := os.Getenv("KIKO_GO_TAILNET")
	if program == "" || runtime.GOOS != "darwin" {
		t.Skip("set KIKO_GO_TAILNET, on macOS")
	}
	t.Setenv("TS_DISABLE_PORTMAPPER", "1")
	t.Setenv("TS_NO_LOGS_NO_SUPPORT", "true")
	control, info := startTailnet(t, program, "serve", map[string]any{})
	// The cores connect to this machine alone.
	wrapper := filepath.Join(t.TempDir(), "core")
	script := fmt.Sprintf("#!/bin/sh\nexec sandbox-exec -p '%s' '%s' \"$@\"\n", localOnly, binary)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	until := func(what string, condition func() bool) {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if condition() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	node := func(name string) *server {
		s, err := newServer(wrapper, t.TempDir(), version)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			stopRealCore(s)
			if t.Failed() {
				lines := s.logs.snapshot()
				t.Log(name + "\n" + strings.Join(lines[max(0, len(lines)-40):], "\n"))
			}
		})
		config, _ := json.Marshal(map[string]any{
			"log":         map[string]any{"level": "debug"},
			"certificate": map[string]any{"certificate": []any{info["certificate"]}},
			"endpoints": []any{map[string]any{"type": "tailscale", "tag": "ts", "control_url": info["control"],
				"hostname": name, "state_directory": "tailscale", "taildrop_directory": "received"}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
			"route":     map[string]any{"final": "direct"},
		})
		if res := postJSON(s.apply, "POST", string(config)); res.Code != http.StatusOK {
			t.Fatalf("apply: %d %s", res.Code, res.Body)
		}
		// Through the relay alone, which the tailnet program has.
		s.disableTailscaleUDPDirect = true
		if err := s.start(); err != nil {
			t.Fatal(err)
		}
		until("the core's API", func() bool { s.grpcTick(); return s.grpcActive() })
		return s
	}
	sender, receiver := node("sender"), node("receiver")
	status := func(s *server) (out tailnetStatus) {
		rec := httptest.NewRecorder()
		s.endpointsStatus(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	running := func(s *server) bool {
		e := status(s).Tailscale.Endpoints
		return len(e) == 1 && e[0].BackendState == "Running"
	}
	until("both logged in", func() bool { return running(sender) && running(receiver) })
	nodes, _ := control.ask(map[string]any{"do": "nodes"})["nodes"].([]any)
	for _, n := range nodes {
		control.ask(map[string]any{"do": "capabilities", "node": n.(map[string]any)["Key"],
			"capabilities": map[string]any{"https://tailscale.com/cap/file-sharing": []any{}}})
	}
	control.ask(map[string]any{"do": "grant", "grant": map[string]any{
		"https://tailscale.com/cap/file-sharing-target": []any{}, "https://tailscale.com/cap/file-send": []any{}}})
	var peer, peerIP string
	until("a peer that takes files", func() bool {
		for _, group := range status(sender).Tailscale.Endpoints[0].UserGroups {
			for _, p := range group.Peers {
				if p.HostName == "receiver" && p.CanReceiveFiles && len(p.TailscaleIPs) > 0 {
					peer, peerIP = p.StableID, p.TailscaleIPs[0]
				}
			}
		}
		return peer != ""
	})

	// Sending: progress, then each file complete.
	data := bytes.Repeat([]byte("0123456789abcdef"), 200_000)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("manifest", fmt.Sprintf(`[{"name":"a.bin","size":%d},{"name":"b.txt","size":1}]`, len(data)))
	for _, file := range []struct {
		name string
		data []byte
	}{{"a.bin", data}, {"b.txt", []byte("b")}} {
		part, _ := form.CreateFormFile("file", file.name)
		_, _ = part.Write(file.data)
	}
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/taildrop/send?endpointTag=ts&peer="+peer, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	sent := httptest.NewRecorder()
	sender.taildropSend(sent, request)
	if reply := sent.Body.String(); sent.Code != http.StatusOK || strings.Contains(reply, `"error"`) || strings.Count(strings.ReplaceAll(reply, " ", ""), `"fileCompleted":true`) != 2 {
		t.Fatalf("send: %d %s", sent.Code, reply)
	}

	// Receiving: listed, marked read, downloaded, in the folder the app
	// opens, deleted.
	until("the files", func() bool { return len(status(receiver).Taildrop["ts"].Files) == 2 })
	if got := status(receiver).Taildrop["ts"].Files; got[0].SenderName == "" {
		t.Errorf("no sender: %+v", got)
	}
	route := func(s *server, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		return w
	}
	if w := route(receiver, http.MethodPost, "/api/v1/taildrop/read", `{"endpointTag":"ts"}`); w.Code != http.StatusOK {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	if w := route(receiver, http.MethodGet, "/api/v1/taildrop/file?endpointTag=ts&name=a.bin", ""); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatalf("download: %d, %d bytes", w.Code, w.Body.Len())
	}
	if w := route(receiver, http.MethodGet, "/api/v1/taildrop/file?endpointTag=ts&name=none", ""); w.Code != http.StatusNotFound {
		t.Errorf("download of nothing: %d %s", w.Code, w.Body)
	}
	directory, err := receiver.taildropDirectoryFor("ts")
	if err != nil || directory != filepath.Join(receiver.dataDir, "received") {
		t.Fatalf("folder: %q %v", directory, err)
	}
	if got, err := os.ReadFile(filepath.Join(directory, "a.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("not in the folder: %v", err)
	}
	if w := route(receiver, http.MethodDelete, "/api/v1/taildrop/file", `{"endpointTag":"ts","name":"a.bin"}`); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	until("one file", func() bool { return len(status(receiver).Taildrop["ts"].Files) == 1 })

	// A send that stops half way: the receiver cancels it, and then the
	// sender leaves one of its own.
	start := func(ctx context.Context, name string) daemon.StartedService_SendTaildropFilesClient {
		stream, err := sender.grpcClient().SendTaildropFiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range []*daemon.TaildropSendClientMessage{
			{Message: &daemon.TaildropSendClientMessage_Start{Start: &daemon.TaildropSendStart{EndpointTag: "ts", PeerStableID: peer,
				Files: []*daemon.TaildropOutgoingFile{{Name: name, Size: int64(len(data))}}}}},
			{Message: &daemon.TaildropSendClientMessage_Chunk{Chunk: &daemon.TaildropFileChunk{Data: data[:16000]}}},
		} {
			if err := stream.Send(message); err != nil {
				t.Fatal(err)
			}
		}
		until("receiving "+name, func() bool {
			r := status(receiver).Taildrop["ts"].Receiving
			return len(r) == 1 && r[0].Name == name
		})
		return stream
	}
	nothingReceiving := func() bool { return len(status(receiver).Taildrop["ts"].Receiving) == 0 }
	stream := start(context.Background(), "canceled")
	cancelBody, _ := json.Marshal(map[string]string{"endpointTag": "ts", "name": "canceled", "senderID": status(receiver).Taildrop["ts"].Receiving[0].SenderID})
	if w := route(receiver, http.MethodPost, "/api/v1/taildrop/cancel", string(cancelBody)); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	until("canceled", nothingReceiving)
	ended := make(chan error, 1)
	go func() {
		for {
			if _, err := stream.Recv(); err != nil {
				ended <- err
				return
			}
		}
	}()
	// The sender hears of it at the latest once it goes on sending.
	for i := 0; i < 1000; i++ {
		if stream.Send(&daemon.TaildropSendClientMessage{Message: &daemon.TaildropSendClientMessage_Chunk{Chunk: &daemon.TaildropFileChunk{Data: data[:16000]}}}) != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-ended:
		if err == io.EOF {
			t.Fatal("a canceled send ended as sent")
		}
		t.Log("canceled by the receiver:", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the sender was not told")
	}
	ctx, cancel := context.WithCancel(context.Background())
	start(ctx, "left")
	cancel()
	until("the sender left", nothingReceiving)

	// SSH: a node that is not there, and one that does not accept logins,
	// are said in the terminal, which then closes.
	sshServer := httptest.NewServer(http.HandlerFunc(sender.tailscaleSSH))
	defer sshServer.Close()
	for _, address := range []string{"nobody", peerIP} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(sshServer.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		frame, _ := json.Marshal(map[string]any{"type": "start", "endpointTag": "ts", "peerAddress": address, "username": "me", "terminalType": "xterm", "columns": 80, "rows": 24})
		if err := conn.Write(ctx, websocket.MessageText, frame); err != nil {
			t.Fatal(err)
		}
		_, reply, err := conn.Read(ctx)
		if err != nil || !strings.Contains(string(reply), `"type":"error"`) {
			t.Fatalf("ssh %s: %s %v", address, reply, err)
		}
		t.Log(address, string(reply))
		if _, _, err = conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			t.Errorf("ssh %s did not close: %v", address, err)
		}
		cancel()
	}
}
