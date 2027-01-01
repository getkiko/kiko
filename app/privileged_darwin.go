//go:build darwin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/helperpaths"
)

var privilegedHelperPaths = helperpaths.Current

func requireReloadHelper() error { return requireCurrentHelper() }

type helperRequest struct {
	Op                        string `json:"op"`
	PID                       int    `json:"pid,omitempty"`
	SingBox                   string `json:"singBox,omitempty"`
	Config                    string `json:"config,omitempty"`
	DataDir                   string `json:"dataDir,omitempty"`
	EndpointTag               string `json:"endpointTag,omitempty"`
	DisableTailscaleUDPDirect bool   `json:"disableTailscaleUDPDirect,omitempty"`
}
type helperResponse struct {
	ProtocolVersion int    `json:"protocolVersion,omitempty"`
	ExitedPID       int    `json:"exitedPID,omitempty"`
	ExitCode        int    `json:"exitCode,omitempty"`
	Signal          string `json:"signal,omitempty"`
	OK              bool   `json:"ok"`
	PID             int    `json:"pid,omitempty"`
	Files           int    `json:"files,omitempty"`
	Bytes           int64  `json:"bytes,omitempty"`
	Error           string `json:"error,omitempty"`
}

func privilegedStart(_, config, dataDir, _ string, disableTailscaleUDPDirect bool) (int, error) {
	if err := requireCurrentHelper(); err != nil {
		return 0, err
	}
	var response helperResponse
	err := helperCall(helperRequest{Op: "start", Config: config, DataDir: dataDir, DisableTailscaleUDPDirect: disableTailscaleUDPDirect}, &response)
	if err != nil {
		return 0, fmt.Errorf("The macOS privileged helper is unavailable; install Kiko Privileged Helper first: %w", err)
	}
	if !response.OK || response.PID <= 1 {
		return 0, errors.New(response.Error)
	}
	return response.PID, nil
}

