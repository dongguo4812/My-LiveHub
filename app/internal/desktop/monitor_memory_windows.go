//go:build windows

package desktop

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	th32csSnapProcess = 0x00000002
	processQueryInformation = 0x0400
	processVMRead = 0x0010
)

type processEntry32 struct {
	Size              uint32
	Usage             uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	Threads           uint32
	ParentProcessID   uint32
	PriorityClassBase int32
	Flags             uint32
	ExeFile           [windows.MAX_PATH]uint16
}

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

var (
	createToolhelp32SnapshotProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateToolhelp32Snapshot")
	process32FirstWProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("Process32FirstW")
	process32NextWProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("Process32NextW")
	getProcessMemoryInfoProc = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
)

type WebView2ProcessSnapshot struct {
	ProcessID uint32
	WorkingSetBytes uint64
	PrivateBytes uint64
}

func readWebView2ProcessSnapshots() ([]WebView2ProcessSnapshot, error) {
	currentPID := uint32(windows.GetCurrentProcessId())
	processes, err := snapshotProcesses()
	if err != nil { return nil, err }
	parents := make([]processParent, 0, len(processes))
	for _, process := range processes { parents = append(parents, processParent{PID: process.ProcessID, ParentPID: process.ParentProcessID}) }
	owned := collectDescendantProcessIDs(currentPID, parents)
	result := make([]WebView2ProcessSnapshot, 0)
	for _, process := range processes {
		if _, ok := owned[process.ProcessID]; !ok { continue }
		if !strings.EqualFold(windows.UTF16ToString(process.ExeFile[:]), "msedgewebview2.exe") { continue }
		memory, memoryErr := readPIDProcessMemory(process.ProcessID)
		if memoryErr != nil { continue }
		result = append(result, WebView2ProcessSnapshot{ProcessID: process.ProcessID, WorkingSetBytes: memory.WorkingSetBytes, PrivateBytes: memory.PrivateBytes})
	}
	return result, nil
}

func readProcessMemorySnapshot() (ProcessMemorySnapshot, error) {
	currentPID := uint32(windows.GetCurrentProcessId())
	result := ProcessMemorySnapshot{ProcessID: currentPID}
	current, err := readOneProcessMemory(windows.CurrentProcess())
	if err != nil {
		return ProcessMemorySnapshot{}, err
	}
	result.ProcessWorkingSetBytes = current.WorkingSetBytes
	result.ProcessPrivateBytes = current.PrivateBytes

	processes, err := snapshotProcesses()
	if err != nil {
		return ProcessMemorySnapshot{}, err
	}
	parents := make([]processParent, 0, len(processes))
	for _, process := range processes {
		parents = append(parents, processParent{PID: process.ProcessID, ParentPID: process.ParentProcessID})
	}
	descendants := collectDescendantProcessIDs(currentPID, parents)
	result.ApplicationProcesses = append(result.ApplicationProcesses, ApplicationProcessMemorySnapshot{
		ProcessID: currentPID,
		Name: "My-LiveHub",
		WorkingSetBytes: current.WorkingSetBytes,
		PrivateBytes: current.PrivateBytes,
	})
	result.ApplicationProcessCount = 1
	result.ApplicationWorkingSetBytes = current.WorkingSetBytes
	result.ApplicationPrivateBytes = current.PrivateBytes

	for _, process := range processes {
		if _, owned := descendants[process.ProcessID]; !owned {
			continue
		}
		name := windows.UTF16ToString(process.ExeFile[:])
		memory, memoryErr := readPIDProcessMemory(process.ProcessID)
		if memoryErr != nil {
			continue
		}
		result.ApplicationProcessCount++
		result.ApplicationWorkingSetBytes += memory.WorkingSetBytes
		result.ApplicationPrivateBytes += memory.PrivateBytes
		result.ApplicationProcesses = append(result.ApplicationProcesses, ApplicationProcessMemorySnapshot{
			ProcessID: process.ProcessID,
			ParentProcessID: process.ParentProcessID,
			Name: name,
			WorkingSetBytes: memory.WorkingSetBytes,
			PrivateBytes: memory.PrivateBytes,
		})
		if strings.EqualFold(name, "msedgewebview2.exe") {
			result.WebView2ProcessCount++
			result.WebView2WorkingSetBytes += memory.WorkingSetBytes
			result.WebView2PrivateBytes += memory.PrivateBytes
		}
	}
	return result, nil
}

func snapshotProcesses() ([]processEntry32, error) {
	handle, _, callErr := createToolhelp32SnapshotProc.Call(th32csSnapProcess, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		if callErr != syscall.Errno(0) {
			return nil, callErr
		}
		return nil, errors.New("CreateToolhelp32Snapshot failed")
	}
	defer windows.CloseHandle(windows.Handle(handle))
	entry := processEntry32{Size: uint32(unsafe.Sizeof(processEntry32{}))}
	ok, _, firstErr := process32FirstWProc.Call(handle, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		if firstErr != syscall.Errno(0) {
			return nil, firstErr
		}
		return nil, errors.New("Process32FirstW failed")
	}
	var result []processEntry32
	for {
		result = append(result, entry)
		entry = processEntry32{Size: uint32(unsafe.Sizeof(processEntry32{}))}
		ok, _, nextErr := process32NextWProc.Call(handle, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			if nextErr != syscall.Errno(0) && nextErr != windows.ERROR_NO_MORE_FILES {
				return nil, nextErr
			}
			break
		}
	}
	return result, nil
}

type oneProcessMemory struct {
	WorkingSetBytes uint64
	PrivateBytes    uint64
}

func readOneProcessMemory(process windows.Handle) (oneProcessMemory, error) {
	var counters processMemoryCountersEx
	counters.CB = uint32(unsafe.Sizeof(counters))
	ok, _, callErr := getProcessMemoryInfoProc.Call(
		uintptr(process),
		uintptr(unsafe.Pointer(&counters)),
		uintptr(counters.CB),
	)
	if ok == 0 {
		if callErr != syscall.Errno(0) {
			return oneProcessMemory{}, callErr
		}
		return oneProcessMemory{}, errors.New("GetProcessMemoryInfo failed")
	}
	return oneProcessMemory{
		WorkingSetBytes: uint64(counters.WorkingSetSize),
		PrivateBytes:    uint64(counters.PrivateUsage),
	}, nil
}

func readPIDProcessMemory(pid uint32) (oneProcessMemory, error) {
	handle, err := windows.OpenProcess(processQueryInformation|processVMRead, false, pid)
	if err != nil {
		return oneProcessMemory{}, err
	}
	defer windows.CloseHandle(handle)
	return readOneProcessMemory(handle)
}

