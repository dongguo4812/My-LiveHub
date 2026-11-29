//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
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
	id uint
	hwnd uintptr
}

type childWindowEvidence struct {
	windowName string
	windowID uint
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
	if err != nil {
		return nil, fmt.Errorf("enumerate Windows processes: %w", err)
	}
	parents := make([]processParent, 0, len(entries))
	for _, entry := range entries {
		parents = append(parents, processParent{PID: entry.ProcessID, ParentPID: entry.ParentProcessID})
	}
	owned := collectDescendantProcessIDs(uint32(windows.GetCurrentProcessId()), parents)
	childEvidence := collectMemoryChildWindowEvidence(collectMemoryWindowHandles(app))
	webViewMappings, mappingErrors := collectMemoryInvestigationWebViewMappings(app)
	mappingsByPID := make(map[uint32][]memoryWebView2ProcessMapping)
	for _, mapping := range webViewMappings {
		mappingsByPID[mapping.PID] = append(mappingsByPID[mapping.PID], mapping)
	}
	result := make([]MemoryInvestigationProcess, 0)
	for _, entry := range entries {
		if _, ok := owned[entry.ProcessID]; !ok {
			continue
		}
		executable := windows.UTF16ToString(entry.ExeFile[:])
		if !strings.EqualFold(executable, "msedgewebview2.exe") {
			continue
		}
		process, processErr := readMemoryInvestigationProcess(entry, sampledAt)
		if processErr != nil {
			process = MemoryInvestigationProcess{
				PID: entry.ProcessID, ParentPID: entry.ParentProcessID,
				ProcessKey: fmt.Sprintf("%d:unknown", entry.ProcessID), Executable: executable,
				ProcessType: "unknown", MappingStatus: "unmapped", SampledAt: sampledAt,
				MemoryError: processErr.Error(), WindowCandidates: []MemoryInvestigationWindowCandidate{},
			}
		}
		// HWND ownership is retained as a weaker fallback only. Official
		// WebView2 Environment8 process membership is the confirmation source.
		candidates := make(map[string]MemoryInvestigationWindowCandidate)
		for _, evidence := range childEvidence {
			if evidence.pid != entry.ProcessID {
				continue
			}
			key := fmt.Sprintf("%s:%d", evidence.windowName, evidence.windowID)
			candidates[key] = MemoryInvestigationWindowCandidate{
				WindowName: evidence.windowName, WindowID: evidence.windowID,
				HWND: fmt.Sprintf("0x%X", evidence.windowHWND),
				ChildHWND: fmt.Sprintf("0x%X", evidence.childHWND), ChildClass: evidence.childClass,
				Evidence: "EnumChildWindows + GetWindowThreadProcessId：子窗口所属 PID 与此窗口匹配；仅为候选证据",
			}
		}
		for _, mapping := range mappingsByPID[entry.ProcessID] {
			key := fmt.Sprintf("%s:%d", mapping.WindowName, mapping.WindowID)
			candidates[key] = MemoryInvestigationWindowCandidate{
				WindowName: mapping.WindowName, WindowID: mapping.WindowID,
				WebViewInstanceID: mapping.WebViewInstanceID, HWND: fmt.Sprintf("0x%X", mapping.WindowHWND),
				ProcessKind: mapping.ProcessType,
				MappingSource: mapping.MappingSource,
				Evidence: mapping.MappingSource + "：该窗口 Environment 的官方进程集合包含此 PID",
			}
			process.ProcessType = mapping.ProcessType
			for _, frame := range mapping.Frames {
				process.AssociatedFrames = append(process.AssociatedFrames, MemoryInvestigationFrameAssociation{
					WindowID: mapping.WindowID, WebViewFrameID: frame.WebViewFrameID,
					ParentWebViewFrameID: frame.ParentFrameID, Name: frame.Name,
					URL: frame.URL, Kind: frame.Kind, MappingStatus: "webview_frame_confirmed",
				})
			}
		}
		for _, candidate := range candidates {
			process.WindowCandidates = append(process.WindowCandidates, candidate)
		}
		sort.Slice(process.WindowCandidates, func(i, j int) bool {
			if process.WindowCandidates[i].WindowName == process.WindowCandidates[j].WindowName {
				return process.WindowCandidates[i].WindowID < process.WindowCandidates[j].WindowID
			}
			return process.WindowCandidates[i].WindowName < process.WindowCandidates[j].WindowName
		})
		officialCount := 0
		for _, candidate := range process.WindowCandidates {
			if candidate.WebViewInstanceID != "" {
				officialCount++
			}
		}
		switch {
		case officialCount == 1 && len(process.WindowCandidates) == 1:
			process.MappingStatus = "confirmed"
		case officialCount > 1:
			process.MappingStatus = "shared"
		case len(process.WindowCandidates) == 1:
			process.MappingStatus = "candidate"
		case len(process.WindowCandidates) > 1:
			process.MappingStatus = "ambiguous"
		default:
			process.MappingStatus = "unmapped"
		}
		errorKeys := make([]string, 0, len(mappingErrors))
		for key := range mappingErrors { errorKeys = append(errorKeys, key) }
		sort.Strings(errorKeys)
		matchedError := false
		for _, candidate := range process.WindowCandidates {
			key := fmt.Sprintf("%s:%d", candidate.WindowName, candidate.WindowID)
			if message := mappingErrors[key]; message != "" {
				if process.MappingError != "" { process.MappingError += " | " }
				process.MappingError += key + ": " + message
				matchedError = true
			}
		}
		if len(process.WindowCandidates) == 0 && !matchedError {
			for _, key := range errorKeys {
				if message := mappingErrors[key]; message != "" {
					if process.MappingError != "" { process.MappingError += " | " }
					process.MappingError += key + ": " + message
				}
			}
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
	application.InvokeSync(func() {
		for _, window := range app.Window.GetAll() {
			if window == nil { continue }
			hwnd := uintptr(window.NativeWindow())
			if hwnd == 0 { continue }
			result = append(result, memoryWindowHandle{name: window.Name(), id: window.ID(), hwnd: hwnd})
		}
	})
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
			result = append(result, childWindowEvidence{windowName: window.name, windowID: window.id, windowHWND: window.hwnd, childHWND: child, childClass: className, pid: pid})
			return 1
		})
		enumChildWindowsMemoryProc.Call(window.hwnd, callback, 0)
	}
	return result
}