func privilegedStop(pid int) error {
	var response helperResponse
	if err := helperCall(helperRequest{Op: "stop", PID: pid}, &response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

func privilegedForceStop(pid int) error {
	var response helperResponse
	if err := helperCall(helperRequest{Op: "force-stop", PID: pid}, &response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

func privilegedReload(pid int) error {
	var response helperResponse
	if err := helperCall(helperRequest{Op: "reload", PID: pid}, &response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

func repairTaildropAccess(dataDir, endpointTag string) error {
	if err := requireCurrentHelper(); err != nil {
		return err
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	var response helperResponse
	err = helperCall(helperRequest{
		Op: "taildrop-access", Config: filepath.Join(dataDir, "runtime", "config.json"),
		DataDir: dataDir, EndpointTag: endpointTag,
	}, &response)
	if err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

func requireCurrentHelper() error {
	var response helperResponse
	if err := helperCall(helperRequest{Op: "status"}, &response); err != nil {
		return err
	}
	if !response.OK || response.ProtocolVersion < helperpaths.ProtocolVersion {
		return errors.New("The macOS privileged helper needs an update: choose “Reinstall TUN Privileged Helper” in the app menu, then apply the configuration again")
	}
	return nil
}

// requireCurrentCore refuses an installed core of the other kind than the
// app's, whose version output is bundled: the configuration is written and
// checked for the app's core, and the other one does not take it. An
// installed core of the same kind runs; stale tells that its version differs.
// As withCoreVersion in the app, it compares the first lines, and leaves a
// core that does not answer to the helper.
func requireCurrentCore(bundled string) (stale bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, privilegedHelperPaths.CoreExecutable, "version").Output()
	have, want := versionLine(string(out)), versionLine(bundled)
	if err != nil || have == "" || have == want {
		return false, nil
	}
	if isRustCore(have) != isRustCore(want) {
		return true, errCoreOutdated
	}
	return true, nil
}

func versionLine(output string) string {
	line, _, _ := strings.Cut(output, "\n")
	return strings.TrimSpace(line)
}

func helperCall(request helperRequest, response *helperResponse) error {
	conn, err := net.DialTimeout("unix", privilegedHelperPaths.Socket, 2*time.Second)
	if errors.Is(err, os.ErrNotExist) && helperDaemonInstalled() && waitHelperSocket() {
		conn, err = net.DialTimeout("unix", privilegedHelperPaths.Socket, 2*time.Second)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	if err = json.NewEncoder(conn).Encode(request); err != nil {
		return err
	}
	return json.NewDecoder(bufio.NewReader(conn)).Decode(response)
}

func helperLogPath(_ string) string { return privilegedHelperPaths.CoreLog }

// clearLogsProtocolVersion is the first helper protocol with clear-logs.
const clearLogsProtocolVersion = 6

// privilegedSystemLogs exposes the TUN component's logs under /var/log.
// They are world-readable, so sizes come from stat; clearing goes through
// the root helper.
func privilegedSystemLogs() *systemLogs {
	return &systemLogs{
		groups: func() []logFileGroup {
			return []logFileGroup{
				{Key: "core", Label: "TUN core logs", Paths: helperpaths.LogFiles(privilegedHelperPaths.CoreLog)},
				{Key: "helper", Label: "Privileged helper logs", Paths: helperpaths.LogFiles(privilegedHelperPaths.HelperLog)},
			}
		},
		clear: clearPrivilegedLogs,
	}
}

func clearPrivilegedLogs() (int, int64, error) {
	if !helperInstalled() {
		return 0, 0, errors.New("The TUN privileged helper is not running; system logs were not cleared")
	}
	var status helperResponse
	if err := helperCall(helperRequest{Op: "status"}, &status); err != nil {
		return 0, 0, fmt.Errorf("System logs not cleared: %w", err)
	}
	if !status.OK || status.ProtocolVersion < clearLogsProtocolVersion {
		return 0, 0, errors.New("Reinstall the TUN privileged components to clear system logs")
	}
	var response helperResponse
	if err := helperCall(helperRequest{Op: "clear-logs"}, &response); err != nil {
		return 0, 0, fmt.Errorf("System logs not cleared: %w", err)
	}
	if !response.OK {
		return response.Files, response.Bytes, fmt.Errorf("System logs not fully cleared: %s", response.Error)
	}
	return response.Files, response.Bytes, nil
}
func helperInstalled() bool {
	return helperSocketExists() || (helperDaemonInstalled() && waitHelperSocket())
}

// helperDaemonInstalled reports whether the helper's launch daemon is
// installed, so a missing socket is worth waiting for.
func helperDaemonInstalled() bool {
	_, err := os.Stat(privilegedHelperPaths.LaunchDaemon)
	return err == nil
}

func helperSocketExists() bool { _, err := os.Stat(privilegedHelperPaths.Socket); return err == nil }

// helperSocketRecovery covers the helper re-binding its socket after a
// cleanup tool deletes it from /var/run (the helper checks every second).
const helperSocketRecovery = 2500 * time.Millisecond

func waitHelperSocket() bool {
	deadline := time.Now().Add(helperSocketRecovery)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if helperSocketExists() {
			return true
		}
	}
	return false
}
func privilegedAlive(pid int) bool {
	alive, _ := privilegedAliveChecked(pid)
	return alive
}
func privilegedAliveChecked(pid int) (bool, error) {
	alive, _, err := privilegedProcessStatus(pid)
	return alive, err
}
func privilegedProcessStatus(pid int) (bool, string, error) {
	var response helperResponse
	if err := helperCall(helperRequest{Op: "status"}, &response); err != nil {
		return false, "", err
	}
	if !response.OK {
		return false, "", errors.New(response.Error)
	}
	detail := "exit status unknown"
	if response.ExitedPID == pid {
		detail = fmt.Sprintf("exit code=%d", response.ExitCode)
		if response.Signal != "" {
			detail = "signal=" + response.Signal
		}
	}
	return response.PID == pid, detail, nil
}
