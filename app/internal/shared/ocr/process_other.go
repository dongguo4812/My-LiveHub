//go:build !windows

package ocr

import "os/exec"

func configureBackgroundProcess(*exec.Cmd) {}
