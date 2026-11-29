//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

const processCommandLineInformation = 60

type processCommandLine struct {
	Length uint16
	MaximumLength uint16
	Buffer uintptr
}

type memoryWindowHandle struct {
	name string
	hwnd uintptr
}

type childWindowEvidence struct {
	windowName string
	windowHWND uintptr
	childHWND uintptr
	childClass string
	pid uint32
}

var (
	ntQueryInformationProcessProc = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationProcess")
	enumChildWindowsMemoryProc = windows.NewLazySystemDLL("user32.dll").NewProc("EnumChildWindows")
	getWindowThreadProcessIDMemoryProc = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowThreadProcessId")
	getClassNameMemoryProc = windows.NewLazySystemDLL("user32.dll").NewProc("GetClassNameW")
)

func collectMemoryInvestigationProcesses(app *application.App, sampledAt time.Time) ([]MemoryInvestigationProcess, error) {
	entries, err := snapshotProcesses()
	if err != nil { return nil, fmt.Errorf("enumerate Windows processes: %w", err) }
	parents := make([]processParent, 0, len(entries))
	for _, entry := range entries { parents = append(parents, processParent{PID: entry.ProcessID, ParentPID: entry.ParentProcessID}) }
	owned := collectDescendantProcessIDs(uint32(windows.GetCurrentProcessId()), parents)
	childEvidence := collectMemoryChildWindowEvidence(collectMemoryWindowHandles(app))
	result := make([]MemoryInvestigationProcess, 0)
	for _, entry := range entries {
		if _, ok := owned[entry.ProcessID]; !ok { continue }
		executable := windows.UTF16ToString(entry.ExeFile[:])
		if !strings.EqualFold(executable, "msedgewebview2.exe") { continue }
		process, processErr := readMemoryInvestigationProcess(entry, sampledAt)
		if processErr != nil {
			process = MemoryInvestigationProcess{PID: entry.ProcessID, ParentPID: entry.ParentProcessID, ProcessKey: fmt.Sprintf("%d:unknown", entry.ProcessID), Executable: executable, ProcessType: "unknown", MappingStatus: "unmapped", SampledAt: sampledAt, MemoryError: processErr.Error(), WindowCandidates: []MemoryInvestigationWindowCandidate{}}
		}
		candidateByWindow := make(map[string]childWindowEvidence)
		for _, evidence := range childEvidence {
			if evidence.pid != entry.ProcessID { continue }
			previous, exists := candidateByWindow[evidence.windowName]
			if !exists || strings.Contains(evidence.childClass, "RenderWidgetHost") || (strings.Contains(evidence.childClass, "Chrome") && !strings.Contains(previous.childClass, "Chrome")) {
				candidateByWindow[evidence.windowName] = evidence
			}
		}
		for _, evidence := range candidateByWindow {
			process.WindowCandidates = append(process.WindowCandidates, MemoryInvestigationWindowCandidate{
				WindowName: evidence.windowName, HWND: fmt.Sprintf("0x%X", evidence.windowHWND),
				ChildHWND: fmt.Sprintf("0x%X", evidence.childHWND), ChildClass: evidence.childClass,
				Evidence: "EnumChildWindows + GetWindowThreadProcessId：子窗口所属 PID 与此进程一致；属于窗口关联候选，非 WebView2 官方 ProcessInfos 确认",
			})
		}
		sort.Slice(process.WindowCandidates, func(i, j int) bool { return process.WindowCandidates[i].WindowName < process.WindowCandidates[j].WindowName })
		switch len(process.WindowCandidates) {
		case 0: process.MappingStatus = "unmapped"
		case 1: process.MappingStatus = "candidate"
		default: process.MappingStatus = "ambiguous"
		}
		result = append(result, process)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PID < result[j].PID })
	return result, nil
}

