//go:build !windows

package main

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// commandLine is the command line of a running process.
func commandLine(pid int) (string, bool) {
	if syscall.Kill(pid, 0) != nil {
		return "", false
	}
	args, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	return string(args), err == nil
}

func leftoverCoreRunning(pid int, config string) bool {
	args, ok := commandLine(pid)
	return ok && coreCommandLine(args, config)
}

// stopLeftoverProcess ends the core's process group (prepareProcess makes
// the core its leader): SIGTERM, then SIGKILL after 3 seconds.
func stopLeftoverProcess(pid int) bool {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
	}
	return false
}
