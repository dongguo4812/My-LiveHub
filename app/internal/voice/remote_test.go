package voice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteAPIEngineListVoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/voices" || r.URL.Query().Get("provider") != "volcengine" {
			t.Fatalf("unexpected request: %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"provider":"volcengine","voices":[{"label":"清新女声 中英混","voice_name":"zh_female_qingxin"},{"label":"澳英女声","voice_name":"en_female_sarah"}]}`))
	}))
	defer server.Close()

	engine := newRemoteAPIEngine("volcengine", server.URL)
	voices, err := engine.ListVoices(context.Background(), "zh-CN")
	if err != nil {
		t.Fatalf("ListVoices() error = %v", err)
	}
	if len(voices) != 1 || voices[0].ID != "zh_female_qingxin" || voices[0].Name != "清新女声 中英混" {
		t.Fatalf("unexpected voices: %+v", voices)
	}
}

func TestRemoteAPIEngineSynthesize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/tts" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var payload struct {
			Text     string `json:"text"`
			Voice    string `json:"voice"`
			Provider string `json:"provider"`
			Rate     int    `json:"rate"`
			Pitch    int    `json:"pitch"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if payload.Text != "测试播报" || payload.Voice != "zh-CN-XiaoxiaoNeural" || payload.Provider != "azure" || payload.Rate != 10 || payload.Pitch != -2 {
			t.Fatalf("unexpected request payload: %+v", payload)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("mp3-audio"))
	}))
	defer server.Close()

	engine := newRemoteAPIEngine("azure", server.URL)
	audio, err := engine.Synthesize(context.Background(), " 测试播报 ", SynthesisOptions{
		Voice: "zh-CN-XiaoxiaoNeural", Rate: "+10%", Pitch: "-2Hz",
	})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if string(audio.Data) != "mp3-audio" || audio.Format != "audio/mpeg" {
		t.Fatalf("unexpected audio: format=%q data=%q", audio.Format, audio.Data)
	}
}

func TestRemoteAPIEngineReportsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"unknown voice"}`, http.StatusBadRequest)
	}))
	defer server.Close()

	engine := newRemoteAPIEngine("azure", server.URL)
	_, err := engine.Synthesize(context.Background(), "测试", SynthesisOptions{Voice: "invalid"})
	if err == nil || !strings.Contains(err.Error(), "unknown voice") {
		t.Fatalf("expected API error detail, got %v", err)
	}
}

func containsString(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
