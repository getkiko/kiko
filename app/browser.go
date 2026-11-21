package main

// A browser that goes through one outbound: the core serves an HTTP proxy
// on a loopback port whose connections all take that outbound
// (StartOutboundProxy), and a browser window uses it, the built-in one
// (kiko-browser, a WKWebView window on macOS 14 and later) or Chrome with
// a profile of its own. Each outbound and engine has one session, which
// holds the proxy while its browser runs; opened again, the browser shows
// the page in its window.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/daemon"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Browser engines.
const (
	browserBuiltIn = "webview"
	browserChrome  = "chrome"
)

// browserHome is the page a browser opens without one asked for: where it
// shows the address and the place the outbound reaches the web from.
const browserHome = "https://ipinfo.io/"

// browserReadyTimeout bounds the wait for the core's proxy and for the
// built-in browser's window.
const browserReadyTimeout = 15 * time.Second

// browserSession is a browser of an outbound and the proxy it uses.
type browserSession struct {
	outbound, engine string
	// stop ends the proxy; done closes when the browser has exited.
	stop context.CancelFunc
	done chan struct{}
	cmd  *exec.Cmd
	// input takes the built-in browser's commands, a JSON line each.
	input io.WriteCloser
	// executable and args start Chrome again for another window.
	executable string
	args       func(target string) []string
	// proxyDown tells the core's proxy has failed since it first listened:
	// the browser cannot reach the web until it is back.
	proxyDown atomic.Bool
}

func (b *browserSession) running() bool {
	select {
	case <-b.done:
		return false
	default:
		return true
	}
}

// browsers are the server's browser sessions.
type browsers struct {
	mu       sync.Mutex
	sessions map[string]*browserSession
	// starting are the sessions on their way, closed once they run or
	// failed, so that another request for one waits for it.
	starting map[string]chan struct{}
	closing  bool
}

// browserOpenRequest is POST /api/v1/browser/open.
type browserOpenRequest struct {
	// Outbound is the outbound's tag in the running core.
	Outbound string `json:"outbound"`
	// Engine is "webview", the built-in browser, or "chrome".
	Engine string `json:"engine"`
	// URL is a page to open; without it a browser already open only comes
	// forward.
	URL string `json:"url,omitempty"`
	// Home is the page a browser starting without URL opens, the default
	// home page when empty.
	Home string `json:"home,omitempty"`
	// WebRTC lets a browser starting use WebRTC, whose UDP goes around the
	// outbound; without it WebRTC is off.
	WebRTC bool `json:"webRTC,omitempty"`
}

// browserOpenResult names the browser that shows the page.
type browserOpenResult struct {
	Browser string `json:"browser"`
	URL     string `json:"url"`
}

func (s *server) handleBrowserOpen(w http.ResponseWriter, r *http.Request) {
	if requestClient(r).Remote {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "The browser can only be opened on this computer"})
		return
	}
	var in browserOpenRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.openBrowser(r.Context(), in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// browserTarget is the page to open: an http or https URL, https when the
// scheme is left out, the home page when empty.
func browserTarget(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return browserHome, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("Enter an HTTP or HTTPS web address")
	}
	return u.String(), nil
}

func browserName(engine string) string {
	if engine == browserChrome {
		return "Chrome"
	}
	return "Built-in browser"
}

