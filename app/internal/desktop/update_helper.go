package desktop

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type updateTask struct {
	PID int `json:"pid"`
	Root string `json:"root"`
	Exe string `json:"exe"`
	Package string `json:"package"`
	PackageType string `json:"package_type"`
	TargetVersion string `json:"target_version"`
	TempDir string `json:"temp_dir"`
}

// RunUpdateHelper is the standalone updater entry point used by app/main.go.
func RunUpdateHelper(taskPath string) error {
	defer scheduleUpdateHelperRemoval()
	data, err := os.ReadFile(taskPath)
	if err != nil { return fmt.Errorf("读取更新任务失败: %w", err) }
	var task updateTask
	if err := json.Unmarshal(data, &task); err != nil { return fmt.Errorf("解析更新任务失败: %w", err) }
	task.Root, err = filepath.Abs(task.Root); if err != nil { return err }
	task.Exe, err = filepath.Abs(task.Exe); if err != nil { return err }
	task.Package, err = filepath.Abs(task.Package); if err != nil { return err }
	task.TempDir, err = filepath.Abs(task.TempDir); if err != nil { return err }
	if task.PID <= 0 || task.PackageType != "portable" && task.PackageType != "installer" || task.TargetVersion == "" { return errors.New("更新任务参数无效") }
	if !pathWithin(task.Root, task.Exe) || !pathWithin(task.TempDir, task.Package) { return errors.New("更新任务路径越界") }
	logPath := filepath.Join(task.TempDir, "update-helper.log")
	logf := func(format string, args ...any) { f, e := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); if e == nil { _, _ = fmt.Fprintf(f, "[%s] %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format,args...)); _ = f.Close() } }
	logf("Updater started: version=%s type=%s", task.TargetVersion, task.PackageType)
	if task.PackageType == "installer" && !isUpdateProcessElevated() { return updateFailure(task, logf, errors.New("安装更新辅助进程未获得管理员权限，已取消更新")) }
	if err := waitForUpdateProcess(task.PID, 180*time.Second); err != nil { return updateFailure(task, logf, fmt.Errorf("等待主程序退出失败: %w",err)) }
	logf("Application exited; applying update")
	var applyErr error
	if task.PackageType == "portable" { applyErr = applyPortableUpdate(task, logf) } else { applyErr = applyInstallerUpdate(task, logf) }
	if applyErr != nil { return updateFailure(task, logf, applyErr) }
	if err := verifyUpdatedExecutable(task.Exe, task.TargetVersion, task.TempDir); err != nil { return updateFailure(task, logf, err) }
	logf("Update verified; restarting application")
	if err := startUpdatedApplication(task.Exe); err != nil { return updateFailure(task, logf, fmt.Errorf("启动更新后的程序失败: %w",err)) }
	_ = os.RemoveAll(task.TempDir)
	return nil
}

func updateFailure(task updateTask, logf func(string,...any), cause error) error {
	logf("UPDATE FAILED: %v", cause)
	failureDir := filepath.Join(task.Root,"logs")
	if err := os.MkdirAll(failureDir,0700); err == nil { _ = os.WriteFile(filepath.Join(failureDir,"update-failed.txt"),[]byte(cause.Error()),0600) }
	if _, err := os.Stat(task.Exe); err == nil { _ = startUpdatedApplication(task.Exe) }
	return cause
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root,path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel,".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func isUpdatePreserved(relative string) bool {
	p := strings.ToLower(filepath.ToSlash(relative))
	preserved := []string{"config/local","data","imports","temp","cache","logs","secure",
		"extensions/lol_hex_display/data","extensions/lol_hex_display/screenshots","extensions/lol_hex_display/logs",
		"extensions/lol_hex_display/dist/lol_hex_display/data","extensions/lol_hex_display/dist/lol_hex_display/screenshots","extensions/lol_hex_display/dist/lol_hex_display/logs",
		"modules/lol_hex_display/data","modules/lol_hex_display/screenshots","modules/lol_hex_display/logs",
		"modules/lol_hex_display/dist/lol_hex_display/data","modules/lol_hex_display/dist/lol_hex_display/screenshots","modules/lol_hex_display/dist/lol_hex_display/logs"}
	for _, item := range preserved { if p == item || strings.HasPrefix(p,item+"/") { return true } }
	return false
}

func copyUpdateFile(source,destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination),0755); err != nil { return err }
	in,err:=os.Open(source); if err!=nil{return err}; defer in.Close()
	info,err:=in.Stat(); if err!=nil{return err}
	out,err:=os.OpenFile(destination,os.O_CREATE|os.O_TRUNC|os.O_WRONLY,info.Mode().Perm()); if err!=nil{return err}
	_,copyErr:=io.Copy(out,in); syncErr:=out.Sync(); closeErr:=out.Close()
	if copyErr!=nil{return copyErr}; if syncErr!=nil{return syncErr}; return closeErr
}

