package huya

import "testing"

func TestTarsRoundTripPrimitiveFields(t *testing.T) {
	var writer tarsWriter
	writer.int32(0,16)
	writer.string(1,"chat:12345")
	writer.bytes(2,[]byte{1,2,3,4})
	reader:=tarsReader{data:writer.data}
	if got:=reader.readInt32Tag(0,-1);got!=16{t.Fatalf("int32=%d",got)}
	if got:=reader.readStringTag(1,"");got!="chat:12345"{t.Fatalf("string=%q",got)}
	got,err:=reader.readBytesTag(2)
	if err!=nil{t.Fatal(err)}
	if len(got)!=4||got[0]!=1||got[3]!=4{t.Fatalf("bytes=%v",got)}
}

func TestBuildHuyaRegisterPayload(t *testing.T) {
	payload:=buildHuyaRegisterPayload(987654321)
	outer:=tarsReader{data:payload}
	if got:=outer.readInt32Tag(0,-1);got!=16{t.Fatalf("command=%d",got)}
	encoded,err:=outer.readBytesTag(1);if err!=nil{t.Fatal(err)}
	oos:=tarsReader{data:encoded}
	// The first field is a TARS list containing two subscription topics.
	head,err:=oos.head();if err!=nil{t.Fatal(err)}
	if head.tag!=0||head.typ!=tarsList{t.Fatalf("unexpected topic list header: %#v",head)}
	count:=oos.readInt32(0,-1);if count!=2{t.Fatalf("topic count=%d",count)}
	if first:=readTarsSequentialString(&oos);first!="live:987654321"{t.Fatalf("first topic=%q",first)}
	if second:=readTarsSequentialString(&oos);second!="chat:987654321"{t.Fatalf("second topic=%q",second)}
}

func readTarsSequentialString(r *tarsReader)string{
	h,err:=r.head();if err!=nil{return ""}
	if h.typ==tarsString1&&r.pos<len(r.data){n:=int(r.data[r.pos]);r.pos++;if r.pos+n<=len(r.data){s:=string(r.data[r.pos:r.pos+n]);r.pos+=n;return s}}
	return ""
}
