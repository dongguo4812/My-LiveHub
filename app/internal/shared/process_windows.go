//go:build windows

package shared

import (
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createNoWindow = 0x08000000
	processQueryLimitedInformation = 0x1000
	stillActive = 259
)

var (
	sharedKernel32 = syscall.NewLazyDLL("kernel32.dll")
	sharedOpenProcess = sharedKernel32.NewProc("OpenProcess")
	sharedGetExitCodeProcess = sharedKernel32.NewProc("GetExitCodeProcess")
)

func configureBackgroundProcess(command *exec.Cmd) {
	if command == nil {
		return
	}
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

// Treat access-denied and unexpected API errors as "possibly alive" so cleanup
// never races a protected process or PyInstaller's _MEI cleanup.
func processIsRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, _, callErr := sharedOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(uint32(pid)))
	if handle == 0 {
		if errno, ok := callErr.(syscall.Errno); ok && errno == 87 {
			return false // ERROR_INVALID_PARAMETER: PID no longer exists.
		}
		return true
	}
	defer syscall.CloseHandle(syscall.Handle(handle))
	var exitCode uint32
	ok, _, _ := sharedGetExitCodeProcess.Call(handle, uintptr(unsafe.Pointer(&exitCode)))
	return ok == 0 || exitCode == stillActive
}
