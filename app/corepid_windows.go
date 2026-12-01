//go:build windows

package main

import (
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

func processRunning(pid int) bool {
	running, err := process.PidExists(int32(pid))
	return err == nil && running
}

func leftoverCoreRunning(pid int, config string) bool {
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return false
	}
	args, err := p.Cmdline()
	return err == nil && coreCommandLine(strings.ReplaceAll(args, `"`, ""), config)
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
