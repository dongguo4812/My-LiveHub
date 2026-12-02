//go:build windows

package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var (
	updateKernel32 = syscall.NewLazyDLL("kernel32.dll")
	updateShell32 = syscall.NewLazyDLL("shell32.dll")
	updateOpenProcess = updateKernel32.NewProc("OpenProcess")
	updateWaitForSingleObject = updateKernel32.NewProc("WaitForSingleObject")
	updateCloseHandle = updateKernel32.NewProc("CloseHandle")
	updateGetCurrentProcess = updateKernel32.NewProc("GetCurrentProcess")
	updateOpenProcessToken = updateKernel32.NewProc("OpenProcessToken")
	updateGetTokenInformation = updateKernel32.NewProc("GetTokenInformation")
	updateMoveFileEx = updateKernel32.NewProc("MoveFileExW")
	updateShellExecuteEx = updateShell32.NewProc("ShellExecuteExW")
	updateGetExitCodeProcess = updateKernel32.NewProc("GetExitCodeProcess")
)

const (
	updateSynchronize = 0x00100000
	updateMoveDelayUntilReboot = 0x4
)


func waitForUpdateProcess(pid int, timeout time.Duration) error {
	handle, _, callErr := updateOpenProcess.Call(updateSynchronize, 0, uintptr(uint32(pid)))
	if handle == 0 {
		if callErr == syscall.Errno(87) { return nil } // process already exited
		return fmt.Errorf("OpenProcess(%d): %w",pid,callErr)
	}
	defer updateCloseHandle.Call(handle)
	millis:=uint32(timeout/time.Millisecond)
	result,_,err:=updateWaitForSingleObject.Call(handle,uintptr(millis))
	if result==0 { return nil }
	if result==0x102 { return fmt.Errorf("进程 %d 在 %s 内未退出",pid,timeout) }
	return fmt.Errorf("等待进程 %d 失败: %v",pid,err)
}

func configureUpdateProcess(command *exec.Cmd) error {
	command.SysProcAttr=&syscall.SysProcAttr{HideWindow:true,CreationFlags:0x08000000}
	return nil
}

func replaceUpdateFile(source,destination string) error {
	if err:=os.Remove(destination);err!=nil&&!os.IsNotExist(err){return err}
	return os.Rename(source,destination)
}

func startUpdatedApplication(executable string) error {
	command:=exec.Command(executable)
	_ = configureUpdateProcess(command)
	return command.Start()
}

func launchUpdateHelper(taskPath string) error {
	taskBytes,err:=os.ReadFile(taskPath);if err!=nil{return err}
	var task updateTask
	if err:=jsonUnmarshalUpdateTask(taskBytes,&task);err!=nil{return err}
	current,err:=os.Executable();if err!=nil{return err}
	tempFile,err:=os.CreateTemp(os.TempDir(),"My-LiveHub-Updater-*.exe")
	if err!=nil{return fmt.Errorf("创建独立更新程序文件失败: %w",err)}
	helperPath:=tempFile.Name()
	if err:=tempFile.Close();err!=nil{return err}
	if err:=copyUpdateFile(current,helperPath);err!=nil{_ = os.Remove(helperPath);return fmt.Errorf("准备独立更新进程失败: %w",err)}
	command:=exec.Command(helperPath,"--apply-update",taskPath)
	_ = configureUpdateProcess(command)
	if err:=command.Start();err!=nil{_ = os.Remove(helperPath);return err}
	return command.Process.Release()
}

func scheduleUpdateHelperRemoval() {
	executable,err:=os.Executable();if err!=nil{return}
	path,err:=syscall.UTF16PtrFromString(executable);if err!=nil{return}
	updateMoveFileEx.Call(uintptr(unsafe.Pointer(path)),0,updateMoveDelayUntilReboot)
}

func jsonUnmarshalUpdateTask(data []byte, task *updateTask) error {
	return json.Unmarshal(data,task)
}

type updateShellExecuteInfo struct {
	Size uint32
	Mask uint32
	Window uintptr
	Verb *uint16
	File *uint16
	Parameters *uint16
	Directory *uint16
	Show int32
	Instance uintptr
	IDList uintptr
	Class *uint16
	ClassKey uintptr
	HotKey uint32
	IconOrMonitor uintptr
	Process uintptr
}

func runInstallerPackage(packagePath, installDir string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(packagePath)
	if err != nil { return err }
	parameters := syscall.EscapeArg("/VERYSILENT") + " " +
		syscall.EscapeArg("/SUPPRESSMSGBOXES") + " " +
		syscall.EscapeArg("/NORESTART") + " " +
		syscall.EscapeArg("/SP-") + " " +
		syscall.EscapeArg("/DIR=" + installDir)
	parameterPtr, err := syscall.UTF16PtrFromString(parameters)
	if err != nil { return err }
	directory, _ := syscall.UTF16PtrFromString(filepath.Dir(packagePath))
	info := updateShellExecuteInfo{
		Size: uint32(unsafe.Sizeof(updateShellExecuteInfo{})),
		Mask: 0x00000040, // SEE_MASK_NOCLOSEPROCESS
		Verb: verb, File: file, Parameters: parameterPtr, Directory: directory, Show: 0,
	}
	ok, _, callErr := updateShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if callErr == syscall.Errno(1223) { return fmt.Errorf("用户取消了安装程序所需的管理员权限确认") }
		return fmt.Errorf("启动安装程序失败: %w", callErr)
	}
	if info.Process == 0 { return fmt.Errorf("安装程序已启动，但 Windows 未返回进程句柄") }
	defer updateCloseHandle.Call(info.Process)
	result, _, waitErr := updateWaitForSingleObject.Call(info.Process, 30*60*1000)
	if result == 0x102 { return fmt.Errorf("安装程序运行超过 30 分钟，等待超时") }
	if result != 0 { return fmt.Errorf("等待安装程序退出失败: %v", waitErr) }
	var exitCode uint32
	if ok, _, err := updateGetExitCodeProcess.Call(info.Process, uintptr(unsafe.Pointer(&exitCode))); ok == 0 {
		return fmt.Errorf("读取安装程序退出码失败: %v", err)
	}
	if exitCode != 0 { return fmt.Errorf("安装程序退出码: %d", exitCode) }
	return nil
}
