package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The core kiko-server starts itself (not through the macOS privileged
// helper) is a process group of its own: when kiko-server ends without
// stopping it (killed, crashed), it keeps running with the ports and the
// TUN of the configuration. Its process ID is kept in runtime/core.pid
// while it runs, with the process ID of the kiko-server that started it;
// the next kiko-server on the same data directory stops it before anything
// else, unless that kiko-server still runs.

// corePIDPath is the file naming the core this data directory's
// kiko-server started.
func (s *server) corePIDPath() string { return filepath.Join(s.dataDir, "runtime", "core.pid") }

// writeCorePID records pid as the running core's.
func (s *server) writeCorePID(pid int) {
	if err := atomicWrite(s.corePIDPath(), []byte(strconv.Itoa(pid)+" "+strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil && s.logs != nil {
		s.logs.add(fmt.Sprintf("[kiko] Failed to save the core's process ID: %s", err.Error()))
	}
}

// removeCorePID forgets pid once its core exited; a file naming another
// core stays.
func (s *server) removeCorePID(pid int) {
	if recorded, _, ok := s.readCorePID(); ok && recorded == pid {
		_ = os.Remove(s.corePIDPath())
	}
}

// readCorePID reads the core's process ID and its kiko-server's.
func (s *server) readCorePID() (core, owner int, ok bool) {
	data, err := os.ReadFile(s.corePIDPath())
	if err != nil {
		return 0, 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return 0, 0, false
	}
	core, err = strconv.Atoi(fields[0])
	if err != nil || core <= 1 {
		return 0, 0, false
	}
	owner, err = strconv.Atoi(fields[1])
	return core, owner, err == nil
}

// stopLeftoverCore stops the core an earlier kiko-server on this data
// directory left running, before this one starts its own. Only a process
// still running the data directory's runtime configuration is stopped: the
// number may have gone to another process since.
func (s *server) stopLeftoverCore() {
	pid, owner, ok := s.readCorePID()
	if !ok {
		_ = os.Remove(s.corePIDPath())
		return
	}
	if owner != os.Getpid() && owner > 1 && serverRunning(owner, s.dataDir) {
		// Another kiko-server runs on this data directory: its core is
		// its own.
		if s.logs != nil {
			s.logs.add(fmt.Sprintf("[kiko] The core of another running kiko-server (PID %d) is left alone", owner))
		}
		return
	}
	if leftoverCoreRunning(pid, filepath.Join(s.dataDir, "runtime", "config.json")) {
		stopped := stopLeftoverProcess(pid)
		if s.logs != nil {
			if stopped {
				s.logs.add(fmt.Sprintf("[kiko] Stopped the core an earlier run left, PID %d", pid))
			} else {
				s.logs.add(fmt.Sprintf("[kiko] Failed to stop the core an earlier run left, PID %d", pid))
			}
		}
	}
	_ = os.Remove(s.corePIDPath())
}

// serverRunning reports whether pid is a kiko-server running on dataDir:
// its command line names dataDir, or names no data directory (the
// default one) and is a kiko-server's.
func serverRunning(pid int, dataDir string) bool {
	args, ok := commandLine(pid)
	if !ok {
		return false
	}
	if namesPath(args, dataDir) {
		return true
	}
	return !strings.Contains(args, "-data-dir") && strings.Contains(args, "kiko-server")
}

// namesPath reports whether a command line holds path as a whole
// argument, or as a flag's value (-flag=path).
func namesPath(args, path string) bool {
	args = strings.TrimSpace(args)
	for _, form := range []string{" " + path, "=" + path} {
		for at := 0; ; {
			i := strings.Index(args[at:], form)
			if i < 0 {
				break
			}
			end := at + i + len(form)
			if end == len(args) || args[end] == ' ' {
				return true
			}
			at = end
		}
	}
	return false
}

// coreCommandLine reports whether args, a process's command line, is a
// core running config.
func coreCommandLine(args, config string) bool {
	return strings.Contains(args, " run -c "+config)
}
