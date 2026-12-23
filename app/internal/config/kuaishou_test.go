package config

import "testing"

func TestNormalizeKuaishouRoomNumberAndLiveLink(t *testing.T) {
	tests:=[]struct{input,want string}{
		{" 123456 ","123456"},
		{"https://live.kuaishou.com/u/abc_123","abc_123"},
		{"http://live.kuaishou.com/u/room-id","room-id"},
		{"",""},
	}
	for _,tc:=range tests{
		got,err:=NormalizeKuaishouRoomID(tc.input)
		if err!=nil{t.Errorf("%q: %v",tc.input,err);continue}
		if got!=tc.want{t.Errorf("%q: got %q want %q",tc.input,got,tc.want)}
	}
}

func TestNormalizeKuaishouRoomIDRejectsUntrustedOrMalformedValues(t *testing.T) {
	for _,input:=range []string{
		"https://live.kuaishou.com.evil.example/u/123",
		"https://example.com/u/123",
		"https://v.kuaishou.com/short",
		"https://live.kuaishou.com/123",
		"room id with spaces",
		"javascript:alert(1)",
	}{
		if _,err:=NormalizeKuaishouRoomID(input);err==nil{t.Errorf("expected %q to be rejected",input)}
	}
}

func TestKuaishouConfigAllowsEmptyRoomID(t *testing.T) {
	if err:= (KuaishouConfig{}).Validate();err!=nil{t.Fatal(err)}
}

func TestKuaishouConfigDefaultsAutomaticCaptureToDisabled(t *testing.T) {
	cfg := DefaultKuaishouConfig()
	if cfg.AutoCaptureEnabled { t.Fatal("automatic stream capture must be disabled by default") }
	if err := cfg.Validate(); err != nil { t.Fatalf("default config should be valid: %v", err) }
}
