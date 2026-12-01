package tft

import "testing"

func TestParseTFTProcessState(t *testing.T) {
 tests:=[]struct{name,raw string; running,window bool; title string}{
  {"no process","[]",false,false,""},
  {"process without window",`{"ProcessId":123,"WindowHandle":0,"WindowTitle":""}`,true,false,""},
  {"game window",`{"ProcessId":123,"WindowHandle":456,"WindowTitle":"TFT"}`,true,true,"TFT"},
  {"multiple processes",`[{"ProcessId":123,"WindowHandle":0},{"ProcessId":124,"WindowHandle":789,"WindowTitle":"TFT"}]`,true,true,"TFT"},
 }
 for _,tt:=range tests { t.Run(tt.name,func(t *testing.T) {
  running,window,title,err:=parseTFTProcessState([]byte(tt.raw))
  if err!=nil { t.Fatal(err) }
  if running!=tt.running || window!=tt.window || title!=tt.title { t.Fatalf("got running=%v window=%v title=%q",running,window,title) }
 })}
}
