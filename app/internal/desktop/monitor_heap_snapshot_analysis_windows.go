//go:build windows

package desktop

import (
 "encoding/json"
 "fmt"
 "io"
 "os"
 "sort"
 "strconv"
 "strings"
)

type heapNodeAggregate struct { TypeIndex uint64; NameIndex uint64; Count uint64; SelfBytes uint64 }
type heapSnapshotSummary struct { Nodes map[uint64]heapNodeAggregate; Strings []string; Types []string }
type heapSnapshotMeta struct { Meta struct { NodeFields []string `json:"node_fields"`; NodeTypes []json.RawMessage `json:"node_types"` } `json:"meta"` }
type heapSnapshotGrowth struct {
 Type string `json:"type"`
 Name string `json:"name"`
 FirstCount uint64 `json:"first_count"`
 SecondCount uint64 `json:"second_count"`
 DeltaCount int64 `json:"delta_count"`
 FirstSelfBytes uint64 `json:"first_self_bytes"`
 SecondSelfBytes uint64 `json:"second_self_bytes"`
 DeltaSelfBytes int64 `json:"delta_self_bytes"`
}
type heapSnapshotDiffReport struct {
 Version int `json:"version"`
 FirstSnapshot string `json:"first_snapshot"`
 SecondSnapshot string `json:"second_snapshot"`
 FirstNodeCount uint64 `json:"first_node_count"`
 SecondNodeCount uint64 `json:"second_node_count"`
 PositiveGrowth []heapSnapshotGrowth `json:"largest_positive_growth"`
}

