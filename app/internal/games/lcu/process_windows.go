//go:build windows

package lcu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

var elevatedQueryAttempted sync.Map

const (
	errorCancelled = syscall.Errno(1223)
	shellExecuteNoHandle = 0x00000040
	waitObject0 = 0x00000000
	waitTimeout = 0x00000102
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
	shellExecuteExW = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteExW")
	waitForSingleObject = syscall.NewLazyDLL("kernel32.dll").NewProc("WaitForSingleObject")
	getExitCodeProcess = syscall.NewLazyDLL("kernel32.dll").NewProc("GetExitCodeProcess")
	terminateProcess = syscall.NewLazyDLL("kernel32.dll").NewProc("TerminateProcess")
)

func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	normal, err := runProcessQuery(ctx)
	if err != nil { return nil, err }
	pid := leagueClientUxPID(normal)
	if pid == 0 {
		elevatedQueryAttempted.Range(func(key, _ any) bool { elevatedQueryAttempted.Delete(key); return true })
		return normal, nil
	}
	if processHasLCUArguments(normal) { return normal, nil }
	if cached, attempted := elevatedQueryAttempted.Load(pid); attempted {
		switch value := cached.(type) {
		case []byte:
			if len(value) > 0 { return value, nil }
		case string:
			return nil, fmt.Errorf("LeagueClientUx PID %d 管理员权限查询失败：%s", pid, value)
		}
		return nil, fmt.Errorf("LeagueClientUx PID %d 的管理员权限查询尚未完成", pid)
	}
	elevatedQueryAttempted.Store(pid, []byte{})
	elevated, elevatedErr := runElevatedProcessQuery(ctx)
	if elevatedErr != nil {
		elevatedQueryAttempted.Store(pid, elevatedErr.Error())
		return nil, fmt.Errorf("检测到 LeagueClientUx PID %d，但管理员权限读取命令行失败；为避免误用旧日志端口，停止本轮凭据发现：%w", pid, elevatedErr)
	}
	if leagueClientUxPID(elevated) != pid || !processHasLCUArguments(elevated) {
		message := "提权查询结果与当前 LeagueClientUx 进程不匹配，或缺少 --app-port/--remoting-auth-token"
		elevatedQueryAttempted.Store(pid, message)
		return nil, fmt.Errorf("LeagueClientUx PID %d：%s；为避免误用旧日志端口，停止本轮凭据发现", pid, message)
	}
	elevatedQueryAttempted.Store(pid, elevated)
	return elevated, nil
}

// runProcessQuery reads Win32_Process directly through WMI/COM. It never
// launches PowerShell, cmd.exe, or another command interpreter.
func runProcessQuery(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	raw, err := queryProcessesWMI()
	if err != nil { return nil, fmt.Errorf("通过 Windows WMI 查询客户端进程失败：%w", err) }
	if err := ctx.Err(); err != nil { return nil, err }
	return raw, nil
}

func queryProcessesWMI() ([]byte, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitialize(0); err != nil { return nil, fmt.Errorf("初始化 WMI COM：%w", err) }
	defer ole.CoUninitialize()

	unknown, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil { return nil, fmt.Errorf("创建 WMI Locator：%w", err) }
	defer unknown.Release()
	locator, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil { return nil, fmt.Errorf("获取 WMI Locator 接口：%w", err) }
	defer locator.Release()

	serviceRaw, err := oleutil.CallMethod(locator, "ConnectServer", ".", "root\\cimv2")
	if err != nil { return nil, fmt.Errorf("连接 WMI root\\cimv2：%w", err) }
	service := serviceRaw.ToIDispatch()
	defer serviceRaw.Clear()
	resultRaw, err := oleutil.CallMethod(service, "ExecQuery", "SELECT Name, ProcessId, CommandLine FROM Win32_Process WHERE Name='LeagueClientUx.exe' OR Name='RiotClientServices.exe' OR Name='TFTTencentClient-Win64-Shipping.exe'")
	if err != nil { return nil, fmt.Errorf("执行 Win32_Process 查询：%w", err) }
	result := resultRaw.ToIDispatch()
	defer resultRaw.Clear()

	records := make([]processInfo, 0, 4)
	err = oleutil.ForEach(result, func(item *ole.VARIANT) error {
		dispatch := item.ToIDispatch()
		defer dispatch.Release()
		name, err := wmiStringProperty(dispatch, "Name")
		if err != nil { return err }
		pidText, err := wmiStringProperty(dispatch, "ProcessId")
		if err != nil { return err }
		pid, err := strconv.Atoi(pidText)
		if err != nil { return fmt.Errorf("解析进程 PID %q：%w", pidText, err) }
		commandLine, err := wmiStringProperty(dispatch, "CommandLine")
		if err != nil { return err }
		records = append(records, processInfo{Name:name, ProcessID:pid, CommandLine:commandLine})
		return nil
	})
	if err != nil { return nil, fmt.Errorf("读取 WMI 进程记录：%w", err) }
	return json.Marshal(records)
}

