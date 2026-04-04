//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

const cgroupBase = "/sys/fs/cgroup/ghost"

// setupCgroup creates a cgroup v2 hierarchy for the agent and writes
// memory.max, cpu.max, and pids.max controllers.
func setupCgroup(agentID string, memMB int64, cpuPercent int, maxPIDs int) error {
	dir := filepath.Join(cgroupBase, agentID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create cgroup dir: %w", err)
	}

	// Enable controllers on the parent so children can use them.
	parent := cgroupBase
	subtree := filepath.Join(parent, "cgroup.subtree_control")
	_ = os.WriteFile(subtree, []byte("+memory +cpu +pids"), 0o644)

	if memMB > 0 {
		memBytes := memMB * 1024 * 1024
		if err := writeFile(dir, "memory.max", strconv.FormatInt(memBytes, 10)); err != nil {
			return fmt.Errorf("set memory.max: %w", err)
		}
	}

	if cpuPercent > 0 {
		// cpu.max format: "quota period" (microseconds). period=100000 (100ms).
		quota := cpuPercent * 1000
		if err := writeFile(dir, "cpu.max", fmt.Sprintf("%d 100000", quota)); err != nil {
			return fmt.Errorf("set cpu.max: %w", err)
		}
	}

	if maxPIDs > 0 {
		if err := writeFile(dir, "pids.max", strconv.Itoa(maxPIDs)); err != nil {
			return fmt.Errorf("set pids.max: %w", err)
		}
	}

	return nil
}

// addPIDToCgroup places a running process into the agent's cgroup.
func addPIDToCgroup(agentID string, pid int) error {
	if agentID == "" {
		return nil
	}
	return writeFile(filepath.Join(cgroupBase, agentID), "cgroup.procs", strconv.Itoa(pid))
}

// cleanupCgroup removes the agent's cgroup directory.
// Requires all member processes to have exited first.
func cleanupCgroup(agentID string) error {
	if agentID == "" {
		return nil
	}
	return os.Remove(filepath.Join(cgroupBase, agentID))
}

func writeFile(dir, name, value string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644)
}