type memoryWebView2FrameInfo struct {
	WebViewFrameID string
	ParentFrameID string
	Name string
	URL string
	Kind string
}

type memoryWebView2ProcessMapping struct {
	PID uint32
	ProcessType string
	WindowName string
	WindowID uint
	WindowHWND uintptr
	WebViewInstanceID string
	MappingSource string
	Frames []memoryWebView2FrameInfo
}

type memoryWebView2Environment8GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var memoryWebView2Environment8IID = memoryWebView2Environment8GUID{
	Data1: 0xd6eb91dd, Data2: 0xc3d2, Data3: 0x45e5,
	Data4: [8]byte{0xbd, 0x29, 0x6d, 0xc2, 0xbc, 0x4d, 0xe9, 0xcf},
}

// Wails v3.1.0 does not expose Chromium.environment via application.Window.
// Read only the known Wails Windows implementation fields, and fail closed
// if the concrete type or field layout changes in a future Wails release.
func memoryWebView2EnvironmentPointer(window application.Window) (uintptr, error) {
	value := reflect.ValueOf(window)
	if value.Kind() != reflect.Ptr || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return 0, errors.New("Wails window is not a concrete WebviewWindow")
	}
	implField := value.Elem().FieldByName("impl")
	if !implField.IsValid() || implField.Kind() != reflect.Interface || !implField.CanAddr() {
		return 0, errors.New("Wails WebviewWindow.impl layout is unavailable")
	}
	implValue := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	implementation := implValue.Interface()
	implementationValue := reflect.ValueOf(implementation)
	if implementationValue.Kind() != reflect.Ptr || implementationValue.IsNil() ||
		implementationValue.Elem().Kind() != reflect.Struct ||
		implementationValue.Elem().Type().Name() != "windowsWebviewWindow" {
		return 0, fmt.Errorf("unexpected Wails Windows window implementation: %T", implementation)
	}
	chromiumField := implementationValue.Elem().FieldByName("chromium")
	if !chromiumField.IsValid() || chromiumField.Kind() != reflect.Ptr ||
		!chromiumField.CanAddr() || chromiumField.IsNil() {
		return 0, errors.New("Wails windowsWebviewWindow.chromium is unavailable")
	}
	chromiumValue := reflect.NewAt(chromiumField.Type(), unsafe.Pointer(chromiumField.UnsafeAddr())).Elem()
	chromium := chromiumValue.Interface()
	chromiumReflect := reflect.ValueOf(chromium)
	if chromiumReflect.Kind() != reflect.Ptr || chromiumReflect.IsNil() ||
		chromiumReflect.Elem().Kind() != reflect.Struct || chromiumReflect.Elem().Type().Name() != "Chromium" {
		return 0, fmt.Errorf("unexpected Wails Chromium implementation: %T", chromium)
	}
	environmentField := chromiumReflect.Elem().FieldByName("environment")
	if !environmentField.IsValid() || environmentField.Kind() != reflect.Ptr ||
		!environmentField.CanAddr() || environmentField.IsNil() ||
		environmentField.Type().Elem().Name() != "ICoreWebView2Environment" {
		return 0, errors.New("Wails Chromium.environment is unavailable or has an unexpected type")
	}
	environmentValue := reflect.NewAt(environmentField.Type(), unsafe.Pointer(environmentField.UnsafeAddr())).Elem()
	environment := environmentValue.Pointer()
	if environment == 0 {
		return 0, errors.New("WebView2 environment pointer is nil")
	}
	return environment, nil
}