func analyzeWebView2HeapSnapshotPair(firstPath,secondPath,outputPath string) error {
 first,err:=readHeapSnapshotSummary(firstPath);if err!=nil{return fmt.Errorf("读取第一份堆快照失败: %w",err)}
 second,err:=readHeapSnapshotSummary(secondPath);if err!=nil{return fmt.Errorf("读取第二份堆快照失败: %w",err)}
 firstNodes:=normalizeHeapNodes(first);secondNodes:=normalizeHeapNodes(second)
 keys:=make(map[string]struct{},len(firstNodes)+len(secondNodes))
 for key:=range firstNodes{keys[key]=struct{}{}}
 for key:=range secondNodes{keys[key]=struct{}{}}
 report:=heapSnapshotDiffReport{Version:1,FirstSnapshot:firstPath,SecondSnapshot:secondPath,FirstNodeCount:heapTotalNodes(first.Nodes),SecondNodeCount:heapTotalNodes(second.Nodes),PositiveGrowth:make([]heapSnapshotGrowth,0,100)}
 for key:=range keys {
  a,aok:=firstNodes[key];b,bok:=secondNodes[key]
  if !aok{a=heapNodeAggregate{}}
  if !bok{b=heapNodeAggregate{}}
  deltaBytes:=int64(b.SelfBytes)-int64(a.SelfBytes);deltaCount:=int64(b.Count)-int64(a.Count)
  if deltaBytes<=0&&deltaCount<=0{continue}
  typeName,name,_:=strings.Cut(key,"\\x00")
  report.PositiveGrowth=append(report.PositiveGrowth,heapSnapshotGrowth{Type:typeName,Name:name,FirstCount:a.Count,SecondCount:b.Count,DeltaCount:deltaCount,FirstSelfBytes:a.SelfBytes,SecondSelfBytes:b.SelfBytes,DeltaSelfBytes:deltaBytes})
 }
 sort.Slice(report.PositiveGrowth,func(i,j int)bool{if report.PositiveGrowth[i].DeltaSelfBytes==report.PositiveGrowth[j].DeltaSelfBytes{return report.PositiveGrowth[i].DeltaCount>report.PositiveGrowth[j].DeltaCount};return report.PositiveGrowth[i].DeltaSelfBytes>report.PositiveGrowth[j].DeltaSelfBytes})
 if len(report.PositiveGrowth)>100{report.PositiveGrowth=report.PositiveGrowth[:100]}
 data,err:=json.MarshalIndent(report,"","  ");if err!=nil{return err}
 return os.WriteFile(outputPath,data,0o600)
}
func normalizeHeapNodes(summary heapSnapshotSummary)map[string]heapNodeAggregate{
 normalized:=make(map[string]heapNodeAggregate,len(summary.Nodes))
 for _,item:=range summary.Nodes{
  typeName:=heapString(summary.Types,item.TypeIndex);name:=heapString(summary.Strings,item.NameIndex);key:=typeName+"\\x00"+name
  aggregate:=normalized[key];aggregate.Count+=item.Count;aggregate.SelfBytes+=item.SelfBytes;normalized[key]=aggregate
 }
 return normalized
}
func heapTotalNodes(values map[uint64]heapNodeAggregate)uint64{var total uint64;for _,item:=range values{total+=item.Count};return total}
func heapString(values []string,index uint64)string{if index>=uint64(len(values)){return ""};return values[index]}
func readHeapSnapshotSummary(path string)(heapSnapshotSummary,error){
 file,err:=os.Open(path);if err!=nil{return heapSnapshotSummary{},err};defer file.Close()
 dec:=json.NewDecoder(file);dec.UseNumber()
 summary:=heapSnapshotSummary{Nodes:make(map[uint64]heapNodeAggregate)}
 var meta heapSnapshotMeta
 nodesRead,stringsRead:=false,false
 for {
  token,tokenErr:=dec.Token();if tokenErr==io.EOF{break};if tokenErr!=nil{return summary,tokenErr}
  key,ok:=token.(string);if !ok{continue}
  switch key {
  case "snapshot":
   if err:=dec.Decode(&meta);err!=nil{return summary,err}
   if len(meta.Meta.NodeFields)==0||len(meta.Meta.NodeTypes)==0{return summary,fmt.Errorf("堆快照缺少节点字段元数据")}
   if err:=json.Unmarshal(meta.Meta.NodeTypes[0],&summary.Types);err!=nil{return summary,err}
  case "nodes":
   if err:=readHeapSnapshotNodes(dec,meta.Meta.NodeFields,summary.Nodes);err!=nil{return summary,err};nodesRead=true
  case "strings":
   if err:=dec.Decode(&summary.Strings);err!=nil{return summary,err};stringsRead=true
  default:
   if err:=skipHeapJSONValue(dec);err!=nil{return summary,err}
  }
 }
 if !nodesRead||!stringsRead{return summary,fmt.Errorf("堆快照缺少 nodes 或 strings 数据")}
 return summary,nil
}
func readHeapSnapshotNodes(dec *json.Decoder,fields []string,out map[uint64]heapNodeAggregate)error{
 typeIndex,nameIndex,sizeIndex:=-1,-1,-1
 for i,name:=range fields{switch name{case "type":typeIndex=i;case "name":nameIndex=i;case "self_size":sizeIndex=i}}
 if typeIndex<0||nameIndex<0||sizeIndex<0{return fmt.Errorf("堆快照节点字段不包含 type/name/self_size")}
 token,err:=dec.Token();if err!=nil{return err};if token!=json.Delim('['){return fmt.Errorf("nodes 不是数组")}
 width:=len(fields);var values=make([]uint64,width)
 for dec.More(){
  for i:=0;i<width;i++{var number json.Number;if err:=dec.Decode(&number);err!=nil{return err};value,err:=strconv.ParseUint(number.String(),10,64);if err!=nil{return err};values[i]=value}
  key:=(values[typeIndex]<<32)|(values[nameIndex]&0xffffffff)
  item:=out[key];item.TypeIndex=values[typeIndex];item.NameIndex=values[nameIndex];item.Count++;item.SelfBytes+=values[sizeIndex];out[key]=item
 }
 _,err=dec.Token();return err
}
func skipHeapJSONValue(dec *json.Decoder)error{
 token,err:=dec.Token();if err!=nil{return err}
 delimiter,ok:=token.(json.Delim);if !ok{return nil}
 switch delimiter {
 case '{':
  for dec.More(){if _,err:=dec.Token();err!=nil{return err};if err:=skipHeapJSONValue(dec);err!=nil{return err}}
  _,err=dec.Token();return err
 case '[':
  for dec.More(){if err:=skipHeapJSONValue(dec);err!=nil{return err}}
  _,err=dec.Token();return err
 default:return nil
 }
}
