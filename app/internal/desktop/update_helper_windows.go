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
	updateShellExecute = updateShell32.NewProc("ShellExecuteW")
)

const (
	updateSynchronize = 0x00100000
	updateMoveDelayUntilReboot = 0x4
	updateTokenQuery = 0x0008
	updateTokenElevation = 20
)

func isUpdateProcessElevated() bool {
	var token uintptr
	process, _, _ := updateGetCurrentProcess.Call()
	ok, _, _ := updateOpenProcessToken.Call(process, updateTokenQuery, uintptr(unsafe.Pointer(&token)))
	if ok == 0 { return false }
	defer updateCloseHandle.Call(token)
	var elevation uint32
	var returned uint32
	ok, _, _ = updateGetTokenInformation.Call(token, updateTokenElevation, uintptr(unsafe.Pointer(&elevation)), unsafe.Sizeof(elevation), uintptr(unsafe.Pointer(&returned)))
	return ok != 0 && elevation != 0
}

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
	if task.PackageType=="installer" {
		verb,_:=syscall.UTF16PtrFromString("runas")
		file,_:=syscall.UTF16PtrFromString(helperPath)
		params,_:=syscall.UTF16PtrFromString(syscall.EscapeArg("--apply-update")+" "+syscall.EscapeArg(taskPath))
		result,_,callErr:=updateShellExecute.Call(0,uintptr(unsafe.Pointer(verb)),uintptr(unsafe.Pointer(file)),uintptr(unsafe.Pointer(params)),0,0)
		if result<=32 {
			_ = os.Remove(helperPath)
			if callErr==syscall.Errno(1223){return fmt.Errorf("用户取消了更新所需的管理员权限确认")}
			return fmt.Errorf("请求更新管理员权限失败: ShellExecute 返回 %d (%v)",result,callErr)
		}
		return nil
	}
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