func collectMemoryInvestigationWebViewMappings(app *application.App) ([]memoryWebView2ProcessMapping, map[string]string) {
	result := make([]memoryWebView2ProcessMapping, 0)
	failures := make(map[string]string)
	if app == nil {
		return result, failures
	}
	for _, window := range app.Window.GetAll() {
		if window == nil {
			continue
		}
		window := window
		var environment uintptr
		var beginErr error
		var done <-chan memoryProcessExtendedResult
		application.InvokeSync(func() {
			environment, beginErr = memoryWebView2EnvironmentPointer(window)
			if beginErr != nil {
				return
			}
			done, beginErr = beginMemoryWebView2ProcessExtendedInfos(environment, window)
		})
		key := fmt.Sprintf("%s:%d", window.Name(), window.ID())
		if beginErr != nil {
			// Environment13 is newer than Environment8. Keep the reliable
			// environment-to-process mapping as a fallback when frame details
			// are not supported by the installed WebView2 Runtime.
			var fallback []memoryWebView2ProcessMapping
			var fallbackErr error
			application.InvokeSync(func() {
				currentEnvironment, envErr := memoryWebView2EnvironmentPointer(window)
				if envErr != nil {
					fallbackErr = envErr
					return
				}
				fallback, fallbackErr = readMemoryWebView2ProcessInfos(currentEnvironment, window)
			})
			if fallbackErr != nil {
				failures[key] = fmt.Sprintf("extended frame mapping: %v; process mapping fallback: %v", beginErr, fallbackErr)
				continue
			}
			result = append(result, fallback...)
			failures[key] = fmt.Sprintf("Frame API unavailable; using Environment8 process mapping only: %v", beginErr)
			continue
		}
		select {
		case completed := <-done:
			if completed.Err != nil {
				var fallback []memoryWebView2ProcessMapping
				var fallbackErr error
				application.InvokeSync(func() {
					currentEnvironment, envErr := memoryWebView2EnvironmentPointer(window)
					if envErr != nil {
						fallbackErr = envErr
						return
					}
					fallback, fallbackErr = readMemoryWebView2ProcessInfos(currentEnvironment, window)
				})
				if fallbackErr != nil {
					failures[key] = fmt.Sprintf("extended frame mapping: %v; process mapping fallback: %v", completed.Err, fallbackErr)
					continue
				}
				result = append(result, fallback...)
				failures[key] = fmt.Sprintf("Frame API failed; using Environment8 process mapping only: %v", completed.Err)
				continue
			}
			result = append(result, completed.Mappings...)
		case <-time.After(5 * time.Second):
			var fallback []memoryWebView2ProcessMapping
			var fallbackErr error
			application.InvokeSync(func() {
				currentEnvironment, envErr := memoryWebView2EnvironmentPointer(window)
				if envErr != nil {
					fallbackErr = envErr
					return
				}
				fallback, fallbackErr = readMemoryWebView2ProcessInfos(currentEnvironment, window)
			})
			if fallbackErr != nil {
				failures[key] = fmt.Sprintf("GetProcessExtendedInfos timed out; Environment8 fallback failed: %v", fallbackErr)
				continue
			}
			result = append(result, fallback...)
			failures[key] = "GetProcessExtendedInfos callback timed out; Environment8 process mapping used, frame mapping unavailable"
		}
	}
	return result, failures
}

