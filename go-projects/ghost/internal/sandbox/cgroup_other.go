//go:build !linux

package sandbox

func setupCgroup(string, int64, int, int) error { return nil }
func addPIDToCgroup(string, int) error          { return nil }
func cleanupCgroup(string) error                { return nil }
