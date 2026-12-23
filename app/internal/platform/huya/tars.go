package huya

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	tarsInt8=0; tarsInt16=1; tarsInt32=2; tarsInt64=3
	tarsString1=6; tarsString4=7; tarsMap=8; tarsList=9
	tarsStructBegin=10; tarsStructEnd=11; tarsZero=12; tarsSimpleList=13
)

type tarsWriter struct{ data []byte }
func (w *tarsWriter) head(tag,typ byte){if tag<15{w.data=append(w.data,tag<<4|typ)}else{w.data=append(w.data,0xf0|typ,tag)}}
func (w *tarsWriter) int64(tag byte, value int64) {
	if value == 0 { w.head(tag, tarsZero); return }
	if value >= -128 && value <= 127 { w.head(tag, tarsInt8); w.data = append(w.data, byte(value)); return }
	if value >= -32768 && value <= 32767 { w.head(tag, tarsInt16); w.data = append(w.data, byte(value>>8), byte(value)); return }
	if value >= -2147483648 && value <= 2147483647 { w.head(tag, tarsInt32); var b [4]byte; binary.BigEndian.PutUint32(b[:], uint32(value)); w.data = append(w.data, b[:]...); return }
	w.head(tag, tarsInt64); var b [8]byte; binary.BigEndian.PutUint64(b[:], uint64(value)); w.data = append(w.data, b[:]...)
}
func (w *tarsWriter) stringStringMap(tag byte, values map[string]string) {
	w.head(tag, tarsMap); w.int32(0, int32(len(values)))
	for key, value := range values { w.string(0, key); w.string(1, value) }
}
func (w *tarsWriter) stringBytesMap(tag byte, values map[string][]byte) {
	w.head(tag, tarsMap); w.int32(0, int32(len(values)))
	for key, value := range values { w.string(0, key); w.bytes(1, value) }
}
func (w *tarsWriter) int32(tag byte,value int32){
	if value==0{w.head(tag,tarsZero);return}
	if value>=-128&&value<=127{w.head(tag,tarsInt8);w.data=append(w.data,byte(value));return}
	if value>=-32768&&value<=32767{w.head(tag,tarsInt16);w.data=append(w.data,byte(value>>8),byte(value));return}
	w.head(tag,tarsInt32);var b [4]byte;binary.BigEndian.PutUint32(b[:],uint32(value));w.data=append(w.data,b[:]...)
}
func (w *tarsWriter) string(tag byte,value string){if len(value)<=255{w.head(tag,tarsString1);w.data=append(w.data,byte(len(value)))}else{w.head(tag,tarsString4);var b [4]byte;binary.BigEndian.PutUint32(b[:],uint32(len(value)));w.data=append(w.data,b[:]...)};w.data=append(w.data,value...)}
func (w *tarsWriter) bytes(tag byte,value []byte){w.head(tag,tarsSimpleList);w.head(0,tarsInt8);w.int32(0,int32(len(value)));w.data=append(w.data,value...)}
func (w *tarsWriter) stringList(tag byte,values []string){w.head(tag,tarsList);w.int32(0,int32(len(values)));for _,value:=range values{w.string(0,value)}}

