package tft

import (
 "encoding/json"
 "strings"
)

type tftProcessRecord struct {
 ProcessID int `json:"ProcessId"`
 WindowHandle int64 `json:"WindowHandle"`
 WindowTitle string `json:"WindowTitle"`
}

func parseTFTProcessState(raw []byte) (running, windowFound bool, title string, err error) {
 raw=[]byte(strings.TrimSpace(string(raw)))
 if len(raw)==0 || string(raw)=="null" { return false,false,"",nil }
 var records []tftProcessRecord
 if raw[0]=='[' {
  if err=json.Unmarshal(raw,&records); err!=nil { return false,false,"",err }
 } else {
  var record tftProcessRecord
  if err=json.Unmarshal(raw,&record); err!=nil { return false,false,"",err }
  records=[]tftProcessRecord{record}
 }
 for _,record:=range records {
  if record.ProcessID<=0 { continue }
  running=true
  if record.WindowHandle!=0 { windowFound=true; if title=="" { title=record.WindowTitle } }
 }
 return
}
