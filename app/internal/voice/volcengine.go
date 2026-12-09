package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultVolcengineTTSURL      = "https://translate.volcengine.com/crx/tts/v1/"
	defaultVolcengineDetectURL   = "https://translate.volcengine.com/web/langdetect/v1/"
	maxVolcengineResponseBytes   = 32 << 20
	maxVolcengineJSONBytes       = 2 << 20
	volcengineRetryAttempts      = 3
)

type VolcengineEngine struct {
	client       *http.Client
	synthesizeURL string
	detectURL     string
	retryDelay    time.Duration
}

type volcengineVoice struct {
	id     string
	name   string
	locale string
	gender string
}

var volcengineVoices = []volcengineVoice{
	{id: "zh_female_story", name: "少儿故事 中英混", locale: "zh-CN", gender: "Female"},
	{id: "zh_female_qingxin", name: "清新女声 中英混", locale: "zh-CN", gender: "Female"},
	{id: "zh_female_zhubo", name: "女主播 中英混", locale: "zh-CN", gender: "Female"},
	{id: "zh_male_zhubo", name: "男主播 中英混", locale: "zh-CN", gender: "Male"},
	{id: "zh_male_xiaoming", name: "影视男解说 中英混", locale: "zh-CN", gender: "Male"},
	{id: "zh_female_sichuan", name: "四川女声 川英混", locale: "zh-CN", gender: "Female"},
	{id: "zh_male_rap", name: "嘻哈男歌手 中英混", locale: "zh-CN", gender: "Male"},
	{id: "en_female_sarah", name: "澳英女声 澳洲英语", locale: "en-AU", gender: "Female"},
	{id: "jp_male_satoshi", name: "活力男青年 日语", locale: "ja-JP", gender: "Male"},
	{id: "jp_female_hana", name: "温柔女声 日语", locale: "ja-JP", gender: "Female"},
}

func NewVolcengineEngine() *VolcengineEngine {
	return newVolcengineEngine(
		&http.Client{Timeout: 90 * time.Second},
		defaultVolcengineTTSURL,
		defaultVolcengineDetectURL,
	)
}

func newVolcengineEngine(client *http.Client, synthesizeURL, detectURL string) *VolcengineEngine {
	return &VolcengineEngine{
		client:        client,
		synthesizeURL: strings.TrimSpace(synthesizeURL),
		detectURL:     strings.TrimSpace(detectURL),
		retryDelay:    2 * time.Second,
	}
}

func (e *VolcengineEngine) ID() string { return "volcengine" }

func (e *VolcengineEngine) ListVoices(_ context.Context, locale string) ([]VoiceOption, error) {
	if e == nil {
		return nil, errors.New("火山语音引擎未初始化")
	}
	locale = strings.TrimSpace(locale)
	result := make([]VoiceOption, 0, len(volcengineVoices))
	for _, item := range volcengineVoices {
		if locale != "" && !strings.EqualFold(locale, item.locale) {
			continue
		}
		result = append(result, VoiceOption{
			ID: item.id, Name: item.name, Locale: item.locale, Gender: item.gender,
		})
	}
	return result, nil
}

