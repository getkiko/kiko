package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sagernet/sing-box/daemon"
	"google.golang.org/protobuf/types/known/emptypb"
)

const liveUnsupportedMessage = "This core version can't apply without stopping; reinstall the TUN component or restart the app"

// liveApplier is the part of the core API a live apply uses; tests replace it.
type liveApplier interface {
	GetStartedAt(ctx context.Context, in *emptypb.Empty) (*daemon.StartedAt, error)
	ApplyLiveConfig(ctx context.Context, in *daemon.LiveConfigRequest) (*daemon.LiveConfigResult, error)
}

// dialLiveApplier connects to the running core's API.
func (s *server) dialLiveApplier() (liveApplier, func(), error) {
	s.rpc.mu.Lock()
	port, secret := s.rpc.port, s.rpc.secret
	s.rpc.mu.Unlock()
	if port <= 0 || secret == "" {
		return nil, nil, errLiveUnsupported
	}
	conn, err := daemon.NewRemoteClient(daemon.RemoteClientOptions{ServerURL: "http://127.0.0.1:" + strconv.Itoa(port), Secret: secret})
	if err != nil {
		return nil, nil, err
	}
	return startedClient{daemon.NewStartedServiceClient(conn)}, func() { _ = conn.Close() }, nil
}

type startedClient struct{ daemon.StartedServiceClient }

func (c startedClient) GetStartedAt(ctx context.Context, in *emptypb.Empty) (*daemon.StartedAt, error) {
	return c.StartedServiceClient.GetStartedAt(ctx, in)
}
func (c startedClient) ApplyLiveConfig(ctx context.Context, in *daemon.LiveConfigRequest) (*daemon.LiveConfigResult, error) {
	return c.StartedServiceClient.ApplyLiveConfig(ctx, in)
}

var errLiveUnsupported = errors.New(liveUnsupportedMessage)

// applyLive applies route rules, outbounds and DNS to the running core
// without recreating it. Changes the core cannot take live answer 409 with
// restartRequired and leave the saved configuration untouched.
func (s *server) applyLive(w http.ResponseWriter, r *http.Request) {
	// The write gate already queues concurrent applies; configMu still
	// excludes background starts and reload recovery.
	if !s.lockConfig(r.Context(), 30*time.Second) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "The configuration is being applied; try again later"})
		return
	}
	defer s.configMu.Unlock()
	s.logs.add("[kiko] Applying configuration without stopping")
	c, ok := s.checkCandidate(w, r)
	if !ok {
		return
	}
	restart := func(reason string) {
		s.logs.add(fmt.Sprintf("[kiko] Live apply needs a core restart: %s", reason))
		writeJSON(w, http.StatusConflict, map[string]any{"error": reason, "restartRequired": true})
	}
	s.mu.Lock()
	running := (s.cmd != nil || s.helperPID > 0) && !s.stopping && !s.shuttingDown
	udpChanged := c.disableUDP != s.disableTailscaleUDPDirect
	s.mu.Unlock()
	if !running {
		restart("The core is not running")
		return
	}
	if udpChanged {
		restart("Tailscale direct UDP option changed; core restart required")
		return
	}
	dial := s.liveDial
	if dial == nil {
		dial = s.dialLiveApplier
	}
	client, closeClient, err := dial()
	if errors.Is(err, errLiveUnsupported) {
		restart(liveUnsupportedMessage)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Failed to connect to the core: %s", err.Error())})
		return
	}
	defer closeClient()
	stateCtx, cancelState := context.WithTimeout(r.Context(), 3*time.Second)
	started, err := client.GetStartedAt(stateCtx, &emptypb.Empty{})
	cancelState()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Failed to read core state: %s", err.Error())})
		return
	}
	if started.LiveApplyProtocol < 1 {
		restart(liveUnsupportedMessage)
		return
	}
	config := filepath.Join(s.dataDir, "config.json")
	runtimePath := filepath.Join(s.dataDir, "runtime", "config.json")
	previous, _ := os.ReadFile(runtimePath)
	same := bytes.Equal(bytes.TrimSpace(previous), bytes.TrimSpace(c.runtime))
	// selectMu keeps selector switches out of the swap: the core copies
	// each rebuilt group's choice from the instance it replaces, so a
	// switch landing in between would answer success on the retiring
	// group and be lost; and the groups refreshed below would overwrite
	// a switch's snapshot with an older frame.
	s.selectMu.RLock()
	applied := s.applyLiveLocked(w, r, client, c, same, restart)
	s.selectMu.RUnlock()
	if !applied {
		return
	}
	// The core runs the new configuration now: the files follow it.
	if _, err := backupConfigFiles(config, runtimePath); err != nil {
		s.logs.add(fmt.Sprintf("[kiko] Failed to back up the configuration: %s", err.Error()))
	}
	err = atomicWrite(config, append(c.clean, '\n'), 0o600)
	if err == nil {
		err = atomicWrite(runtimePath, c.runtime, 0o600)
	}
	if err != nil {
		s.logs.add(fmt.Sprintf("[kiko] Core applied the new configuration, but saving the configuration file failed: %s", err.Error()))
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Core applied the new configuration, but saving the configuration file failed: %s", err.Error())})
		return
	}
	s.recordRuntimeWriter()
	s.storeRuleMap(c.ruleMap)
	s.storeDNSRuleMap(c.dnsRuleMap, same)
	s.mu.Lock()
	s.persisted.LastApplied = time.Now()
	_ = atomicJSON(filepath.Join(s.dataDir, "runtime-state.json"), s.persisted)
	s.mu.Unlock()
	s.mitmSyncAfterApply()
	s.syncSysProxy()
	writeJSON(w, http.StatusOK, map[string]any{"applied": true, "live": true, "output": string(c.output), "runtime": s.snapshot()})
	s.emit("runtime", s.snapshot())
	s.logs.add("[kiko] Live apply complete")
}

// applyLiveLocked has the core take c live, unless same, and refreshes
// the groups' snapshot; it answers the request and reports false when the
// apply stops there. The caller shares selectMu.
func (s *server) applyLiveLocked(w http.ResponseWriter, r *http.Request, client liveApplier, c *applyCandidate, same bool,
	restart func(string)) bool {
	if same {
		s.logs.add("[kiko] Configuration unchanged, keeping the running instance")
	} else {
		// Finish the transaction even if the browser disconnects meanwhile.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		result, err := client.ApplyLiveConfig(ctx, &daemon.LiveConfigRequest{ConfigJson: string(c.runtime), Revision: time.Now().UnixNano()})
		cancel()
		if err != nil {
			s.logs.add(fmt.Sprintf("[kiko] Live apply failed: %s", err.Error()))
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Live apply failed: %s", err.Error())})
			return false
		}
		if result.RestartRequired {
			restart(liveRestartReason(result.Reason))
			return false
		}
		if !result.Applied {
			s.logs.add(fmt.Sprintf("[kiko] Live apply failed, core kept the previous configuration: %s", result.Reason))
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Live apply failed, core kept the previous configuration: %s", result.Reason)})
			return false
		}
	}
	// Before answering, so that clients reading the groups after the
	// apply see the new ones; also when the content is the same, which
	// recovers a snapshot an earlier refresh failed to update.
	s.refreshGRPCGroups(context.WithoutCancel(r.Context()))
	return true
}

// appliedConfig answers the configuration last applied (config.json), so
// clients can tell which parts of their document are not applied yet.
func (s *server) appliedConfig(w http.ResponseWriter, _ *http.Request) {
	data, err := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