// openBrowser shows the page in the outbound's browser of the engine,
// starting it with the core's proxy when it does not run.
func (s *server) openBrowser(ctx context.Context, in browserOpenRequest) (browserOpenResult, error) {
	outbound := strings.TrimSpace(in.Outbound)
	if outbound == "" {
		return browserOpenResult{}, errors.New("Select an outbound")
	}
	engine := in.Engine
	if engine == "" {
		engine = browserBuiltIn
	}
	if engine != browserBuiltIn && engine != browserChrome {
		return browserOpenResult{}, errors.New("Unknown browser type")
	}
	page, err := browserTarget(in.URL)
	if err != nil {
		return browserOpenResult{}, err
	}
	if strings.TrimSpace(in.URL) == "" {
		page = ""
	}
	// The home page counts only when a page shows it.
	home := func() (string, error) {
		page, err := browserTarget(in.Home)
		if err != nil {
			return "", errors.New("The browser's default page is invalid; change it in Settings")
		}
		return page, nil
	}
	key := engine + "\x00" + outbound

	// Start the session, or wait for one on its way; nothing slow runs
	// with the lock held.
	var starting chan struct{}
	for starting == nil {
		s.browsers.mu.Lock()
		if s.browsers.closing {
			s.browsers.mu.Unlock()
			return browserOpenResult{}, errors.New("The app is quitting")
		}
		if session := s.browsers.sessions[key]; session != nil && session.running() && session.proxyDown.Load() {
			// Its proxy cannot come back on its port, as when another
			// program took it while the core restarted: start anew.
			delete(s.browsers.sessions, key)
			s.browsers.mu.Unlock()
			session.end()
			select {
			case <-session.done:
			case <-time.After(5 * time.Second):
				_ = session.cmd.Process.Kill()
			}
			continue
		}
		if session := s.browsers.sessions[key]; session != nil && session.running() {
			s.browsers.mu.Unlock()
			shown := page
			if shown == "" && session.input == nil {
				// Chrome opens a window with the home page.
				if shown, err = home(); err != nil {
					return browserOpenResult{}, err
				}
			}
			return browserOpenResult{Browser: browserName(engine), URL: shown}, session.show(shown)
		}
		if wait := s.browsers.starting[key]; wait != nil {
			s.browsers.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return browserOpenResult{}, ctx.Err()
			}
		}
		starting = make(chan struct{})
		if s.browsers.starting == nil {
			s.browsers.starting = map[string]chan struct{}{}
		}
		s.browsers.starting[key] = starting
		s.browsers.mu.Unlock()
	}
	defer func() {
		s.browsers.mu.Lock()
		delete(s.browsers.starting, key)
		s.browsers.mu.Unlock()
		close(starting)
	}()

	target := page
	if target == "" {
		if target, err = home(); err != nil {
			return browserOpenResult{}, err
		}
	}
	session, err := s.startBrowser(ctx, outbound, engine, target, in.WebRTC)
	if err != nil {
		return browserOpenResult{}, err
	}
	s.browsers.mu.Lock()
	if s.browsers.closing {
		s.browsers.mu.Unlock()
		session.end()
		go func() { _ = session.cmd.Wait() }()
		return browserOpenResult{}, errors.New("The app is quitting")
	}
	if s.browsers.sessions == nil {
		s.browsers.sessions = map[string]*browserSession{}
	}
	s.browsers.sessions[key] = session
	s.browsers.mu.Unlock()
	go func() {
		_ = session.cmd.Wait()
		session.stop()
		close(session.done)
		s.browsers.mu.Lock()
		if s.browsers.sessions[key] == session {
			delete(s.browsers.sessions, key)
		}
		s.browsers.mu.Unlock()
	}()
	return browserOpenResult{Browser: browserName(engine), URL: target}, nil
}

// startBrowser starts the core's proxy through outbound and the browser of
// engine on it, showing target, with WebRTC when webRTC.
func (s *server) startBrowser(ctx context.Context, outbound, engine, target string, webRTC bool) (*browserSession, error) {
	var executable string
	var err error
	if engine == browserBuiltIn {
		executable, err = findBuiltInBrowser(s.singBox)
	} else {
		executable, err = findChrome()
	}
	if err != nil {
		return nil, err
	}
	session := &browserSession{outbound: outbound, engine: engine, done: make(chan struct{}), executable: executable}
	proxyCtx, stop := context.WithCancel(context.Background())
	session.stop = stop
	address, err := s.startOutboundProxy(proxyCtx, ctx, outbound, "", func(up bool) { session.proxyDown.Store(!up) })
	if err != nil {
		stop()
		return nil, err
	}
	if engine == browserBuiltIn {
		session.cmd, session.input, err = startBuiltInBrowser(executable, "http://"+address, target, outbound, webRTC)
	} else {
		profile := filepath.Join(s.dataDir, "browser", "chrome-"+browserProfileID(outbound))
		// A Chrome of the profile left from before, as when Kiko did not
		// exit cleanly, would take the window on its old proxy.
		endProfileInstance(profile)
		session.args = func(target string) []string { return chromeArgs(profile, address, target, webRTC) }
		session.cmd = exec.Command(executable, session.args(target)...)
		if err = session.cmd.Start(); err != nil {
			err = fmt.Errorf("Failed to start Chrome: %w", err)
		}
	}
	if err != nil {
		stop()
		return nil, err
	}
	return session, nil
}

