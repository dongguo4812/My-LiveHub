package config

import "testing"

func TestNormalizeHuyaRoomID(t *testing.T) {
	tests:=[]struct{input,want string; wantErr bool}{
		{"123456","123456",false},
		{" https://www.huya.com/123456 ","123456",false},
		{"http://m.huya.com/98765","98765",false},
		{"","",false},
		{"https://example.com/123","",true},
		{"https://www.huya.com/room/123","",true},
		{"abc","",true},
		{"0","",true},
	}
	for _,tt:=range tests{
		got,err:=NormalizeHuyaRoomID(tt.input)
		if (err!=nil)!=tt.wantErr{t.Errorf("NormalizeHuyaRoomID(%q) error=%v wantErr=%v",tt.input,err,tt.wantErr);continue}
		if err==nil&&got!=tt.want{t.Errorf("NormalizeHuyaRoomID(%q)=%q want %q",tt.input,got,tt.want)}
	}
}
