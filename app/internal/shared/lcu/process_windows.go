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
	"os"
	"strconv"
	"sync"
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

// queryLeagueClientProcess uses native Windows APIs and obtains the command
// line through a narrowly-scoped elevated helper when the client runs elevated.
func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	pid, err := getLeagueClientPID(ctx)
	if err != nil { return nil, err }
	if pid == 0 { return []byte("[]"), nil }
	record := processInfo{Name: "LeagueClientUx.exe", ProcessID: pid}
	if commandLine, commandErr := getLeagueClientCommandLine(pid); commandErr == nil {
		record.CommandLine = commandLine
	}
	// Preserve the established log fallback when UAC is declined or Windows
	// denies access; the failed PID result is cached to avoid repeated prompts.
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

// getLeagueClientCommandLine uses one cached UAC-authorized helper per client PID.
// A denied UAC prompt is cached too, preventing repeated prompts every scan.
var elevatedQueryCache = struct {
	sync.Mutex
	values map[int]queryResult
}{values: make(map[int]queryResult)}
type queryResult struct { commandLine string; err error }

func getLeagueClientCommandLine(pid int) (string, error) {
	if pid <= 0 { return "", fmt.Errorf("invalid LeagueClientUx PID") }
	elevatedQueryCache.Lock()
	if cached, ok := elevatedQueryCache.values[pid]; ok {
		elevatedQueryCache.Unlock()
		return cached.commandLine, cached.err
	}
	elevatedQueryCache.Unlock()
	commandLine, err := runElevatedCommandLineQuery(pid)
	elevatedQueryCache.Lock()
	elevatedQueryCache.values[pid] = queryResult{commandLine: commandLine, err: err}
	elevatedQueryCache.Unlock()
	return commandLine, err
}

// getLeagueClientCommandLineDirect is called only by the elevated helper.
func getLeagueClientCommandLineDirect(pid int) (string, error) {
	if pid <= 0 { return "", fmt.Errorf("invalid LeagueClientUx PID") }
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

// ShellExecuteExW starts this executable in the normal Windows "runas" flow.
// The helper has no window, does not start a shell, and returns only the command
// line through a per-request temporary file.
type shellExecuteInfo struct {
	cbSize uint32
	fMask uint32
	hwnd uintptr
	lpVerb *uint16
	lpFile *uint16
	lpParameters *uint16
	lpDirectory *uint16
	nShow int32
	hInstApp uintptr
	lpIDList uintptr
	lpClass *uint16
	hkeyClass uintptr
	dwHotKey uint32
	hIcon uintptr
	hProcess syscall.Handle
}

var (
	shell32LCU = syscall.NewLazyDLL("shell32.dll")
	shellExecuteExW = shell32LCU.NewProc("ShellExecuteExW")
	waitForSingleObject = kernel32Process.NewProc("WaitForSingleObject")
	getExitCodeProcess = kernel32Process.NewProc("GetExitCodeProcess")
	advapi32LCU = syscall.NewLazyDLL("advapi32.dll")
	openProcessTokenLCU = advapi32LCU.NewProc("OpenProcessToken")
	getTokenInformationLCU = advapi32LCU.NewProc("GetTokenInformation")
)

func runElevatedCommandLineQuery(pid int) (string, error) {
	executable, err := os.Executable()
	if err != nil { return "", fmt.Errorf("定位程序文件失败：%w", err) }
	resultFile, err := os.CreateTemp("", "my-livehub-lcu-*.tmp")
	if err != nil { return "", fmt.Errorf("创建 LCU 查询临时文件失败：%w", err) }
	resultPath := resultFile.Name()
	_ = resultFile.Close()
	_ = os.Remove(resultPath)
	defer os.Remove(resultPath)
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil { return "", err }
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil { return "", err }
	parameters, err := syscall.UTF16PtrFromString(fmt.Sprintf("--lcu-query-helper %d %q", pid, resultPath))
	if err != nil { return "", err }
	info := shellExecuteInfo{
		cbSize: uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask: 0x00000040, // SEE_MASK_NOCLOSEPROCESS
		lpVerb: verb, lpFile: file, lpParameters: parameters, nShow: 0,
	}
	ok, _, callErr := shellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return "", fmt.Errorf("请求 Windows 管理员授权失败：%w", callErr)
	}
	if info.hProcess == 0 { return "", fmt.Errorf("管理员查询进程句柄不可用") }
	defer syscall.CloseHandle(info.hProcess)
	wait, _, waitErr := waitForSingleObject.Call(uintptr(info.hProcess), 15000)
	if wait != 0 { return "", fmt.Errorf("等待管理员查询进程失败或超时：%w", waitErr) }
	var exitCode uint32
	ok, _, exitErr := getExitCodeProcess.Call(uintptr(info.hProcess), uintptr(unsafe.Pointer(&exitCode)))
	if ok == 0 || exitCode != 0 { return "", fmt.Errorf("管理员查询进程执行失败（退出码 %d）：%w", exitCode, exitErr) }
	raw, err := os.ReadFile(resultPath)
	if err != nil { return "", fmt.Errorf("读取管理员查询结果失败：%w", err) }
	commandLine := strings.TrimSpace(string(raw))
	if commandLine == "" { return "", fmt.Errorf("管理员查询未返回 LeagueClientUx 命令行") }
	return commandLine, nil
}

// RunElevatedQueryHelper is dispatched before Wails, single-instance handling,
// configuration loading, or any user-visible application startup.
func RunElevatedQueryHelper(args []string) int {
	if len(args) != 4 || args[1] != "--lcu-query-helper" { return 2 }
	pid, err := strconv.Atoi(args[2])
	if err != nil || pid <= 0 { return 2 }
	if !currentProcessIsElevated() { return 3 }
	commandLine, err := getLeagueClientCommandLineDirect(pid)
	if err != nil { return 4 }
	if err := os.WriteFile(args[3], []byte(commandLine), 0o600); err != nil { return 5 }
	return 0
}

func currentProcessIsElevated() bool {
	var token syscall.Handle
	ok, _, _ := openProcessTokenLCU.Call(^uintptr(0), 0x0008, uintptr(unsafe.Pointer(&token))) // TOKEN_QUERY
	if ok == 0 { return false }
	defer syscall.CloseHandle(token)
	var elevation uint32
	var returned uint32
	ok, _, _ = getTokenInformationLCU.Call(uintptr(token), 20, uintptr(unsafe.Pointer(&elevation)), unsafe.Sizeof(elevation), uintptr(unsafe.Pointer(&returned))) // TokenElevation
	return ok != 0 && elevation != 0
}