func applyPortableUpdate(task updateTask, logf func(string,...any)) error {
	stage:=filepath.Join(task.TempDir,"stage")
	backup:=filepath.Join(task.TempDir,"backup")
	if err:=os.MkdirAll(stage,0700); err!=nil{return err}
	reader,err:=zip.OpenReader(task.Package); if err!=nil{return fmt.Errorf("打开免安装更新 ZIP 失败: %w",err)}; defer reader.Close()
	var executableEntries []*zip.File
	for _,entry:=range reader.File {
		name:=filepath.Clean(filepath.FromSlash(entry.Name))
		if filepath.IsAbs(name) || name==".." || strings.HasPrefix(name,".."+string(os.PathSeparator)) { return fmt.Errorf("更新 ZIP 包含越界路径: %s",entry.Name) }
		if strings.EqualFold(filepath.Base(name),"My-LiveHub.exe") && !entry.FileInfo().IsDir() { executableEntries=append(executableEntries,entry) }
		target:=filepath.Join(stage,name)
		if !pathWithin(stage,target) { return fmt.Errorf("更新 ZIP 路径越界: %s",entry.Name) }
		if entry.FileInfo().IsDir() { if err:=os.MkdirAll(target,0755); err!=nil{return err}; continue }
		if err:=os.MkdirAll(filepath.Dir(target),0755); err!=nil{return err}
		src,e:=entry.Open(); if e!=nil{return e}
		dst,e:=os.OpenFile(target,os.O_CREATE|os.O_TRUNC|os.O_WRONLY,entry.Mode().Perm()); if e!=nil{src.Close();return e}
		_,copyErr:=io.Copy(dst,io.LimitReader(src,1<<30)); srcClose:=src.Close(); dstClose:=dst.Close()
		if copyErr!=nil{return copyErr}; if srcClose!=nil{return srcClose}; if dstClose!=nil{return dstClose}
	}
	if len(executableEntries)!=1 { return fmt.Errorf("更新包必须且只能包含一个 My-LiveHub.exe，实际 %d 个",len(executableEntries)) }
	sourceRoot:=filepath.Dir(filepath.Join(stage,filepath.FromSlash(executableEntries[0].Name)))
	if err:=os.MkdirAll(backup,0700); err!=nil{return err}
	backupExe:=filepath.Join(backup,"My-LiveHub.exe")
	if err:=copyUpdateFile(task.Exe,backupExe); err!=nil{return fmt.Errorf("备份旧程序失败: %w",err)}
	type change struct{ destination, backup string; existed bool }
	var changes []change
	rollback:=func(){ for i:=len(changes)-1;i>=0;i-- { c:=changes[i]; if c.existed {_=copyUpdateFile(c.backup,c.destination)} else {_=os.Remove(c.destination)} }; _=copyUpdateFile(backupExe,task.Exe) }
	err=filepath.WalkDir(sourceRoot,func(path string,d os.DirEntry,walkErr error) error {
		if walkErr!=nil{return walkErr}; if d.IsDir(){return nil}
		relative,e:=filepath.Rel(sourceRoot,path); if e!=nil{return e}
		if isUpdatePreserved(relative) || strings.EqualFold(relative,"My-LiveHub.exe"){return nil}
		destination:=filepath.Join(task.Root,relative)
		c:=change{destination:destination}
		if _,e:=os.Stat(destination); e==nil { c.existed=true; c.backup=filepath.Join(backup,relative); if e=copyUpdateFile(destination,c.backup);e!=nil{return e} } else if !os.IsNotExist(e){return e}
		changes=append(changes,c)
		return copyUpdateFile(path,destination)
	})
	if err!=nil{rollback();return fmt.Errorf("替换免安装程序文件失败: %w",err)}
	stagedExe:=filepath.Join(task.TempDir,"My-LiveHub.new.exe")
	if err:=copyUpdateFile(filepath.Join(sourceRoot,"My-LiveHub.exe"),stagedExe);err!=nil{rollback();return err}
	if err:=replaceUpdateFile(stagedExe,task.Exe);err!=nil{rollback();return fmt.Errorf("替换主程序失败: %w",err)}
	if err:=verifyUpdatedExecutable(task.Exe,task.TargetVersion,task.TempDir);err!=nil{rollback();return fmt.Errorf("免安装更新版本验证失败，已回滚: %w",err)}
	logf("Portable files replaced and verified")
	return nil
}

