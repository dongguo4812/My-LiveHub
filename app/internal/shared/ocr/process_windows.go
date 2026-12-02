//go:build windows

package ocr

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func configureBackgroundProcess(command *exec.Cmd) {
	if command == nil {
		return
	}
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