func readMemoryWebView2ProcessInfos(environment uintptr, window application.Window) ([]memoryWebView2ProcessMapping, error) {
	baseSlots := memoryCOMSlots(environment, 3)
	var environment8 uintptr
	hr, _, _ := syscall.SyscallN(baseSlots[0], environment,
		uintptr(unsafe.Pointer(&memoryWebView2Environment8IID)), uintptr(unsafe.Pointer(&environment8)))
	runtime.KeepAlive(&memoryWebView2Environment8IID)
	if int32(hr) < 0 || environment8 == 0 {
		return nil, fmt.Errorf("QueryInterface(IWebView2Environment8) failed: HRESULT 0x%08X", uint32(hr))
	}
	defer memoryCOMRelease(environment8)

	// Environment8 inherits Environment7, whose vtable has 16 slots before
	// AddProcessInfosChanged and RemoveProcessInfosChanged; GetProcessInfos is slot 18.
	environment8Slots := memoryCOMSlots(environment8, 19)
	var collection uintptr
	hr, _, _ = syscall.SyscallN(environment8Slots[18], environment8, uintptr(unsafe.Pointer(&collection)))
	if int32(hr) < 0 || collection == 0 {
		return nil, fmt.Errorf("GetProcessInfos failed: HRESULT 0x%08X", uint32(hr))
	}
	defer memoryCOMRelease(collection)

	collectionSlots := memoryCOMSlots(collection, 5)
	var count uint32
	hr, _, _ = syscall.SyscallN(collectionSlots[3], collection, uintptr(unsafe.Pointer(&count)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("process-info GetCount failed: HRESULT 0x%08X", uint32(hr))
	}
	if count > 4096 {
		return nil, fmt.Errorf("WebView2 returned unreasonable process-info count: %d", count)
	}
	windowID, windowName := window.ID(), window.Name()
	windowHWND := uintptr(window.NativeWindow())
	instanceID := fmt.Sprintf("%s:%d", windowName, windowID)
	result := make([]memoryWebView2ProcessMapping, 0, count)
	for index := uint32(0); index < count; index++ {
		var processInfo uintptr
		hr, _, _ = syscall.SyscallN(collectionSlots[4], collection,
			uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&processInfo)))
		if int32(hr) < 0 || processInfo == 0 {
			return result, fmt.Errorf("process-info GetValueAtIndex(%d) failed: HRESULT 0x%08X", index, uint32(hr))
		}
		processSlots := memoryCOMSlots(processInfo, 5)
		var pid int32
		hr, _, _ = syscall.SyscallN(processSlots[3], processInfo, uintptr(unsafe.Pointer(&pid)))
		if int32(hr) < 0 {
			memoryCOMRelease(processInfo)
			return result, fmt.Errorf("process-info GetProcessId(%d) failed: HRESULT 0x%08X", index, uint32(hr))
		}
		var kind uint32
		hr, _, _ = syscall.SyscallN(processSlots[4], processInfo, uintptr(unsafe.Pointer(&kind)))
		memoryCOMRelease(processInfo)
		if int32(hr) < 0 {
			return result, fmt.Errorf("process-info GetKind(%d) failed: HRESULT 0x%08X", index, uint32(hr))
		}
		if pid <= 0 {
			continue
		}
		result = append(result, memoryWebView2ProcessMapping{
			PID: uint32(pid), ProcessType: memoryWebView2ProcessKindName(kind),
			WindowName: windowName, WindowID: windowID, WindowHWND: windowHWND,
			WebViewInstanceID: instanceID, MappingSource: "ICoreWebView2Environment8.GetProcessInfos",
		})
	}
	return result, nil
}

func memoryCOMSlots(pointer uintptr, count int) []uintptr {
	vtable := *(*uintptr)(unsafe.Pointer(pointer))
	return unsafe.Slice((*uintptr)(unsafe.Pointer(vtable)), count)
}

func memoryCOMRelease(pointer uintptr) {
	if pointer == 0 {
		return
	}
	slots := memoryCOMSlots(pointer, 3)
	_, _, _ = syscall.SyscallN(slots[2], pointer)
}

func memoryWebView2ProcessKindName(kind uint32) string {
	switch kind {
	case 0:
		return "browser"
	case 1:
		return "renderer"
	case 2:
		return "utility"
	case 3:
		return "sandbox_helper"
	case 4:
		return "gpu"
	case 5:
		return "ppapi_plugin"
	case 6:
		return "ppapi_broker"
	default:
		return "unknown"
	}
}


// The Environment13 callback is implemented as a native-allocated COM object.
// A numeric request ID indexes Go state, so no Go pointer is retained by COM.
type memoryProcessExtendedHandler struct {
	VTable uintptr
	RefCount int32
	_ uint32
	RequestID uintptr
}

