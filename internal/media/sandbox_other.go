//go:build !linux

package media

import "os/exec"

func lowerPriority() {}

func isolate(cmd *exec.Cmd, netns bool) {}

func sandboxProbe() string {
	return "unavailable on this OS (runs keep rlimits and timeouts, not network isolation)"
}

// StartChild starts a helper program. The channel gets its exit.
func StartChild(cmd *exec.Cmd) (<-chan error, error) {
	exited := make(chan error, 1)
	err := cmd.Start()
	if err == nil {
		go func() { exited <- cmd.Wait() }()
	}
	return exited, err
}
