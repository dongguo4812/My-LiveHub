package voice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVolcengineEngineListVoices(t *testing.T) {
	engine := NewVolcengineEngine()
	voices, err := engine.ListVoices(context.Background(), "zh-CN")
	if err != nil {
		t.Fatalf("ListVoices() error = %v", err)
	}
	if len(voices) != 7 {
		t.Fatalf("expected 7 Chinese voices, got %d", len(voices))
	}
	if voices[0].ID != "zh_female_story" || voices[0].Name != "少儿故事 中英混" {
		t.Fatalf("unexpected first voice: %+v", voices[0])
	}
}

func TestVolcengineEngineSynthesizeSkipsInvalidDetectedLanguage(t *testing.T) {
	audioBytes := []byte("volcengine-mp3")
	audioBase64 := base64.StdEncoding.EncodeToString(audioBytes)
	detectCalled := false
	synthesizeCalled := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/langdetect/v1/":
			detectCalled = true
			if r.Method != http.MethodPost || r.Header.Get("Origin") != "chrome-extension://klgfhbiooeogdfodpopgppeadghjjemk" {
				t.Errorf("unexpected language-detection request: method=%s headers=%v", r.Method, r.Header)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"language":"not_lang","base_resp":{"status_code":0}}`))
		case "/crx/tts/v1/":
			synthesizeCalled = true
			if r.Method != http.MethodPost || r.Header.Get("User-Agent") == "" {
				t.Errorf("unexpected synthesis request: method=%s headers=%v", r.Method, r.Header)
			}
			var payload struct {
				Text     string `json:"text"`
				Speaker  string `json:"speaker"`
				Language string `json:"language"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode synthesis request: %v", err)
			}
			if payload.Text != "测试播报" || payload.Speaker != "zh_female_story" || payload.Language != "" {
				t.Errorf("unexpected synthesis payload: %+v", payload)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"audio":{"data":"` + audioBase64 + `"},"base_resp":{"status_code":0,"status_message":""}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine := newVolcengineEngine(server.Client(), server.URL+"/crx/tts/v1/", server.URL+"/web/langdetect/v1/")
	engine.retryDelay = 0
	audio, err := engine.Synthesize(context.Background(), " 测试播报 ", SynthesisOptions{Voice: "zh_female_story"})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if !detectCalled || !synthesizeCalled {
		t.Fatalf("expected both requests, detect=%t synthesize=%t", detectCalled, synthesizeCalled)
	}
	if string(audio.Data) != string(audioBytes) || audio.Format != "audio/mpeg" {
		t.Fatalf("unexpected audio: format=%q data=%q", audio.Format, audio.Data)
	}
}

func TestVolcengineEngineSynthesizeIncludesDetectedLanguage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/langdetect/v1/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"language":"zh","base_resp":{"status_code":0}}`))
		case "/crx/tts/v1/":
			var payload struct {
				Language string `json:"language"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode synthesis request: %v", err)
			}
			if payload.Language != "zh" {
				t.Errorf("expected detected language zh, got %q", payload.Language)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"audio":{"data":"bXAz"},"base_resp":{"status_code":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine := newVolcengineEngine(server.Client(), server.URL+"/crx/tts/v1/", server.URL+"/web/langdetect/v1/")
	engine.retryDelay = 0
	if _, err := engine.Synthesize(context.Background(), "测试", SynthesisOptions{Voice: "zh_female_story"}); err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
}

func TestVolcengineEngineReportsApplicationError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/langdetect/v1/" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"language":"not_lang"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"audio":null,"base_resp":{"status_code":400,"status_message":"invalid speaker"}}`))
	}))
	defer server.Close()

	engine := newVolcengineEngine(server.Client(), server.URL+"/crx/tts/v1/", server.URL+"/web/langdetect/v1/")
	engine.retryDelay = 0
	_, err := engine.Synthesize(context.Background(), "测试", SynthesisOptions{Voice: "invalid"})
	if err == nil || !strings.Contains(err.Error(), "code=400") || !strings.Contains(err.Error(), "invalid speaker") {
		t.Fatalf("expected detailed application error, got %v", err)
	}
}