type memoryProcessExtendedResult struct {
	Mappings []memoryWebView2ProcessMapping
	Err error
}

type memoryProcessExtendedRequest struct {
	done chan memoryProcessExtendedResult
	windowName string
	windowID uint
	windowHWND uintptr
	instanceID string
}

type memoryGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	memoryExtendedHandlerIID = memoryGUID{Data1: 0xf45e55aa, Data2: 0x3bc2, Data3: 0x11ee, Data4: [8]byte{0xbe, 0x56, 0x02, 0x42, 0xac, 0x12, 0x00, 0x02}}
	memoryIUnknownIID = memoryGUID{Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	memoryEnvironment13IID = memoryGUID{Data1: 0xaf641f58, Data2: 0x72b2, Data3: 0x11ee, Data4: [8]byte{0xb9, 0x62, 0x02, 0x42, 0xac, 0x12, 0x00, 0x02}}
	memoryFrameInfo2IID = memoryGUID{Data1: 0x56f85cfa, Data2: 0x72c4, Data3: 0x11ee, Data4: [8]byte{0xb9, 0x62, 0x02, 0x42, 0xac, 0x12, 0x00, 0x02}}
	memoryExtendedHandlerVTable uintptr
	memoryExtendedHandlerInitErr error
	memoryExtendedHandlerOnce sync.Once
	memoryExtendedRequests sync.Map
	memoryExtendedRequestID atomic.Uintptr
	memoryOle32 = windows.NewLazySystemDLL("ole32.dll")
	memoryCoTaskMemAlloc = memoryOle32.NewProc("CoTaskMemAlloc")
	memoryCoTaskMemFree = memoryOle32.NewProc("CoTaskMemFree")
)

func memoryAllocCOM(size uintptr) (uintptr, error) {
	pointer, _, callErr := memoryCoTaskMemAlloc.Call(size)
	if pointer == 0 {
		return 0, fmt.Errorf("CoTaskMemAlloc(%d) failed: %v", size, callErr)
	}
	return pointer, nil
}

func memoryFreeCOM(pointer uintptr) {
	if pointer != 0 {
		memoryCoTaskMemFree.Call(pointer)
	}
}

func memoryEnsureExtendedHandlerVTable() error {
	memoryExtendedHandlerOnce.Do(func() {
		pointer, err := memoryAllocCOM(4 * unsafe.Sizeof(uintptr(0)))
		if err != nil {
			memoryExtendedHandlerInitErr = err
			return
		}
		slots := unsafe.Slice((*uintptr)(unsafe.Pointer(pointer)), 4)
		slots[0] = syscall.NewCallback(memoryExtendedHandlerQueryInterface)
		slots[1] = syscall.NewCallback(memoryExtendedHandlerAddRef)
		slots[2] = syscall.NewCallback(memoryExtendedHandlerRelease)
		slots[3] = syscall.NewCallback(memoryExtendedHandlerInvoke)
		memoryExtendedHandlerVTable = pointer
	})
	return memoryExtendedHandlerInitErr
}

func memoryNewExtendedHandler(request *memoryProcessExtendedRequest) (uintptr, error) {
	if err := memoryEnsureExtendedHandlerVTable(); err != nil {
		return 0, err
	}
	pointer, err := memoryAllocCOM(unsafe.Sizeof(memoryProcessExtendedHandler{}))
	if err != nil {
		return 0, err
	}
	id := memoryExtendedRequestID.Add(1)
	if id == 0 {
		id = memoryExtendedRequestID.Add(1)
	}
	request.done = make(chan memoryProcessExtendedResult, 1)
	memoryExtendedRequests.Store(id, request)
	handler := (*memoryProcessExtendedHandler)(unsafe.Pointer(pointer))
	handler.VTable = memoryExtendedHandlerVTable
	handler.RefCount = 1
	handler.RequestID = id
	return pointer, nil
}

func memoryExtendedHandlerQueryInterface(this, iidPointer, objectPointer uintptr) uintptr {
	if this == 0 || iidPointer == 0 || objectPointer == 0 {
		return uintptr(uint32(0x80004003)) // E_POINTER
	}
	iid := *(*memoryGUID)(unsafe.Pointer(iidPointer))
	if iid != memoryIUnknownIID && iid != memoryExtendedHandlerIID {
		*(*uintptr)(unsafe.Pointer(objectPointer)) = 0
		return uintptr(uint32(0x80004002)) // E_NOINTERFACE
	}
	*(*uintptr)(unsafe.Pointer(objectPointer)) = this
	memoryExtendedHandlerAddRef(this)
	return 0
}