// end closes the session's browser and its proxy.
func (b *browserSession) end() {
	if b.input != nil {
		// The built-in browser ends at the end of its input.
		_ = b.input.Close()
	} else if b.cmd.Process != nil {
		terminate(b.cmd.Process)
	}
	b.stop()
}

// show brings the session's browser forward, with target when given: the
// built-in window loads it, Chrome opens another window of its instance.
func (b *browserSession) show(target string) error {
	if b.input != nil {
		command := map[string]string{"focus": "1"}
		if target != "" {
			command = map[string]string{"url": target}
		}
		if err := json.NewEncoder(b.input).Encode(command); err != nil {
			return errors.New("The built-in browser was closed; open it again")
		}
		return nil
	}
	// Chrome hands the window to the instance of the profile and exits.
	command := exec.Command(b.executable, b.args(target)...)
	if err := command.Start(); err != nil {
		return fmt.Errorf("Failed to open a Chrome window: %w", err)
	}
	go func() { _ = command.Wait() }()
	return nil
}

// closeBrowsers ends every browser and its proxy, as the server exits.
func (s *server) closeBrowsers() {
	s.browsers.mu.Lock()
	s.browsers.closing = true
	var starting []chan struct{}
	for _, wait := range s.browsers.starting {
		starting = append(starting, wait)
	}
	s.browsers.mu.Unlock()
	// A browser on its way ends itself as it finds the server closing.
	for _, wait := range starting {
		select {
		case <-wait:
		case <-time.After(2 * browserReadyTimeout):
		}
	}
	s.browsers.mu.Lock()
	sessions := s.browsers.sessions
	s.browsers.sessions = nil
	s.browsers.mu.Unlock()
	for _, session := range sessions {
		session.end()
	}
	// Browsers save their cookies and session as they quit; all get the
	// same time to.
	deadline := time.After(5 * time.Second)
	for _, session := range sessions {
		select {
		case <-session.done:
		case <-deadline:
			for _, session := range sessions {
				if session.running() && session.cmd.Process != nil {
					_ = session.cmd.Process.Kill()
				}
			}
			return
		}
	}
}

// startOutboundProxy has the core serve a proxy through outbound, until
// ctx ends, and returns its address once it listens, waiting no longer
// than wait allows. When the core restarts the proxy follows it on the
// same port, so the browser keeps working; state tells whether it is up
// after it first listened. Its connections show as from inbound, the
// core's "browser" when empty.
func (s *server) startOutboundProxy(ctx, wait context.Context, outbound, inbound string, state func(up bool)) (string, error) {
	type result struct {
		address string
		err     error
	}
	first := make(chan result, 1)
	go func() {
		var port uint32
		reported := false
		var logged string
		retry := time.Second
		report := func(r result) {
			if !reported {
				reported = true
				first <- r
				return
			}
			if ctx.Err() != nil {
				// The browser closed.
				return
			}
			state(r.err == nil)
			if r.err == nil {
				logged, retry = "", time.Second
			} else if r.err.Error() != logged {
				// The browser runs on: its pages fail until the proxy is back.
				logged = r.err.Error()
				log.Printf("[browser] proxy through %q: %v", outbound, r.err)
			}
		}
		for ctx.Err() == nil {
			client := s.grpcClient()
			if client == nil {
				report(result{err: errors.New("The core is not running; start it first")})
			} else if stream, err := client.StartOutboundProxy(ctx, &daemon.OutboundProxyRequest{Outbound: outbound, Port: port, Inbound: inbound}); err != nil {
				report(result{err: outboundProxyError(err, outbound)})
			} else {
				for {
					event, err := stream.Recv()
					if err != nil {
						report(result{err: outboundProxyError(err, outbound)})
						break
					}
					if event.Address == "" {
						report(result{err: outboundProxyError(errors.New(event.Error), outbound)})
						continue
					}
					if _, p, err := net.SplitHostPort(event.Address); err == nil {
						if n, err := strconv.ParseUint(p, 10, 16); err == nil {
							port = uint32(n)
						}
					}
					report(result{address: event.Address})
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(retry):
			}
			retry = min(2*retry, 30*time.Second)
		}
	}()
	timeout := time.NewTimer(browserReadyTimeout)
	defer timeout.Stop()
	select {
	case r := <-first:
		return r.address, r.err
	case <-timeout.C:
		return "", errors.New("Timed out waiting for the core proxy")
	case <-wait.Done():
		return "", wait.Err()
	}
}

// outboundProxyError says why the core does not serve the outbound's
// proxy.
func outboundProxyError(err error, outbound string) error {
	message := status.Convert(err).Message()
	switch {
	case status.Code(err) == codes.Unimplemented:
		return errors.New("This core cannot open a browser per outbound; update kiko-core")
	case strings.HasPrefix(message, "outbound not found"):
		return fmt.Errorf("Outbound “%s” is not in the running configuration; apply the configuration first", outbound)
	case message == "core is not running":
		return errors.New("The core is not running; start it first")
	}
	return fmt.Errorf("Core proxy unavailable: %s", message)
}

// browserProfileID names an outbound's browser data: its own cookies and
// logins, kept from one session to the next.
func browserProfileID(outbound string) string {
	sum := sha256.Sum256([]byte("kiko-browser:" + outbound))
	return hex.EncodeToString(sum[:8])
}

// browserProfileUUID is browserProfileID as the UUID the built-in browser
// names its website data store by.
func browserProfileUUID(outbound string) string {
	sum := sha256.Sum256([]byte("kiko-browser:" + outbound))
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// findBuiltInBrowser finds kiko-browser beside the core or the server.
func findBuiltInBrowser(core string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("The built-in browser only supports macOS for now; use Chrome")
	}
	var dirs []string
	if core != "" {
		dirs = append(dirs, filepath.Dir(core))
	}
	if executable, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			executable = resolved
		}
		dirs = append(dirs, filepath.Dir(executable))
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, "kiko-browser")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path, nil
		}
	}
	return "", errors.New("The built-in browser component is missing; reinstall Kiko")
}

