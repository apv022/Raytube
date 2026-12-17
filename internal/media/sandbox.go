package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// SandboxArg is the hidden first argument that makes a RayTube binary act as the rlimit
// wrapper around one FFmpeg run. Programs that use this package call MaybeSandbox first
// thing in main (and in TestMain).
const SandboxArg = "__raytube_media_sandbox"

// MaybeSandbox runs the wrapper and never returns when os.Args asks for it; otherwise it
// returns at once. Wrapper argv: SandboxArg cpuSec fsizeBytes asBytes prog args...
func MaybeSandbox() {
	if len(os.Args) < 6 || os.Args[1] != SandboxArg {
		return
	}
	cpu, _ := strconv.ParseUint(os.Args[2], 10, 64)
	fsize, _ := strconv.ParseUint(os.Args[3], 10, 64)
	as, _ := strconv.ParseUint(os.Args[4], 10, 64)
	set := func(res int, v uint64) {
		if v > 0 {
			_ = syscall.Setrlimit(res, &syscall.Rlimit{Cur: v, Max: v})
		}
	}
	set(syscall.RLIMIT_CPU, cpu)
	set(syscall.RLIMIT_FSIZE, fsize)
	set(syscall.RLIMIT_AS, as)
	set(syscall.RLIMIT_NOFILE, 256)
	set(syscall.RLIMIT_CORE, 0)
	lowerPriority()
	prog := os.Args[5]
	err := syscall.Exec(prog, os.Args[5:], minimalEnv())
	fmt.Fprintln(os.Stderr, "raytube sandbox: exec:", err)
	os.Exit(127)
}

func minimalEnv() []string {
	return []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
}

// command builds the bounded command for one run. With no SelfExec (a library caller that did
// not wire MaybeSandbox) it still applies the wall clock and namespaces, but not rlimits.
func (t *Tools) command(ctx context.Context, lim Limits, prog string, args []string) (*exec.Cmd, context.CancelFunc, error) {
	if lim.Wall <= 0 {
		lim.Wall = time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Wall)
	var cmd *exec.Cmd
	if t.SelfExec != "" && !noWrapper {
		cpu := uint64(lim.CPU / time.Second)
		w := append([]string{SandboxArg, strconv.FormatUint(cpu, 10), strconv.FormatInt(lim.FileSize, 10),
			strconv.FormatInt(lim.Memory, 10), prog}, args...)
		cmd = exec.CommandContext(ctx, t.SelfExec, w...)
	} else {
		cmd = exec.CommandContext(ctx, prog, args...)
	}
	cmd.Env = minimalEnv()
	cmd.Stdin = nil
	cmd.WaitDelay = 5 * time.Second
	isolate(cmd, t.Sandbox == "netns")
	return cmd, cancel, nil
}

// noWrapper is set by tests that exercise the no-wrapper path.
var noWrapper = false

// ErrSandbox reports that the network-free sandbox is not available here.
var ErrSandbox = errors.New("media sandbox unavailable")
