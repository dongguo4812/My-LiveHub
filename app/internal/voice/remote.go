package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTTSAPIBaseURL = "https://tts.102465.xyz"
	maxTTSResponseBytes  = 32 << 20
)

type RemoteAPIEngine struct {
	provider string
	baseURL  string
	client   *http.Client
}

type remoteVoiceResponse struct {
	Provider string `json:"provider"`
	Voices   []struct {
		Label     string `json:"label"`
		VoiceName string `json:"voice_name"`
	} `json:"voices"`
}

func NewAzureEngine() *RemoteAPIEngine {
	return newRemoteAPIEngine("azure", defaultTTSAPIBaseURL)
}

func NewVolcengineEngine() *RemoteAPIEngine {
	return newRemoteAPIEngine("volcengine", defaultTTSAPIBaseURL)
}

func newRemoteAPIEngine(provider, baseURL string) *RemoteAPIEngine {
	return &RemoteAPIEngine{
		provider: provider,
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:   &http.Client{Timeout: 90 * time.Second},
	}
}

func (e *RemoteAPIEngine) ID() string {
	if e == nil {
		return ""
	}
	return e.provider
}

func (e *RemoteAPIEngine) ListVoices(ctx context.Context, locale string) ([]VoiceOption, error) {
	if e == nil || e.client == nil || e.baseURL == "" {
		return nil, errors.New("TTS API engine is not configured")
	}
	endpoint := e.baseURL + "/api/voices?provider=" + url.QueryEscape(e.provider)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create voice-list request: %w", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s voices: %w", e.provider, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readTTSAPIError(resp)
	}
	var payload remoteVoiceResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode %s voice list: %w", e.provider, err)
	}
	if payload.Provider != "" && payload.Provider != e.provider {
		return nil, fmt.Errorf("TTS API returned provider %q, expected %q", payload.Provider, e.provider)
	}
	result := make([]VoiceOption, 0, len(payload.Voices))
	for _, item := range payload.Voices {
		id := strings.TrimSpace(item.VoiceName)
		name := strings.TrimSpace(item.Label)
		if id == "" || name == "" {
			continue
		}
		voiceLocale := "zh-CN"
		lowerID := strings.ToLower(id)
		switch {
		case strings.HasPrefix(lowerID, "en_"), strings.HasPrefix(lowerID, "en-"):
			voiceLocale = "en-US"
		case strings.HasPrefix(lowerID, "jp_"), strings.HasPrefix(lowerID, "ja-"):
			voiceLocale = "ja-JP"
		}
		if locale != "" && !strings.EqualFold(locale, voiceLocale) {
			continue
		}
		gender := ""
		if strings.Contains(name, "女") {
			gender = "Female"
		} else if strings.Contains(name, "男") {
			gender = "Male"
		}
		result = append(result, VoiceOption{ID: id, Name: name, Locale: voiceLocale, Gender: gender})
	}
	return result, nil
}

func (e *RemoteAPIEngine) Synthesize(ctx context.Context, text string, options SynthesisOptions) (Audio, error) {
	if e == nil || e.client == nil || e.baseURL == "" {
		return Audio{}, errors.New("TTS API engine is not configured")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Audio{}, errors.New("speech text is empty")
	}
	payload := struct {
		Text     string `json:"text"`
		Voice    string `json:"voice"`
		Provider string `json:"provider"`
		Rate     int    `json:"rate"`
		Pitch    int    `json:"pitch"`
	}{
		Text: text, Voice: strings.TrimSpace(options.Voice), Provider: e.provider,
		Rate: parseVoiceAdjustment(options.Rate), Pitch: parseVoiceAdjustment(options.Pitch),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Audio{}, fmt.Errorf("encode TTS request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/api/tts", bytes.NewReader(body))
	if err != nil {
		return Audio{}, fmt.Errorf("create TTS request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return Audio{}, fmt.Errorf("request %s synthesis: %w", e.provider, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Audio{}, readTTSAPIError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTTSResponseBytes+1))
	if err != nil {
		return Audio{}, fmt.Errorf("read synthesized audio: %w", err)
	}
	if len(data) == 0 {
		return Audio{}, errors.New("TTS API returned empty audio")
	}
	if len(data) > maxTTSResponseBytes {
		return Audio{}, fmt.Errorf("TTS API audio exceeds %d bytes", maxTTSResponseBytes)
	}
	format := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if format == "" || strings.HasPrefix(format, "application/") {
		format = "audio/mpeg"
	}
	return Audio{Data: data, Format: format}, nil
}

func parseVoiceAdjustment(value string) int {
	value = strings.TrimSpace(value)
	value = strings.TrimSuffix(value, "Hz")
	value = strings.TrimSuffix(value, "%")
	value = strings.TrimPrefix(value, "+")
	number, _ := strconv.Atoi(value)
	return number
}

func readTTSAPIError(resp *http.Response) error {
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	detail := strings.TrimSpace(string(message))
	if detail == "" {
		detail = resp.Status
	}
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(message, &payload) == nil && strings.TrimSpace(payload.Error) != "" {
		detail = payload.Error
	}
	return fmt.Errorf("TTS API request failed (%s): %s", resp.Status, detail)
}