func memoryExtendedHandlerAddRef(this uintptr) uintptr {
	if this == 0 {
		return 0
	}
	handler := (*memoryProcessExtendedHandler)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&handler.RefCount, 1))
}

func memoryExtendedHandlerRelease(this uintptr) uintptr {
	if this == 0 {
		return 0
	}
	handler := (*memoryProcessExtendedHandler)(unsafe.Pointer(this))
	remaining := atomic.AddInt32(&handler.RefCount, -1)
	if remaining <= 0 {
		memoryExtendedRequests.Delete(handler.RequestID)
		memoryFreeCOM(this)
		return 0
	}
	return uintptr(remaining)
}

func memoryExtendedHandlerInvoke(this, errorCode, collection uintptr) (returnCode uintptr) {
	if this == 0 {
		return uintptr(uint32(0x80004003))
	}
	handler := (*memoryProcessExtendedHandler)(unsafe.Pointer(this))
	value, ok := memoryExtendedRequests.Load(handler.RequestID)
	if !ok {
		return 0
	}
	request := value.(*memoryProcessExtendedRequest)
	defer func() {
		if recovered := recover(); recovered != nil {
			select {
			case request.done <- memoryProcessExtendedResult{Err: fmt.Errorf("panic while reading WebView2 process/frame information: %v", recovered)}:
			default:
			}
			returnCode = 0
		}
	}()
	result := memoryReadProcessExtendedInfoCollection(collection, errorCode, request)
	request.done <- result
	return 0 // S_OK
}

func beginMemoryWebView2ProcessExtendedInfos(environment uintptr, window application.Window) (<-chan memoryProcessExtendedResult, error) {
	if environment == 0 {
		return nil, errors.New("WebView2 environment pointer is nil")
	}
	request := &memoryProcessExtendedRequest{
		windowName: window.Name(), windowID: window.ID(),
		windowHWND: uintptr(window.NativeWindow()),
		instanceID: fmt.Sprintf("%s:%d", window.Name(), window.ID()),
	}
	handler, err := memoryNewExtendedHandler(request)
	if err != nil {
		return nil, err
	}
	var environment13 uintptr
	baseSlots := memoryCOMSlots(environment, 3)
	hr, _, _ := syscall.SyscallN(baseSlots[0], environment,
		uintptr(unsafe.Pointer(&memoryEnvironment13IID)), uintptr(unsafe.Pointer(&environment13)))
	runtime.KeepAlive(&memoryEnvironment13IID)
	if int32(hr) < 0 || environment13 == 0 {
		memoryExtendedHandlerRelease(handler)
		return nil, fmt.Errorf("QueryInterface(IWebView2Environment13) failed: HRESULT 0x%08X", uint32(hr))
	}
	// Environment13 inherits Environment12; GetProcessExtendedInfos is vtable slot 25.
	environment13Slots := memoryCOMSlots(environment13, 26)
	hr, _, _ = syscall.SyscallN(environment13Slots[25], environment13, handler)
	memoryCOMRelease(environment13)
	if int32(hr) < 0 {
		memoryExtendedHandlerRelease(handler)
		return nil, fmt.Errorf("GetProcessExtendedInfos failed: HRESULT 0x%08X", uint32(hr))
	}
	// Release the caller's reference. The async WebView2 operation retains its
	// own reference until Invoke has completed.
	memoryExtendedHandlerRelease(handler)
	return request.done, nil
}

