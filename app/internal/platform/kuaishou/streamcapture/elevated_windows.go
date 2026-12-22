//go:build windows

package streamcapture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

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
	elevatedShell32 = syscall.NewLazyDLL("shell32.dll")
	elevatedShellExecuteEx = elevatedShell32.NewProc("ShellExecuteExW")
	elevatedKernel32 = syscall.NewLazyDLL("kernel32.dll")
	elevatedWaitForSingleObject = elevatedKernel32.NewProc("WaitForSingleObject")
	elevatedGetExitCodeProcess = elevatedKernel32.NewProc("GetExitCodeProcess")
	elevatedTerminateProcess = elevatedKernel32.NewProc("TerminateProcess")
	elevatedAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	elevatedOpenProcessToken = elevatedAdvapi32.NewProc("OpenProcessToken")
	elevatedGetTokenInformation = elevatedAdvapi32.NewProc("GetTokenInformation")
)

const (
	seeMaskNoCloseProcess = 0x00000040
	tokenQuery = 0x0008
	tokenElevation = 20
	waitObject0 = 0
	waitTimeout = 258
)

func CaptureElevated(ctx context.Context) (StreamInfo, error) {
	if processIsElevated() {
		return Capture(ctx)
	}
	path, cleanup, err := newResultPath()
	if err != nil { return StreamInfo{}, err }
	defer cleanup()
	process, err := startElevatedHelper("capture", path)
	if err != nil { return StreamInfo{}, err }
	defer syscall.CloseHandle(process)
	if err := waitElevatedProcess(ctx, process); err != nil { return StreamInfo{}, err }
	data, err := os.ReadFile(path)
	if err != nil { return StreamInfo{}, fmt.Errorf("读取管理员推流捕获结果失败：%w", err) }
	var result struct {
		Info StreamInfo `json:"info"`
		Error string `json:"error,omitempty"`
	}
	if err := json.Unmarshal(data, &result); err != nil { return StreamInfo{}, fmt.Errorf("解析管理员推流捕获结果失败：%w", err) }
	if result.Error != "" { return StreamInfo{}, errors.New(result.Error) }
	if result.Info.Server == "" || result.Info.Key == "" { return StreamInfo{}, errors.New("管理员推流捕获未返回有效推流信息") }
	return result.Info, nil
}

func WatchElevated(ctx context.Context, onChange func(StreamInfo)) error {
	if onChange == nil { return errors.New("推流信息变化回调不能为空") }
	if processIsElevated() { return Watch(ctx, onChange) }
	path, cleanup, err := newResultPath()
	if err != nil { return err }
	defer cleanup()
	process, err := startElevatedHelper("watch", path)
	if err != nil { return err }
	defer syscall.CloseHandle(process)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var offset int64
	for {
		data, readErr := os.ReadFile(path)
		if readErr == nil && int64(len(data)) > offset {
			pending := data[offset:]
			for {
				newline := strings.IndexByte(string(pending), '\n')
				if newline < 0 { break }
				var info StreamInfo
				if json.Unmarshal(pending[:newline], &info) == nil && info.Server != "" && info.Key != "" { onChange(info) }
				consumed := newline + 1
				offset += int64(consumed)
				pending = pending[consumed:]
			}
		}
		if err := ctx.Err(); err != nil {
			_ = elevatedTerminateProcess.Call(uintptr(process), 0)
			return err
		}
		wait, _, _ := elevatedWaitForSingleObject.Call(uintptr(process), 0)
		if wait == waitObject0 {
			var code uint32
			_, _, _ = elevatedGetExitCodeProcess.Call(uintptr(process), uintptr(unsafe.Pointer(&code)))
			return fmt.Errorf("管理员推流监控进程已退出（退出码 %d）", code)
		}
		<-ticker.C
	}
}

func RunElevatedHelper(args []string) int {
	if len(args) != 4 || args[1] != "--kuaishou-stream-capture-helper" { return 2 }
	if !processIsElevated() { return 3 }
	switch args[2] {
	case "capture":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, captureErr := Capture(ctx)
		result := struct {
			Info StreamInfo `json:"info"`
			Error string `json:"error,omitempty"`
		}{Info: info}
		if captureErr != nil { result.Error = captureErr.Error() }
		data, err := json.Marshal(result)
		if err != nil { return 5 }
		if err := os.WriteFile(args[3], data, 0o600); err != nil { return 6 }
		return 0
	case "watch":
		file, err := os.OpenFile(args[3], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil { return 7 }
		defer file.Close()
		err = Watch(context.Background(), func(info StreamInfo) {
			data, marshalErr := json.Marshal(info)
			if marshalErr != nil { return }
			_, _ = file.Write(append(data, '\n'))
			_ = file.Sync()
		})
		if err != nil { return 8 }
		return 0
	default:
		return 2
	}
}

func newResultPath() (string, func(), error) {
	file, err := os.CreateTemp("", "my-livehub-kuaishou-capture-*.jsonl")
	if err != nil { return "", nil, fmt.Errorf("创建推流捕获临时文件失败：%w", err) }
	path := file.Name()
	if err := file.Close(); err != nil { _ = os.Remove(path); return "", nil, err }
	return path, func() { _ = os.Remove(path) }, nil
}

func startElevatedHelper(mode, resultPath string) (syscall.Handle, error) {
	executable, err := os.Executable()
	if err != nil { return 0, fmt.Errorf("定位 My-LiveHub 程序失败：%w", err) }
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil { return 0, err }
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil { return 0, err }
	parameters, err := syscall.UTF16PtrFromString(fmt.Sprintf("--kuaishou-stream-capture-helper %s %q", mode, resultPath))
	if err != nil { return 0, err }
	info := shellExecuteInfo{
		cbSize: uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask: seeMaskNoCloseProcess,
		lpVerb: verb, lpFile: file, lpParameters: parameters, nShow: 0,
	}
	ok, _, callErr := elevatedShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 { return 0, fmt.Errorf("请求推流捕获管理员权限失败：%w", callErr) }
	if info.hProcess == 0 { return 0, errors.New("管理员推流捕获进程句柄不可用") }
	return info.hProcess, nil
}

func waitElevatedProcess(ctx context.Context, process syscall.Handle) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			_, _, _ = elevatedTerminateProcess.Call(uintptr(process), 1)
			return err
		}
		wait, _, waitErr := elevatedWaitForSingleObject.Call(uintptr(process), 0)
		if wait == waitObject0 {
			var code uint32
			ok, _, exitErr := elevatedGetExitCodeProcess.Call(uintptr(process), uintptr(unsafe.Pointer(&code)))
			if ok == 0 { return fmt.Errorf("读取管理员捕获进程退出码失败：%w", exitErr) }
			if code != 0 { return fmt.Errorf("管理员推流捕获失败（退出码 %d）", code) }
			return nil
		}
		if wait != waitTimeout { return fmt.Errorf("等待管理员推流捕获进程失败：%w", waitErr) }
		select { case <-ctx.Done(): case <-ticker.C: }
	}
}

func processIsElevated() bool {
	var token syscall.Handle
	ok, _, _ := elevatedOpenProcessToken.Call(^uintptr(0), tokenQuery, uintptr(unsafe.Pointer(&token)))
	if ok == 0 { return false }
	defer syscall.CloseHandle(token)
	var elevation uint32
	var returned uint32
	ok, _, _ = elevatedGetTokenInformation.Call(uintptr(token), tokenElevation, uintptr(unsafe.Pointer(&elevation)), unsafe.Sizeof(elevation), uintptr(unsafe.Pointer(&returned)))
	return ok != 0 && elevation != 0
}

