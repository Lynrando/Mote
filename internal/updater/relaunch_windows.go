//go:build windows

package updater

import "os/exec"

func detachRelaunchCommand(_ *exec.Cmd) {}