func memoryReadProcessExtendedInfoCollection(collection, errorCode uintptr, request *memoryProcessExtendedRequest) memoryProcessExtendedResult {
	if int32(errorCode) < 0 {
		return memoryProcessExtendedResult{Err: fmt.Errorf("GetProcessExtendedInfos callback failed: HRESULT 0x%08X", uint32(errorCode))}
	}
	if collection == 0 {
		return memoryProcessExtendedResult{Err: errors.New("GetProcessExtendedInfos callback returned a nil collection")}
	}
	// The collection is an input parameter owned by the async WebView2 call;
	// its lifetime is guaranteed for the duration of this callback. Do not Release it.
	collectionSlots := memoryCOMSlots(collection, 5)
	var count uint32
	hr, _, _ := syscall.SyscallN(collectionSlots[3], collection, uintptr(unsafe.Pointer(&count)))
	if int32(hr) < 0 {
		return memoryProcessExtendedResult{Err: fmt.Errorf("process-extended GetCount failed: HRESULT 0x%08X", uint32(hr))}
	}
	if count > 4096 {
		return memoryProcessExtendedResult{Err: fmt.Errorf("WebView2 returned unreasonable process-extended count: %d", count)}
	}
	result := memoryProcessExtendedResult{Mappings: make([]memoryWebView2ProcessMapping, 0, count)}
	for index := uint32(0); index < count; index++ {
		var extended uintptr
		hr, _, _ = syscall.SyscallN(collectionSlots[4], collection, uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&extended)))
		if int32(hr) < 0 || extended == 0 {
			return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("process-extended GetValueAtIndex(%d) failed: HRESULT 0x%08X", index, uint32(hr))}
		}
		extendedSlots := memoryCOMSlots(extended, 5)
		var processInfo uintptr
		hr, _, _ = syscall.SyscallN(extendedSlots[3], extended, uintptr(unsafe.Pointer(&processInfo)))
		if int32(hr) < 0 || processInfo == 0 {
			memoryCOMRelease(extended)
			return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("GetProcessInfo(%d) failed: HRESULT 0x%08X", index, uint32(hr))}
		}
		processSlots := memoryCOMSlots(processInfo, 5)
		var pid int32
		hr, _, _ = syscall.SyscallN(processSlots[3], processInfo, uintptr(unsafe.Pointer(&pid)))
		if int32(hr) < 0 {
			memoryCOMRelease(processInfo)
			memoryCOMRelease(extended)
			return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("GetProcessId(%d) failed: HRESULT 0x%08X", index, uint32(hr))}
		}
		var kind uint32
		hr, _, _ = syscall.SyscallN(processSlots[4], processInfo, uintptr(unsafe.Pointer(&kind)))
		memoryCOMRelease(processInfo)
		if int32(hr) < 0 {
			memoryCOMRelease(extended)
			return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("GetKind(%d) failed: HRESULT 0x%08X", index, uint32(hr))}
		}
		if pid <= 0 {
			memoryCOMRelease(extended)
			continue
		}
		mapping := memoryWebView2ProcessMapping{
			PID: uint32(pid), ProcessType: memoryWebView2ProcessKindName(kind),
			WindowName: request.windowName, WindowID: request.windowID,
			WindowHWND: request.windowHWND, WebViewInstanceID: request.instanceID,
			MappingSource: "ICoreWebView2Environment13.GetProcessExtendedInfos",
		}
		var framesCollection uintptr
		hr, _, _ = syscall.SyscallN(extendedSlots[4], extended, uintptr(unsafe.Pointer(&framesCollection)))
		memoryCOMRelease(extended)
		if int32(hr) < 0 {
			return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("GetAssociatedFrameInfos(PID %d) failed: HRESULT 0x%08X", pid, uint32(hr))}
		}
		if framesCollection != 0 {
			frames, frameErr := memoryReadFrameInfoCollection(framesCollection)
			if frameErr != nil {
				return memoryProcessExtendedResult{Mappings: result.Mappings, Err: fmt.Errorf("read associated frames for PID %d: %w", pid, frameErr)}
			}
			mapping.Frames = frames
		}
		result.Mappings = append(result.Mappings, mapping)
	}
	return result
}

func memoryReadFrameInfoCollection(collection uintptr) ([]memoryWebView2FrameInfo, error) {
	defer memoryCOMRelease(collection)
	collectionSlots := memoryCOMSlots(collection, 4)
	var iterator uintptr
	hr, _, _ := syscall.SyscallN(collectionSlots[3], collection, uintptr(unsafe.Pointer(&iterator)))
	if int32(hr) < 0 || iterator == 0 {
		return nil, fmt.Errorf("frame-info GetIterator failed: HRESULT 0x%08X", uint32(hr))
	}
	defer memoryCOMRelease(iterator)
	iteratorSlots := memoryCOMSlots(iterator, 6)
	result := make([]memoryWebView2FrameInfo, 0)
	for {
		var hasCurrent int32
		hr, _, _ = syscall.SyscallN(iteratorSlots[3], iterator, uintptr(unsafe.Pointer(&hasCurrent)))
		if int32(hr) < 0 {
			return result, fmt.Errorf("frame iterator GetHasCurrent failed: HRESULT 0x%08X", uint32(hr))
		}
		if hasCurrent == 0 {
			break
		}
		if len(result) >= 4096 {
			return result, errors.New("WebView2 returned more than 4096 associated frames for one Renderer")
		}
		var frame uintptr
		hr, _, _ = syscall.SyscallN(iteratorSlots[4], iterator, uintptr(unsafe.Pointer(&frame)))
		if int32(hr) < 0 || frame == 0 {
			return result, fmt.Errorf("frame iterator GetCurrent failed: HRESULT 0x%08X", uint32(hr))
		}
		frameInfo, frameErr := memoryReadFrameInfo(frame)
		memoryCOMRelease(frame)
		if frameErr != nil {
			return result, frameErr
		}
		result = append(result, frameInfo)
		var moved int32
		hr, _, _ = syscall.SyscallN(iteratorSlots[5], iterator, uintptr(unsafe.Pointer(&moved)))
		if int32(hr) < 0 {
			return result, fmt.Errorf("frame iterator MoveNext failed: HRESULT 0x%08X", uint32(hr))
		}
		if moved == 0 {
			break
		}
	}
	return result, nil
}

