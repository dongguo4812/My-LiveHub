//go:build !windows

package shared

import "os/exec"

func configureBackgroundProcess(*exec.Cmd) {}

func processIsRunning(int) bool { return false }