func (e *VolcengineEngine) Synthesize(ctx context.Context, text string, options SynthesisOptions) (Audio, error) {
	if e == nil || e.client == nil || e.synthesizeURL == "" {
		return Audio{}, errors.New("火山语音引擎未正确配置")
	}
	text = strings.TrimSpace(text)
	voice := strings.TrimSpace(options.Voice)
	if text == "" {
		return Audio{}, errors.New("speech text is empty")
	}
	if voice == "" {
		return Audio{}, errors.New("火山语音音色不能为空")
	}

	// 与 edge-tts-api2027 的直连实现保持一致。语言检测失败或返回 not_lang
	// 时不传 language，让火山接口自行判断，避免把 not_lang 当成有效语言。
	language := e.detectLanguage(ctx, text)
	var lastErr error
	for attempt := 0; attempt < volcengineRetryAttempts; attempt++ {
		audio, err := e.synthesizeOnce(ctx, text, voice, language)
		if err == nil {
			return audio, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return Audio{}, ctx.Err()
		}
		if attempt+1 < volcengineRetryAttempts && e.retryDelay > 0 {
			timer := time.NewTimer(e.retryDelay * time.Duration(1<<attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				return Audio{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return Audio{}, fmt.Errorf("火山语音合成失败（已重试 %d 次）：%w", volcengineRetryAttempts, lastErr)
}

func (e *VolcengineEngine) detectLanguage(ctx context.Context, text string) string {
	if e == nil || e.client == nil || e.detectURL == "" {
		return ""
	}
	body, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: text})
	if err != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.detectURL, bytes.NewReader(body))
	if err != nil {
		return ""
	}
	setVolcengineHeaders(req)
	resp, err := e.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var payload struct {
		Language string `json:"language"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxVolcengineJSONBytes)).Decode(&payload); err != nil {
		return ""
	}
	language := strings.TrimSpace(payload.Language)
	if language == "" || strings.EqualFold(language, "not_lang") {
		return ""
	}
	return language
}

func (e *VolcengineEngine) synthesizeOnce(ctx context.Context, text, voice, language string) (Audio, error) {
	payload := struct {
		Text     string `json:"text"`
		Speaker  string `json:"speaker"`
		Language string `json:"language,omitempty"`
	}{Text: text, Speaker: voice, Language: language}
	body, err := json.Marshal(payload)
	if err != nil {
		return Audio{}, fmt.Errorf("encode 火山语音请求: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.synthesizeURL, bytes.NewReader(body))
	if err != nil {
		return Audio{}, fmt.Errorf("create 火山语音请求: %w", err)
	}
	setVolcengineHeaders(req)

	resp, err := e.client.Do(req)
	if err != nil {
		return Audio{}, fmt.Errorf("请求火山语音服务: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxVolcengineResponseBytes+1))
	if err != nil {
		return Audio{}, fmt.Errorf("读取火山语音响应: %w", err)
	}
	if len(responseBody) > maxVolcengineResponseBytes {
		return Audio{}, fmt.Errorf("火山语音响应超过 %d 字节", maxVolcengineResponseBytes)
	}
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(responseBody))
		if detail == "" {
			detail = resp.Status
		}
		return Audio{}, fmt.Errorf("火山语音 HTTP 请求失败（%s）：%s", resp.Status, detail)
	}

	var result struct {
		Audio *struct {
			Data string `json:"data"`
		} `json:"audio"`
		BaseResp struct {
			StatusCode    int    `json:"status_code"`
			StatusMessage string `json:"status_message"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return Audio{}, fmt.Errorf("解析火山语音响应: %w", err)
	}
	if result.BaseResp.StatusCode != 0 {
		detail := strings.TrimSpace(result.BaseResp.StatusMessage)
		if detail == "" {
			detail = "服务端未提供错误详情"
		}
		return Audio{}, fmt.Errorf("火山语音服务返回错误（code=%d）：%s", result.BaseResp.StatusCode, detail)
	}
	if result.Audio == nil || strings.TrimSpace(result.Audio.Data) == "" {
		return Audio{}, errors.New("火山语音服务未返回音频数据")
	}
	audioData, err := base64.StdEncoding.DecodeString(result.Audio.Data)
	if err != nil {
		return Audio{}, fmt.Errorf("解码火山语音 Base64 音频: %w", err)
	}
	if len(audioData) == 0 {
		return Audio{}, errors.New("火山语音服务返回了空音频")
	}
	return Audio{Data: audioData, Format: "audio/mpeg"}, nil
}

func setVolcengineHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,zh-CN;q=0.8,zh;q=0.7,zh-TW;q=0.6")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Origin", "chrome-extension://klgfhbiooeogdfodpopgppeadghjjemk")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Content-Type", "application/json")
}
