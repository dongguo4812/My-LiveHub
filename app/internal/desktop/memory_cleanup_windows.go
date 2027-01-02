//go:build windows

package desktop

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const processSetQuota = 0x0100

var emptyWorkingSetProc = windows.NewLazySystemDLL("psapi.dll").NewProc("EmptyWorkingSet")

// trimApplicationWorkingSets trims only the current application and its
// descendant WebView2 processes. It does not terminate processes or discard
// private committed memory; Windows may page working-set contents back in.
func trimApplicationWorkingSets() (int, error) {
	if err := emptyOneWorkingSet(windows.CurrentProcess()); err != nil {
		return 0, err
	}

	currentPID := uint32(windows.GetCurrentProcessId())
	processes, err := snapshotProcesses()
	if err != nil {
		return 0, err
	}
	parents := make([]processParent, 0, len(processes))
	for _, process := range processes {
		parents = append(parents, processParent{PID: process.ProcessID, ParentPID: process.ParentProcessID})
	}
	descendants := collectDescendantProcessIDs(currentPID, parents)

	trimmed := 0
	var firstErr error
	for _, process := range processes {
		if _, owned := descendants[process.ProcessID]; !owned {
			continue
		}
		if !strings.EqualFold(windows.UTF16ToString(process.ExeFile[:]), "msedgewebview2.exe") {
			continue
		}
		handle, openErr := windows.OpenProcess(processQueryInformation|processSetQuota, false, process.ProcessID)
		if openErr != nil {
			if firstErr == nil { firstErr = openErr }
			continue
		}
		trimErr := emptyOneWorkingSet(handle)
		_ = windows.CloseHandle(handle)
		if trimErr != nil {
			if firstErr == nil { firstErr = trimErr }
			continue
		}
		trimmed++
	}
	return trimmed, firstErr
}

func emptyOneWorkingSet(process windows.Handle) error {
	ok, _, callErr := emptyWorkingSetProc.Call(uintptr(process))
	if ok != 0 {
		return nil
	}
	if callErr != syscall.Errno(0) {
		return callErr
	}
	return errors.New("EmptyWorkingSet failed")
}

var _ = unsafe.Sizeof(uintptr(0))
