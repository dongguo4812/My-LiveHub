//go:build windows

package shared

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createNoWindow = 0x08000000
	processQueryLimitedInformation = 0x1000
	tokenQuery = 0x0008
	tokenElevation = 20
	stillActive = 259
)

var (
	sharedKernel32 = syscall.NewLazyDLL("kernel32.dll")
	sharedOpenProcess = sharedKernel32.NewProc("OpenProcess")
	sharedGetExitCodeProcess = sharedKernel32.NewProc("GetExitCodeProcess")
	sharedCloseHandle = sharedKernel32.NewProc("CloseHandle")
	sharedAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	sharedOpenProcessToken = sharedAdvapi32.NewProc("OpenProcessToken")
	sharedGetTokenInformation = sharedAdvapi32.NewProc("GetTokenInformation")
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

func processIsElevated(pid int) (bool, error) {
	if pid <= 0 { return false, fmt.Errorf("invalid worker PID: %d", pid) }
	handle, _, callErr := sharedOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(uint32(pid)))
	if handle == 0 { return false, fmt.Errorf("open worker process %d: %w", pid, callErr) }
	defer sharedCloseHandle.Call(handle)
	var token uintptr
	ok, _, callErr := sharedOpenProcessToken.Call(handle, tokenQuery, uintptr(unsafe.Pointer(&token)))
	if ok == 0 { return false, fmt.Errorf("open worker process token: %w", callErr) }
	defer sharedCloseHandle.Call(token)
	var elevation uint32
	var returned uint32
	ok, _, callErr = sharedGetTokenInformation.Call(token, tokenElevation, uintptr(unsafe.Pointer(&elevation)), unsafe.Sizeof(elevation), uintptr(unsafe.Pointer(&returned)))
	if ok == 0 { return false, fmt.Errorf("read worker token elevation: %w", callErr) }
	if returned < uint32(unsafe.Sizeof(elevation)) { return false, fmt.Errorf("worker token elevation response was truncated") }
	return elevation != 0, nil
}