func applyInstallerUpdate(task updateTask, logf func(string,...any)) error {
	backup:=filepath.Join(task.TempDir,"installer-backup")
	if err:=os.MkdirAll(backup,0700);err!=nil{return err}
	var files []string
	err:=filepath.WalkDir(task.Root,func(path string,d os.DirEntry,e error) error {
		if e!=nil{return e}; if d.IsDir(){return nil}
		if pathWithin(task.TempDir,path){return nil}
		rel,err:=filepath.Rel(task.Root,path); if err!=nil{return err}
		if isUpdatePreserved(rel){return nil}
		files=append(files,rel); return copyUpdateFile(path,filepath.Join(backup,rel))
	})
	if err!=nil{return fmt.Errorf("备份安装目录失败: %w",err)}
	if err:=copyUpdateFile(task.Exe,filepath.Join(backup,filepath.Base(task.Exe)));err!=nil{return err}
	cmd:=exec.Command(task.Package,"/VERYSILENT","/SUPPRESSMSGBOXES","/NORESTART","/SP-", "/DIR="+task.Root)
	if err:=configureUpdateProcess(cmd);err!=nil{return err}
	output,err:=cmd.CombinedOutput()
	if err==nil { err=verifyUpdatedExecutable(task.Exe,task.TargetVersion,task.TempDir) }
	if err==nil{return nil}
	logf("Installer failed or verification failed: %v %s",err,strings.TrimSpace(string(output)))
	_ = filepath.WalkDir(task.Root,func(path string,d os.DirEntry,e error) error {
		if e!=nil{return nil}; if d.IsDir()||pathWithin(task.TempDir,path){return nil}
		rel,_:=filepath.Rel(task.Root,path); if isUpdatePreserved(rel){return nil}; _=os.Remove(path); return nil
	})
	for _,rel:=range files { if e:=copyUpdateFile(filepath.Join(backup,rel),filepath.Join(task.Root,rel));e!=nil{return fmt.Errorf("安装失败且回滚文件 %s 失败: %w",rel,e)} }
	return fmt.Errorf("安装程序退出异常: %w",err)
}

func verifyUpdatedExecutable(exe,version,temp string) error {
	versionPath:=filepath.Join(temp,"verified-version.txt"); _=os.Remove(versionPath)
	cmd:=exec.Command(exe,"--write-version",versionPath)
	if err:=configureUpdateProcess(cmd);err!=nil{return err}
	if output,err:=cmd.CombinedOutput();err!=nil{return fmt.Errorf("验证更新版本失败: %w: %s",err,strings.TrimSpace(string(output)))}
	data,err:=os.ReadFile(versionPath);if err!=nil{return fmt.Errorf("更新程序未生成版本验证文件: %w",err)}
	if strings.TrimSpace(string(data))!=version{return fmt.Errorf("更新版本不匹配: 期望 %s，实际 %s",version,strings.TrimSpace(string(data)))}
	return nil
}
