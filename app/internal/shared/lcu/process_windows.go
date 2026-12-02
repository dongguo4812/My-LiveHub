//go:build windows

package lcu

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

const (
	th32csSnapProcess = 0x00000002
	maxPath = 260
	processQueryInformation = 0x0400
	processVMRead = 0x0010
)

type processBasicInformation struct {
	Reserved1 uintptr
	PebBaseAddress uintptr
	Reserved2 [2]uintptr
	UniqueProcessID uintptr
	Reserved3 uintptr
}

type processEntry32 struct {
	Size uint32
	Usage uint32
	ProcessID uint32
	DefaultHeapID uintptr
	ModuleID uint32
	Threads uint32
	ParentProcessID uint32
	BasePriority int32
	Flags uint32
	ExeFile [maxPath]uint16
}

var (
	kernel32Process = syscall.NewLazyDLL("kernel32.dll")
	createToolhelp32Snapshot = kernel32Process.NewProc("CreateToolhelp32Snapshot")
	process32FirstW = kernel32Process.NewProc("Process32FirstW")
	process32NextW = kernel32Process.NewProc("Process32NextW")
	openProcess = kernel32Process.NewProc("OpenProcess")
	readProcessMemory = kernel32Process.NewProc("ReadProcessMemory")
	ntdll = syscall.NewLazyDLL("ntdll.dll")
	ntQueryInformationProcess = ntdll.NewProc("NtQueryInformationProcess")
)

// queryLeagueClientProcess uses native Windows APIs only. It never starts
// PowerShell, cmd.exe, or an elevated helper process during LCU polling.
func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	pid, err := getLeagueClientPID(ctx)
	if err != nil {
		return nil, err
	}
	if pid == 0 {
		return []byte("[]"), nil
	}
	record := processInfo{Name: "LeagueClientUx.exe", ProcessID: pid}
	if commandLine, commandErr := getLeagueClientCommandLine(pid); commandErr == nil {
		record.CommandLine = commandLine
	}
	return json.Marshal([]processInfo{record})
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

// getLeagueClientCommandLine reads the target process PEB without elevation.
// If access is denied (for example, because League runs at a higher integrity
// level), discovery safely falls back to the newest session log.
func getLeagueClientCommandLine(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid LeagueClientUx PID")
	}
	handle, _, callErr := openProcess.Call(processQueryInformation|processVMRead, 0, uintptr(uint32(pid)))
	if handle == 0 {
		return "", fmt.Errorf("打开 LeagueClientUx 进程失败：%w", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(handle))

	var basic processBasicInformation
	var returned uint32
	status, _, _ := ntQueryInformationProcess.Call(
		handle, 0,
		uintptr(unsafe.Pointer(&basic)),
		uintptr(unsafe.Sizeof(basic)),
		uintptr(unsafe.Pointer(&returned)),
	)
	if int32(status) < 0 || basic.PebBaseAddress == 0 {
		return "", fmt.Errorf("读取 LeagueClientUx PEB 失败：NTSTATUS 0x%08x", uint32(status))
	}

	pointerSize := int(unsafe.Sizeof(uintptr(0)))
	parameterOffset, commandLineOffset := uintptr(0x10), uintptr(0x40)
	if pointerSize == 8 {
		parameterOffset, commandLineOffset = 0x20, 0x70
	}
	var parameterBytes [8]byte
	if !readRemoteProcessMemory(handle, basic.PebBaseAddress+parameterOffset, parameterBytes[:pointerSize]) {
		return "", fmt.Errorf("读取 LeagueClientUx 进程参数指针失败")
	}
	var parameters uintptr
	if pointerSize == 8 {
		parameters = uintptr(binary.LittleEndian.Uint64(parameterBytes[:8]))
	} else {
		parameters = uintptr(binary.LittleEndian.Uint32(parameterBytes[:4]))
	}
	if parameters == 0 {
		return "", fmt.Errorf("LeagueClientUx 进程参数为空")
	}

	headerSize := 8 + pointerSize
	var commandLineHeader [16]byte
	if !readRemoteProcessMemory(handle, parameters+commandLineOffset, commandLineHeader[:headerSize]) {
		return "", fmt.Errorf("读取 LeagueClientUx 命令行描述符失败")
	}
	length := int(binary.LittleEndian.Uint16(commandLineHeader[:2]))
	if length < 2 || length > 32766 || length%2 != 0 {
		return "", fmt.Errorf("LeagueClientUx 命令行长度无效：%d", length)
	}
	var buffer uintptr
	if pointerSize == 8 {
		buffer = uintptr(binary.LittleEndian.Uint64(commandLineHeader[8:16]))
	} else {
		buffer = uintptr(binary.LittleEndian.Uint32(commandLineHeader[4:8]))
	}
	if buffer == 0 {
		return "", fmt.Errorf("LeagueClientUx 命令行缓冲区为空")
	}
	raw := make([]byte, length)
	if !readRemoteProcessMemory(handle, buffer, raw) {
		return "", fmt.Errorf("读取 LeagueClientUx 命令行内容失败")
	}
	units := make([]uint16, length/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
	}
	return syscall.UTF16ToString(units), nil
}

func readRemoteProcessMemory(process uintptr, address uintptr, buffer []byte) bool {
	if len(buffer) == 0 {
		return true
	}
	var read uintptr
	ok, _, _ := readProcessMemory.Call(
		process,
		address,
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(len(buffer)),
		uintptr(unsafe.Pointer(&read)),
	)
	return ok != 0 && read == uintptr(len(buffer))
}
