//go:build windows

package main

import (
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// commandLine is the command line of a running process.
func commandLine(pid int) (string, bool) {
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return "", false
	}
	args, err := p.Cmdline()
	return strings.ReplaceAll(args, `"`, ""), err == nil
}

func leftoverCoreRunning(pid int, config string) bool {
	args, ok := commandLine(pid)
	return ok && coreCommandLine(args, config)
}

func stopLeftoverProcess(pid int) bool {
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return true
	}
	_ = p.Kill()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if running, err := p.IsRunning(); err == nil && !running {
			return true
		}
	}
	return false
}
