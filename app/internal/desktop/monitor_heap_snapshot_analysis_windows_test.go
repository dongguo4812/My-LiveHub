//go:build windows

package desktop

import (
 "encoding/json"
 "os"
 "path/filepath"
 "testing"
)

func writeTestHeapSnapshot(t *testing.T,path string,stringsTable []string,nameIndex uint64,selfSize uint64){
 t.Helper()
 document:=map[string]any{
  "snapshot":map[string]any{"meta":map[string]any{"node_fields":[]string{"type","name","id","self_size","edge_count","trace_node_id","detachedness"},"node_types":[]any{[]string{"hidden","array","string","object"}}}},
  "nodes":[]uint64{3,nameIndex,1,selfSize,0,0,0},
  "edges":[]any{},
  "strings":stringsTable,
 }
 data,err:=json.Marshal(document);if err!=nil{t.Fatal(err)}
 if err=os.WriteFile(path,data,0o600);err!=nil{t.Fatal(err)}
}
func TestAnalyzeWebView2HeapSnapshotPairMatchesStringNamesAcrossDifferentStringTables(t *testing.T){
 dir:=t.TempDir();first:=filepath.Join(dir,"first.heapsnapshot");second:=filepath.Join(dir,"second.heapsnapshot");output:=filepath.Join(dir,"diff.json")
 writeTestHeapSnapshot(t,first,[]string{"","Widget","Other"},1,100)
 writeTestHeapSnapshot(t,second,[]string{"","Other","Widget"},2,180)
 if err:=analyzeWebView2HeapSnapshotPair(first,second,output);err!=nil{t.Fatal(err)}
 data,err:=os.ReadFile(output);if err!=nil{t.Fatal(err)}
 var report heapSnapshotDiffReport;if err=json.Unmarshal(data,&report);err!=nil{t.Fatal(err)}
 if report.FirstNodeCount!=1||report.SecondNodeCount!=1{t.Fatalf("unexpected node totals: %d -> %d",report.FirstNodeCount,report.SecondNodeCount)}
 if len(report.PositiveGrowth)!=1{t.Fatalf("expected one growth group, got %d: %+v",len(report.PositiveGrowth),report.PositiveGrowth)}
 growth:=report.PositiveGrowth[0]
 if growth.Type!="object"||growth.Name!="Widget"||growth.DeltaSelfBytes!=80||growth.DeltaCount!=0{t.Fatalf("unexpected growth result: %+v",growth)}
}
