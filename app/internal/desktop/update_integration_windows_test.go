//go:build windows

package desktop

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeUpdateArchive(t *testing.T, archivePath string, files map[string]string) {
	t.Helper()
	f,err:=os.Create(archivePath);if err!=nil{t.Fatal(err)}
	zw:=zip.NewWriter(f)
	for name,value:=range files {
		entry,err:=zw.Create(name);if err!=nil{t.Fatal(err)}
		if _,err:=entry.Write([]byte(value));err!=nil{t.Fatal(err)}
	}
	if err:=zw.Close();err!=nil{t.Fatal(err)}
	if err:=f.Close();err!=nil{t.Fatal(err)}
}

func TestPortableUpdaterReplacesFilesAndPreservesUserData(t *testing.T) {
	root:=t.TempDir()
	temp:=filepath.Join(root,".update-work")
	if err:=os.MkdirAll(temp,0700);err!=nil{t.Fatal(err)}
	exe:=filepath.Join(root,"My-LiveHub.exe")
	if err:=os.WriteFile(exe,[]byte("old executable"),0700);err!=nil{t.Fatal(err)}
	for name,value:=range map[string]string{
		"config/local/settings.json":"keep-config",
		"cache/item.bin":"keep-cache",
		"logs/app.log":"keep-log",
		"modules/lol_hex_display/data/user.db":"keep-module-data",
		"old-support.dll":"old-file",
	} {
		path:=filepath.Join(root,filepath.FromSlash(name))
		if err:=os.MkdirAll(filepath.Dir(path),0755);err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(path,[]byte(value),0600);err!=nil{t.Fatal(err)}
	}
	archive:=filepath.Join(temp,"update.zip")
	writeUpdateArchive(t,archive,map[string]string{
		"My-LiveHub/My-LiveHub.exe":"new executable",
		"My-LiveHub/new-support.dll":"new file",
		"My-LiveHub/config/local/settings.json":"must-not-overwrite",
		"My-LiveHub/modules/lol_hex_display/data/user.db":"must-not-overwrite",
	})
	task:=updateTask{Root:root,Exe:exe,Package:archive,PackageType:"portable",TargetVersion:"test",TempDir:temp}
	if err:=applyPortableUpdate(task,func(string,...any){});err!=nil{t.Fatal(err)}
	checks:=map[string]string{
		"My-LiveHub.exe":"new executable",
		"config/local/settings.json":"keep-config",
		"cache/item.bin":"keep-cache",
		"logs/app.log":"keep-log",
		"modules/lol_hex_display/data/user.db":"keep-module-data",
		"new-support.dll":"new file",
	}
	for name,want:=range checks {
		data,err:=os.ReadFile(filepath.Join(root,filepath.FromSlash(name)))
		if err!=nil||string(data)!=want{t.Fatalf("%s = %q, %v; want %q",name,data,err,want)}
	}
}

func TestPortableUpdaterRejectsZipTraversal(t *testing.T) {
	root:=t.TempDir()
	temp:=filepath.Join(root,".update-work")
	if err:=os.MkdirAll(temp,0700);err!=nil{t.Fatal(err)}
	exe:=filepath.Join(root,"My-LiveHub.exe")
	if err:=os.WriteFile(exe,[]byte("old executable"),0700);err!=nil{t.Fatal(err)}
	archive:=filepath.Join(temp,"update.zip")
	writeUpdateArchive(t,archive,map[string]string{"../escape.txt":"must-not-write","My-LiveHub.exe":"new executable"})
	task:=updateTask{Root:root,Exe:exe,Package:archive,PackageType:"portable",TargetVersion:"test",TempDir:temp}
	if err:=applyPortableUpdate(task,func(string,...any){});err==nil{t.Fatal("expected traversal archive to be rejected")}
	if _,err:=os.Stat(filepath.Join(filepath.Dir(root),"escape.txt"));!os.IsNotExist(err){t.Fatalf("traversal wrote outside target: %v",err)}
}
