//go:build !windows

package shared

import (
	"errors"
	"os/exec"
)

func configureBackgroundProcess(*exec.Cmd) {}

func processIsRunning(int) bool { return false }

func processIsElevated(int) (bool, error) { return false, errors.New("process elevation is only available on Windows") }
