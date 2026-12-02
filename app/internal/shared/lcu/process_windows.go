//go:build windows

package lcu

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

const (
	th32csSnapProcess = 0x00000002
	maxPath           = 260
)

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	BasePriority    int32
	Flags           uint32
	ExeFile         [maxPath]uint16
}

var (
	kernel32Process          = syscall.NewLazyDLL("kernel32.dll")
	createToolhelp32Snapshot = kernel32Process.NewProc("CreateToolhelp32Snapshot")
	process32FirstW          = kernel32Process.NewProc("Process32FirstW")
	process32NextW           = kernel32Process.NewProc("Process32NextW")
)

// queryLeagueClientProcess detects LeagueClientUx without launching PowerShell,
// a console host, or an elevated helper. Credentials are read from the latest
// client-session log and validated against the live LCU endpoint.
func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	pid, err := getLeagueClientPID(ctx)
	if err != nil {
		return nil, err
	}
	if pid == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal([]processInfo{{Name: "LeagueClientUx.exe", ProcessID: pid}})
}

func getLeagueClientPID(ctx context.Context) (int, error) {
	if ctx == nil {
		return 0, fmt.Errorf("LCU process query context is nil")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	handle, _, callErr := createToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if handle == ^uintptr(0) {
		return 0, fmt.Errorf("创建 Windows 进程快照失败：%w", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(handle))

	var entry processEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	ok, _, callErr := process32FirstW.Call(handle, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		return 0, fmt.Errorf("读取 Windows 进程快照失败：%w", callErr)
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), "LeagueClientUx.exe") {
			return int(entry.ProcessID), nil
		}
		ok, _, _ = process32NextW.Call(handle, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			return 0, nil
		}
	}
}
