//go:build linux

package media

import (
	"os"
	"os/exec"
	"syscall"
)

func lowerPriority() { _ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10) }

// isolate puts the run in a new user and network namespace (only a down loopback, so no
// network at all), maps the caller to root inside it, and kills it if RayTube dies.
func isolate(cmd *exec.Cmd, netns bool) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
	if !netns {
		return
	}
	cmd.SysProcAttr.Cloneflags = syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET | syscall.CLONE_NEWIPC
	cmd.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}
	cmd.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}
	cmd.SysProcAttr.GidMappingsEnableSetgroups = false
}

// sandboxProbe checks that unprivileged user and network namespaces work here.
func sandboxProbe() string {
	if os.Getenv("RAYTUBE_NO_NETNS") == "1" {
		return "disabled by RAYTUBE_NO_NETNS"
	}
	cmd := exec.Command("/bin/true")
	isolate(cmd, true)
	if err := cmd.Run(); err != nil {
		return "unavailable: " + err.Error()
	}
	return "netns"
}
