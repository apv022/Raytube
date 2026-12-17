//go:build !linux

package media

import "os/exec"

func lowerPriority() {}

func isolate(cmd *exec.Cmd, netns bool) {}

func sandboxProbe() string {
	return "unavailable on this OS (runs keep rlimits and timeouts, not network isolation)"
}
