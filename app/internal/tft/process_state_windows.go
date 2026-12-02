//go:build windows

package tft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	tftKernel32 = syscall.NewLazyDLL("kernel32.dll")
	tftUser32Process = syscall.NewLazyDLL("user32.dll")
	tftCreateToolhelp32Snapshot = tftKernel32.NewProc("CreateToolhelp32Snapshot")
	tftProcess32FirstW = tftKernel32.NewProc("Process32FirstW")
	tftProcess32NextW = tftKernel32.NewProc("Process32NextW")
	tftCloseHandle = tftKernel32.NewProc("CloseHandle")
	tftEnumWindows = tftUser32Process.NewProc("EnumWindows")
	tftGetWindowThreadProcessID = tftUser32Process.NewProc("GetWindowThreadProcessId")
	tftIsWindowVisible = tftUser32Process.NewProc("IsWindowVisible")
	tftGetWindowTextW = tftUser32Process.NewProc("GetWindowTextW")
)

const tftTH32CS_SNAPPROCESS = 0x00000002

type tftProcessEntry32 struct {
	Size              uint32
	Usage             uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	Threads           uint32
	ParentProcessID   uint32
	PriorityClassBase int32
	Flags             uint32
	ExeFile           [260]uint16
}

type tftNativeProcessRecord struct {
	ProcessId    uint32
	WindowHandle uintptr
	WindowTitle  string
}

var (
	tftWindowEnumMu sync.Mutex
	tftWindowPIDIndex map[uint32]int
	tftWindowRecords []tftNativeProcessRecord
	tftEnumWindowsCallback = syscall.NewCallback(func(hwnd, _ uintptr, _ uintptr, _ uintptr) uintptr {
		var pid uint32
		tftGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		index, exists := tftWindowPIDIndex[pid]
		if !exists { return 1 }
		visible, _, _ := tftIsWindowVisible.Call(hwnd)
		if visible == 0 { return 1 }
		title := make([]uint16, 512)
		length, _, _ := tftGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		if length == 0 { return 1 }
		tftWindowRecords[index].WindowHandle = hwnd
		tftWindowRecords[index].WindowTitle = syscall.UTF16ToString(title[:length])
		return 1
	})
)

func queryTFTProcessState(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, _, callErr := tftCreateToolhelp32Snapshot.Call(tftTH32CS_SNAPPROCESS, 0)
	if snapshot == 0 || snapshot == ^uintptr(0) {
		if callErr != syscall.Errno(0) {
			return nil, fmt.Errorf("创建 Windows 进程快照失败: %w", callErr)
		}
		return nil, errors.New("创建 Windows 进程快照失败")
	}
	defer tftCloseHandle.Call(snapshot)

	entry := tftProcessEntry32{Size: uint32(unsafe.Sizeof(tftProcessEntry32{}))}
	ok, _, _ := tftProcess32FirstW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	var records []tftNativeProcessRecord
	for ok != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "TFTTencentClient-Win64-Shipping.exe") {
			records = append(records, tftNativeProcessRecord{ProcessId: entry.ProcessID})
		}
		entry = tftProcessEntry32{Size: uint32(unsafe.Sizeof(tftProcessEntry32{}))}
		ok, _, _ = tftProcess32NextW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	}
	if len(records) == 0 {
		return json.Marshal([]tftNativeProcessRecord{})
	}

	tftWindowEnumMu.Lock()
	defer tftWindowEnumMu.Unlock()
	tftWindowPIDIndex = make(map[uint32]int, len(records))
	tftWindowRecords = records
	for i := range records { tftWindowPIDIndex[records[i].ProcessId] = i }
	tftEnumWindows.Call(tftEnumWindowsCallback, 0)
	result := tftWindowRecords
	tftWindowRecords = nil
	tftWindowPIDIndex = nil
	return json.Marshal(result)
}