type tarsHead struct{tag,typ byte}
type tarsReader struct{data []byte;pos int}
func (r *tarsReader) head()(tarsHead,error){
	if r.pos>=len(r.data){return tarsHead{},errors.New("TARS 数据不足")}
	b:=r.data[r.pos];r.pos++
	h:=tarsHead{tag:b>>4,typ:b&15}
	if h.tag==15{if r.pos>=len(r.data){return tarsHead{},errors.New("TARS 扩展 tag 数据不足")};h.tag=r.data[r.pos];r.pos++}
	return h,nil
}
func (r *tarsReader) skip(typ byte)error{
	advance:=func(n int)error{if n<0||r.pos+n>len(r.data){return errors.New("TARS 字段长度越界")};r.pos+=n;return nil}
	switch typ{
	case tarsInt8:return advance(1)
	case tarsInt16:return advance(2)
	case tarsInt32:return advance(4)
	case tarsInt64:return advance(8)
	case tarsZero,tarsStructEnd:return nil
	case tarsString1:if r.pos>=len(r.data){return errors.New("TARS 字符串长度缺失")};n:=int(r.data[r.pos]);r.pos++;return advance(n)
	case tarsString4:if r.pos+4>len(r.data){return errors.New("TARS 字符串长度缺失")};n:=int(binary.BigEndian.Uint32(r.data[r.pos:]));r.pos+=4;return advance(n)
	case tarsSimpleList:
		if _,err:=r.head();err!=nil{return err};n:=r.readInt32(0,-1);return advance(int(n))
	case tarsList:
		n:=r.readInt32(0,-1);if n<0||n>100000{return errors.New("TARS 列表长度异常")};for i:=int32(0);i<n;i++{h,e:=r.head();if e!=nil{return e};if e=r.skip(h.typ);e!=nil{return e}};return nil
	case tarsMap:
		n:=r.readInt32(0,-1);if n<0||n>100000{return errors.New("TARS Map 长度异常")};for i:=int32(0);i<n*2;i++{h,e:=r.head();if e!=nil{return e};if e=r.skip(h.typ);e!=nil{return e}};return nil
	case tarsStructBegin:
		for r.pos<len(r.data){h,e:=r.head();if e!=nil{return e};if h.typ==tarsStructEnd{return nil};if e=r.skip(h.typ);e!=nil{return e}}
		return errors.New("TARS 结构体未闭合")
	default:return fmt.Errorf("未知 TARS 类型 %d",typ)
	}
}
func (r *tarsReader) find(tag byte)(tarsHead,error){
	start:=r.pos
	for r.pos<len(r.data){start:=r.pos;h,e:=r.head();if e!=nil{break};if h.typ==tarsStructEnd{r.pos=start;break};if h.tag==tag{return h,nil};if h.tag>tag{r.pos=start;break};if e=r.skip(h.typ);e!=nil{break}}
	r.pos=start
	return tarsHead{},fmt.Errorf("找不到 TARS tag=%d",tag)
}
func (r *tarsReader) readInt32(tag byte,def int32)int32{
	h,e:=r.head();if e!=nil||h.tag!=tag{if e==nil{r.pos--};return def};return r.intValue(h,def)
}
func (r *tarsReader) readInt32Tag(tag byte,def int32)int32{h,e:=r.find(tag);if e!=nil{return def};return r.intValue(h,def)}
func (r *tarsReader) intValue(h tarsHead,def int32)int32{
	switch h.typ{
	case tarsZero:return 0
	case tarsInt8:if r.pos+1>len(r.data){return def};v:=int8(r.data[r.pos]);r.pos++;return int32(v)
	case tarsInt16:if r.pos+2>len(r.data){return def};v:=int16(binary.BigEndian.Uint16(r.data[r.pos:]));r.pos+=2;return int32(v)
	case tarsInt32:if r.pos+4>len(r.data){return def};v:=int32(binary.BigEndian.Uint32(r.data[r.pos:]));r.pos+=4;return v
	case tarsInt64:if r.pos+8>len(r.data){return def};v:=int64(binary.BigEndian.Uint64(r.data[r.pos:]));r.pos+=8;return int32(v)
	default:return def
	}
}
func (r *tarsReader) readInt64Tag(tag byte,def int64)int64{
	h,e:=r.find(tag);if e!=nil{return def}
	switch h.typ{
	case tarsZero:return 0
	case tarsInt8:if r.pos+1>len(r.data){return def};v:=int8(r.data[r.pos]);r.pos++;return int64(v)
	case tarsInt16:if r.pos+2>len(r.data){return def};v:=int16(binary.BigEndian.Uint16(r.data[r.pos:]));r.pos+=2;return int64(v)
	case tarsInt32:if r.pos+4>len(r.data){return def};v:=int32(binary.BigEndian.Uint32(r.data[r.pos:]));r.pos+=4;return int64(v)
	case tarsInt64:if r.pos+8>len(r.data){return def};v:=int64(binary.BigEndian.Uint64(r.data[r.pos:]));r.pos+=8;return v
	default:return def
	}
}
func (r *tarsReader) readStringTag(tag byte,def string)string{
	h,e:=r.find(tag);if e!=nil{return def};var n int
	switch h.typ{case tarsZero:return def;case tarsString1:if r.pos>=len(r.data){return def};n=int(r.data[r.pos]);r.pos++;case tarsString4:if r.pos+4>len(r.data){return def};n=int(binary.BigEndian.Uint32(r.data[r.pos:]));r.pos+=4;default:return def}
	if n<0||r.pos+n>len(r.data){return def};s:=string(r.data[r.pos:r.pos+n]);r.pos+=n;return s
}
func (r *tarsReader) readBytesTag(tag byte)([]byte,error){
	h,e:=r.find(tag);if e!=nil{return nil,e};if h.typ!=tarsSimpleList{return nil,fmt.Errorf("TARS tag %d 不是字节数组",tag)}
	if _,e=r.head();e!=nil{return nil,e};n:=r.readInt32(0,-1);if n<0||int64(r.pos)+int64(n)>int64(len(r.data)){return nil,errors.New("TARS 字节数组长度异常")}
	out:=append([]byte(nil),r.data[r.pos:r.pos+int(n)]...);r.pos+=int(n);return out,nil
}
func (r *tarsReader) structBegin(tag byte)error{h,e:=r.find(tag);if e!=nil{return e};if h.typ!=tarsStructBegin{return fmt.Errorf("TARS tag %d 不是结构体",tag)};return nil}