func readMemoryInvestigationProcess(entry processEntry32, sampledAt time.Time) (MemoryInvestigationProcess, error) {
	handle, err := windows.OpenProcess(processQueryInformation|processVMRead, false, entry.ProcessID)
	if err != nil { return MemoryInvestigationProcess{}, err }
	defer windows.CloseHandle(handle)
	memory, memoryErr := readOneProcessMemory(handle)
	commandLine, commandLineErr := readMemoryProcessCommandLine(handle)
	imagePath, imageErr := readMemoryProcessImagePath(handle)
	startedAt, startErr := readMemoryProcessStartTime(handle)
	processType := classifyWebView2Process(commandLine)
	key := fmt.Sprintf("%d:%d", entry.ProcessID, startedAt.UnixNano())
	if startErr != nil { key = fmt.Sprintf("%d:unknown", entry.ProcessID) }
	result := MemoryInvestigationProcess{
		PID: entry.ProcessID, ParentPID: entry.ParentProcessID, ProcessKey: key,
		ProcessType: processType, Executable: windows.UTF16ToString(entry.ExeFile[:]),
		CommandLine: commandLine, StartTime: startedAt, WorkingSetBytes: memory.WorkingSetBytes,
		PrivateBytes: memory.PrivateBytes, WindowCandidates: []MemoryInvestigationWindowCandidate{},
		MappingStatus: "unmapped", SampledAt: sampledAt,
	}
	if commandLineErr != nil { result.CommandLineError = commandLineErr.Error() }
	if imageErr == nil && imagePath != "" { result.Executable = imagePath } else if imageErr != nil { result.ImagePathError = imageErr.Error() }
	if memoryErr != nil { result.MemoryError = memoryErr.Error() }
	if startErr != nil { result.StartTimeError = startErr.Error() }
	return result, nil
}

func readMemoryProcessCommandLine(handle windows.Handle) (string, error) {
	buffer := make([]byte, 64*1024)
	var returned uint32
	status, _, _ := ntQueryInformationProcessProc.Call(uintptr(handle), processCommandLineInformation, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&returned)))
	if status != 0 { return "", syscall.Errno(status) }
	value := *(*processCommandLine)(unsafe.Pointer(&buffer[0]))
	if value.Length == 0 { return "", nil }
	if value.Length%2 != 0 || value.Length > value.MaximumLength { return "", errors.New("process command line has invalid UTF-16 length") }
	base := uintptr(unsafe.Pointer(&buffer[0]))
	pointer := value.Buffer
	if pointer < base || pointer+uintptr(value.Length) > base+uintptr(len(buffer)) {
		if pointer+uintptr(value.Length) <= uintptr(len(buffer)) { pointer = base + pointer } else { return "", errors.New("process command line buffer pointer is outside the returned buffer") }
	}
	units := unsafe.Slice((*uint16)(unsafe.Pointer(pointer)), int(value.Length/2))
	return windows.UTF16ToString(units), nil
}

func readMemoryProcessImagePath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_PATH*4)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil { return "", err }
	return windows.UTF16ToString(buffer[:size]), nil
}

func readMemoryProcessStartTime(handle windows.Handle) (time.Time, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil { return time.Time{}, err }
	ticks := uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
	const windowsToUnixEpoch = uint64(116444736000000000)
	if ticks < windowsToUnixEpoch { return time.Time{}, errors.New("process creation time predates Unix epoch") }
	return time.Unix(0, int64(ticks-windowsToUnixEpoch)*100), nil
}

func classifyWebView2Process(commandLine string) string {
	lower := strings.ToLower(commandLine)
	switch {
	case strings.Contains(lower, "--type=renderer"): return "renderer"
	case strings.Contains(lower, "--type=gpu-process"): return "gpu"
	case strings.Contains(lower, "--type=utility"): return "utility"
	case strings.Contains(lower, "--type=crashpad-handler"): return "crashpad"
	case strings.Contains(lower, "--type="): return "other"
	case commandLine == "": return "unknown"
	default: return "browser"
	}
}

func collectMemoryWindowHandles(app *application.App) []memoryWindowHandle {
	if app == nil { return nil }
	result := make([]memoryWindowHandle, 0)
	for _, window := range app.Window.GetAll() {
		if window == nil { continue }
		hwnd := uintptr(window.NativeWindow())
		if hwnd == 0 { continue }
		result = append(result, memoryWindowHandle{name: window.Name(), hwnd: hwnd})
	}
	return result
}

func collectMemoryChildWindowEvidence(windowsList []memoryWindowHandle) []childWindowEvidence {
	result := make([]childWindowEvidence, 0)
	for _, window := range windowsList {
		window := window
		callback := syscall.NewCallback(func(child uintptr, _ uintptr) uintptr {
			var pid uint32
			getWindowThreadProcessIDMemoryProc.Call(child, uintptr(unsafe.Pointer(&pid)))
			if pid == 0 { return 1 }
			classBuffer := make([]uint16, 256)
			length, _, _ := getClassNameMemoryProc.Call(child, uintptr(unsafe.Pointer(&classBuffer[0])), uintptr(len(classBuffer)))
			className := ""
			if length > 0 { className = windows.UTF16ToString(classBuffer[:length]) }
			result = append(result, childWindowEvidence{windowName: window.name, windowHWND: window.hwnd, childHWND: child, childClass: className, pid: pid})
			return 1
		})
		enumChildWindowsMemoryProc.Call(window.hwnd, callback, 0)
	}
	return result
}
