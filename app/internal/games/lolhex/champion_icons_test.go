package lolhex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectChampionImageType(t *testing.T) {
	tests:=[]struct{name string;data []byte;want string}{
		{"png",[]byte("\x89PNG\r\n\x1a\nrest"),"image/png"},
		{"jpeg",[]byte{0xff,0xd8,0xff,0x00},"image/jpeg"},
		{"gif",[]byte("GIF89a-rest"),"image/gif"},
		{"webp",[]byte("RIFFxxxxWEBPrest"),"image/webp"},
		{"invalid",[]byte("not-image"),""},
	}
	for _,test:=range tests{
		t.Run(test.name,func(t *testing.T){
			got,_:=detectChampionImageType(test.data)
			if got!=test.want{t.Fatalf("mime=%q want %q",got,test.want)}
		})
	}
}

func TestChampionIconManagerWritesAndReadsOnlyRecognizedImageBytes(t *testing.T) {
	manager,err:=NewChampionIconManager(t.TempDir(),nil)
	if err!=nil{t.Fatal(err)}
	valid:=[]byte("\x89PNG\r\n\x1a\nexample")
	if err:=manager.write(22,valid);err!=nil{t.Fatal(err)}
	got,mimeType,ok:=manager.Read(22)
	if !ok||mimeType!="image/png"||string(got)!=string(valid){t.Fatalf("Read() = %q %q %v",got,mimeType,ok)}
	path:=filepath.Join(manager.dir,"23.img")
	if err:=os.WriteFile(path,[]byte("bad"),0600);err!=nil{t.Fatal(err)}
	if _,_,ok:=manager.Read(23);ok{t.Fatal("invalid image cache should be rejected")}
	if _,err:=os.Stat(path);!os.IsNotExist(err){t.Fatalf("invalid cache was not deleted: %v",err)}
}