func memoryReadFrameInfo(frame uintptr) (memoryWebView2FrameInfo, error) {
	baseSlots := memoryCOMSlots(frame, 5)
	name, err := memoryCOMGetString(frame, baseSlots[3])
	if err != nil {
		return memoryWebView2FrameInfo{}, fmt.Errorf("frame GetName: %w", err)
	}
	source, err := memoryCOMGetString(frame, baseSlots[4])
	if err != nil {
		return memoryWebView2FrameInfo{}, fmt.Errorf("frame GetSource: %w", err)
	}
	result := memoryWebView2FrameInfo{Name: name, URL: source, Kind: "unknown"}
	var frameInfo2 uintptr
	hr, _, _ := syscall.SyscallN(baseSlots[0], frame,
		uintptr(unsafe.Pointer(&memoryFrameInfo2IID)), uintptr(unsafe.Pointer(&frameInfo2)))
	runtime.KeepAlive(&memoryFrameInfo2IID)
	if int32(hr) < 0 || frameInfo2 == 0 {
		return result, nil // Base FrameInfo still gives a useful name/source pair.
	}
	defer memoryCOMRelease(frameInfo2)
	frame2Slots := memoryCOMSlots(frameInfo2, 8)
	var parent uintptr
	hr, _, _ = syscall.SyscallN(frame2Slots[5], frameInfo2, uintptr(unsafe.Pointer(&parent)))
	if int32(hr) >= 0 && parent != 0 {
		var parent2 uintptr
		parentSlots := memoryCOMSlots(parent, 5)
		parentHR, _, _ := syscall.SyscallN(parentSlots[0], parent,
			uintptr(unsafe.Pointer(&memoryFrameInfo2IID)), uintptr(unsafe.Pointer(&parent2)))
		if int32(parentHR) >= 0 && parent2 != 0 {
			parent2Slots := memoryCOMSlots(parent2, 8)
			var parentID uint32
			parentHR, _, _ = syscall.SyscallN(parent2Slots[6], parent2, uintptr(unsafe.Pointer(&parentID)))
			if int32(parentHR) >= 0 {
				result.ParentFrameID = strconv.FormatUint(uint64(parentID), 10)
			}
			memoryCOMRelease(parent2)
		}
		memoryCOMRelease(parent)
	}
	var frameID uint32
	hr, _, _ = syscall.SyscallN(frame2Slots[6], frameInfo2, uintptr(unsafe.Pointer(&frameID)))
	if int32(hr) >= 0 {
		result.WebViewFrameID = strconv.FormatUint(uint64(frameID), 10)
	}
	var frameKind uint32
	hr, _, _ = syscall.SyscallN(frame2Slots[7], frameInfo2, uintptr(unsafe.Pointer(&frameKind)))
	if int32(hr) >= 0 {
		result.Kind = memoryWebView2FrameKindName(frameKind)
	}
	return result, nil
}

func memoryCOMGetString(object uintptr, method uintptr) (string, error) {
	var value *uint16
	hr, _, _ := syscall.SyscallN(method, object, uintptr(unsafe.Pointer(&value)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("HRESULT 0x%08X", uint32(hr))
	}
	if value == nil {
		return "", nil
	}
	result := windows.UTF16PtrToString(value)
	memoryFreeCOM(uintptr(unsafe.Pointer(value)))
	return result, nil
}

func memoryWebView2FrameKindName(kind uint32) string {
	switch kind {
	case 1:
		return "main_frame"
	case 2:
		return "iframe"
	case 3:
		return "embed"
	case 4:
		return "object"
	default:
		return "unknown"
	}
}