// readStructTag extracts a nested TARS struct and advances the parent reader
// past its matching STRUCT_END marker.
func (r *tarsReader) readStructTag(tag byte) (tarsReader, error) {
	h, err := r.find(tag)
	if err != nil {
		return tarsReader{}, err
	}
	if h.typ != tarsStructBegin {
		return tarsReader{}, fmt.Errorf("TARS tag %d 不是结构体", tag)
	}
	bodyStart := r.pos
	scanner := *r
	if err := scanner.skip(tarsStructBegin); err != nil {
		return tarsReader{}, err
	}
	bodyEnd := scanner.pos - 1
	if bodyEnd < bodyStart || bodyEnd > len(r.data) {
		return tarsReader{}, errors.New("TARS 嵌套结构体边界异常")
	}
	r.pos = scanner.pos
	return tarsReader{data: r.data[bodyStart:bodyEnd]}, nil
}

// readListCountTag reads the element count of a TARS list field.
func (r *tarsReader) readListCountTag(tag byte) int {
	h, err := r.find(tag)
	if err != nil || h.typ != tarsList {
		return -1
	}
	count := r.readInt32(0, -1)
	if count < 0 || count > 100000 {
		return -1
	}
	return int(count)
}

// readStructListTag returns readers over the contents of each struct in a TARS list.
// Each returned reader is independent and can safely read fields by tag.
func (r *tarsReader) readStructListTag(tag byte) ([]tarsReader, error) {
	h, err := r.find(tag)
	if err != nil {
		return nil, err
	}
	if h.typ != tarsList {
		return nil, fmt.Errorf("TARS tag %d 不是结构体列表", tag)
	}
	count := r.readInt32(0, -1)
	if count < 0 || count > 4096 {
		return nil, fmt.Errorf("TARS 结构体列表长度异常: %d", count)
	}
	items := make([]tarsReader, 0, count)
	for i := int32(0); i < count; i++ {
		element, err := r.head()
		if err != nil || element.typ != tarsStructBegin {
			return nil, fmt.Errorf("TARS 列表第 %d 项不是结构体", i)
		}
		bodyStart := r.pos
		scanner := *r
		if err := scanner.skip(tarsStructBegin); err != nil {
			return nil, err
		}
		// The closing STRUCT_END header is consumed by skip and is one byte
		// for tag 0, which is how Huya encodes these structures.
		bodyEnd := scanner.pos - 1
		if bodyEnd < bodyStart || bodyEnd > len(r.data) {
			return nil, errors.New("TARS 结构体边界异常")
		}
		items = append(items, tarsReader{data: r.data[bodyStart:bodyEnd]})
		r.pos = scanner.pos
	}
	return items, nil
}