func wmiStringProperty(dispatch *ole.IDispatch, name string) (string, error) {
	value, err := oleutil.GetProperty(dispatch, name)
	if err != nil { return "", fmt.Errorf("读取 Win32_Process.%s：%w", name, err) }
	defer value.Clear()
	return value.ToString(), nil
}

func runElevatedProcessQuery(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "my-livehub-lcu-")
	if err != nil { return nil, fmt.Errorf("创建 LCU 提权查询临时目录失败：%w", err) }
	defer os.RemoveAll(dir)
	outputPath := filepath.Join(dir, "processes.json")
	executable, err := os.Executable()
	if err != nil { return nil, fmt.Errorf("获取 My-LiveHub 可执行文件路径失败：%w", err) }
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil { return nil, err }
	parameters, err := syscall.UTF16PtrFromString("--lcu-elevated-query " + quoteWindowsArgument(outputPath))
	if err != nil { return nil, err }

	info := shellExecuteInfo{
		cbSize:uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:shellExecuteNoHandle,
		lpVerb:verb,
		lpFile:file,
		lpParameters:parameters,
		nShow:0,
	}
	ok, _, callErr := shellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errno, valid := callErr.(syscall.Errno); valid && errno == errorCancelled {
			return nil, errors.New("用户取消了 Windows UAC 管理员权限确认")
		}
		return nil, fmt.Errorf("调用 Windows ShellExecuteExW(runas) 失败：%w", callErr)
	}
	if info.hProcess == 0 { return nil, errors.New("Windows 提权查询未返回子进程句柄") }
	defer syscall.CloseHandle(info.hProcess)

	for {
		result, _, waitErr := waitForSingleObject.Call(uintptr(info.hProcess), 100)
		switch uint32(result) {
		case waitObject0:
			goto completed
		case waitTimeout:
			if ctx.Err() != nil {
				terminateProcess.Call(uintptr(info.hProcess), 1)
				return nil, ctx.Err()
			}
		default:
			return nil, fmt.Errorf("等待管理员查询进程失败：%v", waitErr)
		}
	}

completed:
	var exitCode uint32
	ok, _, exitErr := getExitCodeProcess.Call(uintptr(info.hProcess), uintptr(unsafe.Pointer(&exitCode)))
	if ok == 0 { return nil, fmt.Errorf("读取管理员查询进程退出码失败：%v", exitErr) }
	if exitCode != 0 { return nil, fmt.Errorf("管理员查询进程退出，退出码：%d", exitCode) }
	raw, err := os.ReadFile(outputPath)
	if err != nil { return nil, fmt.Errorf("读取管理员查询结果失败：%w", err) }
	if !json.Valid(raw) { return nil, errors.New("管理员查询返回了无效 JSON") }
	return raw, nil
}

// RunElevatedProcessQueryHelper is the lightweight UAC child entry point. It
// queries WMI and writes JSON without starting Wails or loading user data.
func RunElevatedProcessQueryHelper(outputPath string) error {
	if strings.TrimSpace(outputPath) == "" { return errors.New("LCU 提权查询缺少输出路径") }
	raw, err := queryProcessesWMI()
	if err != nil { return err }
	return os.WriteFile(outputPath, raw, 0o600)
}

func quoteWindowsArgument(value string) string {
	var builder strings.Builder
	builder.WriteByte('"')
	backslashes := 0
	for _, character := range value {
		if character == '\\' { backslashes++; continue }
		if character == '"' {
			builder.WriteString(strings.Repeat("\\", backslashes*2+1))
			builder.WriteRune(character)
			backslashes = 0
			continue
		}
		builder.WriteString(strings.Repeat("\\", backslashes))
		backslashes = 0
		builder.WriteRune(character)
	}
	builder.WriteString(strings.Repeat("\\", backslashes*2))
	builder.WriteByte('"')
	return builder.String()
}

func leagueClientUxPID(raw []byte) int {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil { return 0 }
		records = []processInfo{record}
	}
	for _, record := range records {
		if strings.EqualFold(record.Name, "LeagueClientUx.exe") && record.ProcessID > 0 { return record.ProcessID }
	}
	return 0
}

func processHasLCUArguments(raw []byte) bool {
	_, portOK := parseProcessPort(raw)
	_, credentialsOK := parseProcessCredentials(raw)
	return portOK && credentialsOK
}
