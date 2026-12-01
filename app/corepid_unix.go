//go:build !windows

package main

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func processRunning(pid int) bool { return syscall.Kill(pid, 0) == nil }

func leftoverCoreRunning(pid int, config string) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	args, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	return err == nil && coreCommandLine(string(args), config)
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