// startBuiltInBrowser starts kiko-browser on proxy, with WebRTC when
// webRTC, and waits for its window, or for the reason it cannot show one.
func startBuiltInBrowser(executable, proxy, target, outbound string, webRTC bool) (*exec.Cmd, io.WriteCloser, error) {
	rtc := "no-webrtc"
	if webRTC {
		rtc = "webrtc"
	}
	command := exec.Command(executable, proxy, target, browserProfileUUID(outbound), outbound, rtc)
	input, err := command.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, nil, err
	}
	if err := command.Start(); err != nil {
		_ = input.Close()
		return nil, nil, fmt.Errorf("Failed to start the built-in browser: %w", err)
	}
	ready := make(chan string, 1)
	go func() {
		lines := bufio.NewReader(output)
		line, _ := lines.ReadString('\n')
		ready <- strings.TrimSpace(line)
		// Keep reading so that the browser never blocks on its output.
		_, _ = io.Copy(io.Discard, lines)
	}()
	failure := "The built-in browser failed to initialize"
	select {
	case line := <-ready:
		if line == "READY" {
			return command, input, nil
		}
		if message := strings.TrimPrefix(line, "ERROR "); message != line && message != "" {
			failure = message
		}
	case <-time.After(browserReadyTimeout):
		failure = "The built-in browser timed out initializing; try again"
	}
	_ = input.Close()
	_ = command.Process.Kill()
	_ = command.Wait()
	return nil, nil, errors.New(failure)
}

// findChrome finds Google Chrome, or on Windows Microsoft Edge without it.
func findChrome() (string, error) {
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"))
		}
	case "windows":
		roots := []string{os.Getenv("PROGRAMFILES"), os.Getenv("PROGRAMFILES(X86)"), os.Getenv("LOCALAPPDATA")}
		for _, path := range []string{"Google/Chrome/Application/chrome.exe", "Microsoft/Edge/Application/msedge.exe"} {
			for _, root := range roots {
				if root != "" {
					candidates = append(candidates, filepath.Join(root, path))
				}
			}
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
			if path, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, path)
			}
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", errors.New("Google Chrome was not found; install it and try again")
}

// chromeArgs start Chrome on the profile through the proxy at address:
// nothing bypasses it, not even loopback, and QUIC is off so that every
// connection takes the proxy. Without webRTC, WebRTC sends no UDP around
// it; with it, WebRTC's UDP goes the way routing sends it.
func chromeArgs(profile, address, target string, webRTC bool) []string {
	args := []string{"--user-data-dir=" + profile, "--proxy-server=http://" + address, "--proxy-bypass-list=<-loopback>", "--disable-quic"}
	if !webRTC {
		args = append(args, "--force-webrtc-ip-handling-policy=disable_non_proxied_udp")
	}
	return append(args, "--no-first-run", "--no-default-browser-check", "--new-window", target)
}
