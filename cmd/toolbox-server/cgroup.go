package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

const cgroupBase = "/sys/fs/cgroup/toolbox"

// cgroupLimits holds the resource limits to apply to an agent's cgroup.
type cgroupLimits struct {
	MemoryMB   int64 `json:"memory_mb,omitempty"`
	CPUPercent int   `json:"cpu_percent,omitempty"`
	MaxPIDs    int   `json:"max_pids,omitempty"`
}

// setupCgroup creates a cgroup v2 hierarchy for the agent and writes
// memory.max, cpu.max, and pids.max controllers. No-op on non-Linux.
func setupCgroup(agentID string, limits cgroupLimits) error {
	if runtime.GOOS != "linux" || agentID == "" {
		return nil
	}
	if limits.MemoryMB == 0 && limits.CPUPercent == 0 && limits.MaxPIDs == 0 {
		return nil
	}

	dir := filepath.Join(cgroupBase, agentID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create cgroup dir: %w", err)
	}

	subtree := filepath.Join(cgroupBase, "cgroup.subtree_control")
	_ = os.WriteFile(subtree, []byte("+memory +cpu +pids"), 0o644)

	if limits.MemoryMB > 0 {
		memBytes := limits.MemoryMB * 1024 * 1024
		if err := cgroupWrite(dir, "memory.max", strconv.FormatInt(memBytes, 10)); err != nil {
			return fmt.Errorf("set memory.max: %w", err)
		}
	}
	if limits.CPUPercent > 0 {
		quota := limits.CPUPercent * 1000
		if err := cgroupWrite(dir, "cpu.max", fmt.Sprintf("%d 100000", quota)); err != nil {
			return fmt.Errorf("set cpu.max: %w", err)
		}
	}
	if limits.MaxPIDs > 0 {
		if err := cgroupWrite(dir, "pids.max", strconv.Itoa(limits.MaxPIDs)); err != nil {
			return fmt.Errorf("set pids.max: %w", err)
		}
	}

	slog.Debug("cgroup configured", "agent", agentID, "memory_mb", limits.MemoryMB, "cpu_percent", limits.CPUPercent, "max_pids", limits.MaxPIDs)
	return nil
}

// addPIDToCgroup places a running process into the agent's cgroup.
// All child processes inherit the cgroup membership.
func addPIDToCgroup(agentID string, pid int) error {
	if runtime.GOOS != "linux" || agentID == "" {
		return nil
	}
	return cgroupWrite(filepath.Join(cgroupBase, agentID), "cgroup.procs", strconv.Itoa(pid))
}

func cgroupWrite(dir, name, value string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644)
}
