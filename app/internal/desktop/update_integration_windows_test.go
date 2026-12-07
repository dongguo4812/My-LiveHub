//go:build windows

package desktop

import (
	"archive/zip"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const updaterTestProgram = `package main
import("os")
var version="__VERSION__"
func main(){
 a:=os.Args[1:]
 if len(a)==2 && a[0]=="--write-version" { if err:=os.WriteFile(a[1],[]byte(version),0600);err!=nil{os.Exit(2)};return }
}
`

func buildUpdaterTestExecutable(t *testing.T, dir, version string) (string, []byte) {
	t.Helper()
	source:=filepath.Join(dir,"fixture.go")
	executable:=filepath.Join(dir,"fixture.exe")
	fixtureSource:=strings.ReplaceAll(updaterTestProgram,"__VERSION__",version)
	if err:=os.WriteFile(source,[]byte(fixtureSource),0600);err!=nil{t.Fatal(err)}
	cmd:=exec.Command("go","build","-o",executable,source)
	if output,err:=cmd.CombinedOutput();err!=nil{t.Fatalf("build updater fixture: %v\\n%s",err,output)}
	data,err:=os.ReadFile(executable);if err!=nil{t.Fatal(err)}
	return executable,data
}

func writeUpdateArchive(t *testing.T, archivePath string, files map[string][]byte) {
	t.Helper()
	f,err:=os.Create(archivePath);if err!=nil{t.Fatal(err)}
	zw:=zip.NewWriter(f)
	for name,value:=range files {
		entry,err:=zw.Create(name);if err!=nil{t.Fatal(err)}
		if _,err:=entry.Write(value);err!=nil{t.Fatal(err)}
	}
	if err:=zw.Close();err!=nil{t.Fatal(err)}
	if err:=f.Close();err!=nil{t.Fatal(err)}
}

func updaterTestLogger() logging.Logger {
	return logging.NewModuleLogger(slog.NewTextHandler(io.Discard, nil), "updater")
}

func TestPortableUpdaterReplacesFilesAndPreservesUserData(t *testing.T) {
	root:=t.TempDir()
	temp:=filepath.Join(root,".update-work")
	if err:=os.MkdirAll(temp,0700);err!=nil{t.Fatal(err)}
	_,newExecutable:=buildUpdaterTestExecutable(t,temp,"1.0.2")
	exe:=filepath.Join(root,"My-LiveHub.exe")
	if err:=os.WriteFile(exe,[]byte("old executable"),0700);err!=nil{t.Fatal(err)}
	for name,value:=range map[string]string{
		"config/local/settings.json":"keep-config",
		"cache/item.bin":"keep-cache",
		"logs/app.log":"keep-log",
		"cache/lolhex/state.json":"keep-hex-data",
		"old-support.dll":"old-file",
	} {
		path:=filepath.Join(root,filepath.FromSlash(name))
		if err:=os.MkdirAll(filepath.Dir(path),0755);err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(path,[]byte(value),0600);err!=nil{t.Fatal(err)}
	}
	archive:=filepath.Join(temp,"update.zip")
	writeUpdateArchive(t,archive,map[string][]byte{
		"My-LiveHub/My-LiveHub.exe":newExecutable,
		"My-LiveHub/new-support.dll":[]byte("new file"),
		"My-LiveHub/config/local/settings.json":[]byte("must-not-overwrite"),
		"My-LiveHub/cache/lolhex/state.json":[]byte("must-not-overwrite"),
	})
	task:=updateTask{Root:root,Exe:exe,Package:archive,PackageType:"portable",TargetVersion:"1.0.2",TempDir:temp}
	if err:=applyPortableUpdate(task, updaterTestLogger());err!=nil{t.Fatal(err)}
	checks:=map[string]string{
		"config/local/settings.json":"keep-config",
		"cache/item.bin":"keep-cache",
		"logs/app.log":"keep-log",
		"cache/lolhex/state.json":"keep-hex-data",
		"new-support.dll":"new file",
	}
	for name,want:=range checks {
		data,err:=os.ReadFile(filepath.Join(root,filepath.FromSlash(name)))
		if err!=nil||string(data)!=want{t.Fatalf("%s = %q, %v; want %q",name,data,err,want)}
	}
	actual,err:=os.ReadFile(exe);if err!=nil{t.Fatal(err)}
	if string(actual)!=string(newExecutable){t.Fatal("portable updater did not install the verified executable")}
}


func TestPortableUpdaterRollsBackVersionMismatch(t *testing.T) {
	root:=t.TempDir()
	temp:=filepath.Join(root,".update-work")
	if err:=os.MkdirAll(temp,0700);err!=nil{t.Fatal(err)}
	_,wrongExecutable:=buildUpdaterTestExecutable(t,temp,"1.0.1")
	exe:=filepath.Join(root,"My-LiveHub.exe")
	oldExecutable:=[]byte("known-good executable")
	if err:=os.WriteFile(exe,oldExecutable,0700);err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(filepath.Join(root,"support.dll"),[]byte("old support"),0600);err!=nil{t.Fatal(err)}
	archive:=filepath.Join(temp,"update.zip")
	writeUpdateArchive(t,archive,map[string][]byte{
		"My-LiveHub/My-LiveHub.exe":wrongExecutable,
		"My-LiveHub/support.dll":[]byte("new support"),
		"My-LiveHub/new-file.dll":[]byte("new file"),
	})
	task:=updateTask{Root:root,Exe:exe,Package:archive,PackageType:"portable",TargetVersion:"1.0.2",TempDir:temp}
	if err:=applyPortableUpdate(task,func(string,...any){});err==nil{t.Fatal("expected version mismatch")}
	actual,err:=os.ReadFile(exe);if err!=nil{t.Fatal(err)}
	if string(actual)!=string(oldExecutable){t.Fatal("version mismatch did not restore old executable")}
	support,err:=os.ReadFile(filepath.Join(root,"support.dll"));if err!=nil||string(support)!="old support"{t.Fatalf("support rollback = %q, %v",support,err)}
	if _,err:=os.Stat(filepath.Join(root,"new-file.dll"));!os.IsNotExist(err){t.Fatalf("new file remained after rollback: %v",err)}
}

func TestPortableUpdaterRejectsZipTraversal(t *testing.T) {
	root:=t.TempDir()
	temp:=filepath.Join(root,".update-work")
	if err:=os.MkdirAll(temp,0700);err!=nil{t.Fatal(err)}
	exe:=filepath.Join(root,"My-LiveHub.exe")
	if err:=os.WriteFile(exe,[]byte("old executable"),0700);err!=nil{t.Fatal(err)}
	archive:=filepath.Join(temp,"update.zip")
	writeUpdateArchive(t,archive,map[string][]byte{"../escape.txt":[]byte("must-not-write"),"My-LiveHub.exe":[]byte("new executable")})
	task:=updateTask{Root:root,Exe:exe,Package:archive,PackageType:"portable",TargetVersion:"1.0.2",TempDir:temp}
	if err:=applyPortableUpdate(task,func(string,...any){});err==nil{t.Fatal("expected traversal archive to be rejected")}
	if _,err:=os.Stat(filepath.Join(filepath.Dir(root),"escape.txt"));!os.IsNotExist(err){t.Fatalf("traversal wrote outside target: %v",err)}
}
