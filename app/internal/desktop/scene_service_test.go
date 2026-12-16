package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/tft"
	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

type testSceneMusicProvider struct {
	snapshot music.PlaybackSnapshot
	queue music.QueueSnapshot
	lyrics string
	config config.MusicConfig
}

func (p testSceneMusicProvider) GetPlaybackStatus() (music.PlaybackSnapshot, error) {
	return p.snapshot, nil
}
func (p testSceneMusicProvider) GetQueue() music.QueueSnapshot { return p.queue }
func (p testSceneMusicProvider) GetConfig() config.MusicConfig { return p.config }
func (p testSceneMusicProvider) GetLyrics(track music.Track) (string, error) {
	return p.lyrics, nil
}

func TestSceneMusicHandlers(t *testing.T) {
	provider := testSceneMusicProvider{
		snapshot: music.PlaybackSnapshot{
			State: music.PlaybackPlaying,
			Track: &music.Track{ID: "track-1", SourceID: "netease", Title: "测试歌曲", Artist: "测试歌手", CoverURL: "https://example.com/cover.jpg"},
			PositionMS: 12000, DurationMS: 180000,
		},
		queue: music.QueueSnapshot{Items: []music.QueueItem{{ID: "request-1", Track: music.Track{ID: "track-2", SourceID: "netease", Title: "下一首"}, RequestedBy: "观众甲"}}},
		lyrics: "[00:12.00]测试歌词",
		config: config.MusicConfig{Enabled: true, CommandEnabled: true, CommandPrefix: "点歌", SkipCommandEnabled: true, SkipCommand: "切歌", RequireFanMedal: true, FanMedalLevel: 5},
	}
	service := &SceneService{music: provider}

	statusRequest := httptest.NewRequest(http.MethodGet, "/api/music", nil)
	statusResponse := httptest.NewRecorder()
	service.handleMusic(statusResponse, statusRequest)
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("music status returned %d: %s", statusResponse.Code, statusResponse.Body.String())
	}
	var snapshot music.PlaybackSnapshot
	if err := json.Unmarshal(statusResponse.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode music status: %v", err)
	}
	if snapshot.Track == nil || snapshot.Track.Title != "测试歌曲" || snapshot.PositionMS != 12000 {
		t.Fatalf("unexpected music snapshot: %#v", snapshot)
	}

	queueRequest := httptest.NewRequest(http.MethodGet, "/api/music/queue", nil)
	queueResponse := httptest.NewRecorder()
	service.handleMusicQueue(queueResponse, queueRequest)
	if queueResponse.Code != http.StatusOK {
		t.Fatalf("music queue returned %d: %s", queueResponse.Code, queueResponse.Body.String())
	}
	var queue music.QueueSnapshot
	if err := json.Unmarshal(queueResponse.Body.Bytes(), &queue); err != nil {
		t.Fatalf("decode music queue: %v", err)
	}
	if len(queue.Items) != 1 || queue.Items[0].Track.Title != "下一首" || queue.Items[0].RequestedBy != "观众甲" {
		t.Fatalf("unexpected music queue: %#v", queue)
	}

	configRequest := httptest.NewRequest(http.MethodGet, "/api/music/config", nil)
	configResponse := httptest.NewRecorder()
	service.handleMusicConfig(configResponse, configRequest)
	if configResponse.Code != http.StatusOK {
		t.Fatalf("music config returned %d: %s", configResponse.Code, configResponse.Body.String())
	}
	var displayConfig map[string]any
	if err := json.Unmarshal(configResponse.Body.Bytes(), &displayConfig); err != nil {
		t.Fatalf("decode music config: %v", err)
	}
	if displayConfig["command_prefix"] != "点歌" || displayConfig["skip_command"] != "切歌" || displayConfig["fan_medal_level"] != float64(5) {
		t.Fatalf("unexpected music display config: %#v", displayConfig)
	}

	lyricsRequest := httptest.NewRequest(http.MethodPost, "/api/music/lyrics", strings.NewReader(`{"id":"track-1","source_id":"netease","title":"测试歌曲"}`))
	lyricsResponse := httptest.NewRecorder()
	service.handleMusicLyrics(lyricsResponse, lyricsRequest)
	if lyricsResponse.Code != http.StatusOK {
		t.Fatalf("music lyrics returned %d: %s", lyricsResponse.Code, lyricsResponse.Body.String())
	}
	var lyrics map[string]string
	if err := json.Unmarshal(lyricsResponse.Body.Bytes(), &lyrics); err != nil {
		t.Fatalf("decode music lyrics: %v", err)
	}
	if lyrics["lyrics"] != provider.lyrics {
		t.Fatalf("unexpected lyrics: %#v", lyrics)
	}
}


func TestValidateLayoutConfigSupportsTFTDisplayLayers(t *testing.T) {
	for _, layerType := range []string{"tft_bar", "tft_augment_display"} {
		t.Run(layerType, func(t *testing.T) {
			layer := LayoutLayer{
				ID: "tft", Type: layerType, Name: "TFT display",
				Width: 1000, Height: 420, Visible: true, Opacity: 1, ContentScale: 125,
			}
			value := LayoutConfig{Scenes: []LayoutScene{{
				ID: "main", Name: "Main", Width: 1920, Height: 1080,
				Layers: []LayoutLayer{layer},
			}}}
			if err := validateLayoutConfig(value); err != nil {
				t.Fatalf("valid TFT display layer rejected: %v", err)
			}
			data, err := json.Marshal(value)
			if err != nil { t.Fatalf("marshal TFT layer: %v", err) }
			var decoded LayoutConfig
			if err := json.Unmarshal(data, &decoded); err != nil { t.Fatalf("unmarshal TFT layer: %v", err) }
			if decoded.Scenes[0].Layers[0].Type != layerType || decoded.Scenes[0].Layers[0].ContentScale != 125 {
				t.Fatalf("TFT layer settings were not preserved: %#v", decoded.Scenes[0].Layers[0])
			}
		})
	}
}

func TestValidateLayoutConfigSupportsLOLHexDisplayLayers(t *testing.T) {
	for _, layerType := range []string{"lol_hex_display", "lol_hex_bar"} {
		t.Run(layerType, func(t *testing.T) {
			layer := LayoutLayer{
				ID: "hex", Type: layerType, Name: "Hex layer",
				Width: 520, Height: 420, Visible: true, Opacity: 1,
				URL: "http://127.0.0.1:8767/" + map[string]string{
					"lol_hex_display": "display",
					"lol_hex_bar": "bar",
				}[layerType],
				ContentScale: 125,
			}
			value := LayoutConfig{Scenes: []LayoutScene{{
				ID: "main", Name: "Main", Width: 1920, Height: 1080,
				Layers: []LayoutLayer{layer},
			}}}
			if err := validateLayoutConfig(value); err != nil {
				t.Fatalf("valid Hex layer rejected: %v", err)
			}
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatalf("marshal Hex layer: %v", err)
			}
			var decoded LayoutConfig
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatalf("unmarshal Hex layer: %v", err)
			}
			got := decoded.Scenes[0].Layers[0]
			if got.Type != layerType || got.URL != layer.URL || got.ContentScale != 125 {
				t.Fatalf("Hex layer settings were not preserved: %#v", got)
			}
		})
	}
}

func TestValidateLayoutConfig(t *testing.T) {
	valid := LayoutConfig{Scenes: []LayoutScene{{
		ID: "main", Name: "主场景", Width: 1920, Height: 1080, Background: "transparent",
		Layers: []LayoutLayer{
			{ID: "title", Type: "text", Name: "标题", Width: 400, Height: 80, Visible: true, Opacity: 1},
			{ID: "music", Type: "music", Name: "音乐展示", Width: 620, Height: 190, Visible: true, Opacity: 1},
		},
	}}}
	if err := validateLayoutConfig(valid); err != nil {
		t.Fatalf("valid layout rejected: %v", err)
	}
}

func TestLayoutLayerEmoticonSettingsJSON(t *testing.T) {
	layer := LayoutLayer{
		ID: "emoticon", Type: "emoticon", Name: "互动表情",
		EmoticonSize: 72, EmoticonSpeed: 120, EmoticonDrift: 36, EmoticonMaxCount: 16,
	}
	data, err := json.Marshal(layer)
	if err != nil { t.Fatalf("marshal layout layer: %v", err) }
	var decoded LayoutLayer
	if err := json.Unmarshal(data, &decoded); err != nil { t.Fatalf("unmarshal layout layer: %v", err) }
	if decoded.EmoticonSize != 72 || decoded.EmoticonSpeed != 120 || decoded.EmoticonDrift != 36 || decoded.EmoticonMaxCount != 16 {
		t.Fatalf("emoticon settings were not persisted: %#v", decoded)
	}
	if err := validateLayoutConfig(LayoutConfig{Scenes: []LayoutScene{{
		ID: "main", Name: "主场景", Width: 1920, Height: 1080,
		Layers: []LayoutLayer{{ID: "emoticon", Type: "emoticon", Width: 520, Height: 420, Opacity: 1}},
	}}}); err != nil {
		t.Fatalf("valid emoticon layer rejected: %v", err)
	}
}

func TestLayoutLayerRequestNoticeSettingsJSON(t *testing.T) {
	layer := LayoutLayer{ID: "notice", Type: "request_notice", Name: "点播结果通知", RequestNoticeDisplayDuration: 7}
	data, err := json.Marshal(layer)
	if err != nil {
		t.Fatalf("marshal request notice layer: %v", err)
	}
	var decoded LayoutLayer
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal request notice layer: %v", err)
	}
	if decoded.RequestNoticeDisplayDuration != 7 {
		t.Fatalf("request notice display duration was not persisted: got %d", decoded.RequestNoticeDisplayDuration)
	}
	valid := LayoutConfig{Scenes: []LayoutScene{{
		ID: "main", Name: "主场景", Width: 1920, Height: 1080,
		Layers: []LayoutLayer{decoded},
	}}}
	if err := validateLayoutConfig(valid); err != nil {
		t.Fatalf("valid request notice layer rejected: %v", err)
	}
	valid.Scenes[0].Layers[0].RequestNoticeDisplayDuration = 121
	if err := validateLayoutConfig(valid); err == nil {
		t.Fatal("expected invalid request notice display duration to be rejected")
	}
}

func TestLayoutLayerQueueDisplayCountJSON(t *testing.T) {
	layer := LayoutLayer{ID: "queue", Type: "music_queue", Name: "点播队列", QueueDisplayCount: 8}
	data, err := json.Marshal(layer)
	if err != nil {
		t.Fatalf("marshal layout layer: %v", err)
	}
	var decoded LayoutLayer
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal layout layer: %v", err)
	}
	if decoded.QueueDisplayCount != 8 {
		t.Fatalf("queue display count was not persisted: got %d", decoded.QueueDisplayCount)
	}
}

func TestValidateLayoutConfigRejectsInvalidScenes(t *testing.T) {
	tests := []struct {
		name  string
		value LayoutConfig
	}{
		{name: "no scenes", value: LayoutConfig{}},
		{name: "duplicate scene IDs", value: LayoutConfig{Scenes: []LayoutScene{
			{ID: "same", Name: "场景一", Width: 1920, Height: 1080},
			{ID: "same", Name: "场景二", Width: 1920, Height: 1080},
		}}},
		{name: "unsupported layer", value: LayoutConfig{Scenes: []LayoutScene{{
			ID: "main", Name: "主场景", Width: 1920, Height: 1080,
			Layers: []LayoutLayer{{ID: "bad", Type: "video", Width: 100, Height: 100, Opacity: 1}},
		}}}},
		{name: "invalid opacity", value: LayoutConfig{Scenes: []LayoutScene{{
			ID: "main", Name: "主场景", Width: 1920, Height: 1080,
			Layers: []LayoutLayer{{ID: "bad", Type: "text", Width: 100, Height: 100, Opacity: 1.5}},
		}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateLayoutConfig(test.value); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}


func TestSceneLive2DDisplayFollowsModuleState(t *testing.T) {
	settings := config.DefaultLive2DConfig()
	settings.Enabled = true
	service := NewLive2DService(nil, settings, t.TempDir())
	scene := &SceneService{live2d: service}
	request := func() bool {
		recorder := httptest.NewRecorder()
		scene.handleLive2D(recorder, httptest.NewRequest(http.MethodGet, "/api/live2d", nil))
		if recorder.Code != http.StatusOK { t.Fatalf("Live2D scene status = %d: %s", recorder.Code, recorder.Body.String()) }
		if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" { t.Fatalf("Live2D status CORS header = %q, want *", got) }
		var payload map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil { t.Fatal(err) }
		enabled, ok := payload["enabled"].(bool)
		if !ok { t.Fatalf("Live2D enabled flag missing: %#v", payload) }
		return enabled
	}
	if request() { t.Fatal("scene should hide Live2D before module startup") }
	if err := service.Start(); err != nil { t.Fatal(err) }
	if !request() { t.Fatal("scene should display Live2D after module startup") }
	if err := service.Stop(); err != nil { t.Fatal(err) }
	if request() { t.Fatal("scene should hide Live2D after module stop") }
	if err := service.Start(); err != nil { t.Fatal(err) }
	if !request() { t.Fatal("scene should display Live2D after module restart") }
}


type testSceneTFTProvider struct {
	health tft.TFTHealthSnapshot
	cfg config.TFTConfig
	snapshot tft.TFTHistorySnapshot
	icon []byte
	mode string
}

func (p *testSceneTFTProvider) GetHealth() tft.TFTHealthSnapshot { return p.health }
func (p *testSceneTFTProvider) Config() config.TFTConfig { return p.cfg }
func (p *testSceneTFTProvider) GetHistorySnapshot(mode string) (tft.TFTHistorySnapshot, error) {
	p.mode = mode
	return p.snapshot, nil
}
func (p *testSceneTFTProvider) GetRankIcon(tier string) ([]byte, bool) { if tier != "gold" { return nil, false }; return p.icon, len(p.icon) > 0 }

func TestSceneTFTStatusHandler(t *testing.T) {
	provider := &testSceneTFTProvider{health: tft.TFTHealthSnapshot{Status: "stopped"}}
	service := &SceneService{tft: provider}
	request := func() bool {
		recorder := httptest.NewRecorder()
		service.handleTFTStatus(recorder, httptest.NewRequest(http.MethodGet, "/api/tft/status", nil))
		if recorder.Code != http.StatusOK { t.Fatalf("status returned %d: %s", recorder.Code, recorder.Body.String()) }
		var result map[string]bool
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil { t.Fatal(err) }
		return result["running"]
	}
	if request() { t.Fatal("stopped TFT module must not be displayed") }
	provider.health.Status = "ready"
	if !request() { t.Fatal("running TFT module must be displayed") }
}

func TestSceneTFTOverlayHandlers(t *testing.T) {
	matches := make([]tft.TFTMatchRecord, 20)
	baseMatchTime := time.Now().Add(-20 * time.Minute).UnixMilli()
	for i := range matches {
		matches[i] = tft.TFTMatchRecord{MatchID: fmt.Sprintf("match-%02d", i), Placement: i%8 + 1, GameStartMS: baseMatchTime + int64(i+1)*60_000}
	}
	provider := &testSceneTFTProvider{
		cfg: config.TFTConfig{RankedMode: config.TFTModeNormal, MaxGames: 7, BatchGapMin: 100000},
		snapshot: tft.TFTHistorySnapshot{
			Mode: config.TFTModeNormal, RankStatus: "ranked", Matches: matches,
			Ranked: tft.TFTRankedQueue{Tier: "GOLD", LeaguePoints: 42, Fields: []string{"leaguePoints"}},
			Batch: tft.TFTBatchSummary{AveragePlacement: 3.5, CurrentBatchCount: 2},
		},
		icon: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1},
	}
	service := &SceneService{tft: provider, baseURL: "http://127.0.0.1:18765"}

	url, err := service.GetTFTBrowserSourceURL()
	if err != nil || url != "http://127.0.0.1:18765/#/tft/overlay" {
		t.Fatalf("unexpected TFT browser source URL %q, err=%v", url, err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/tft/overlay", nil)
	response := httptest.NewRecorder()
	service.handleTFTOverlay(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("TFT overlay returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Mode string `json:"mode"`
		MaxGames int `json:"max_games"`
		History tft.TFTHistorySnapshot `json:"history"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode TFT overlay: %v", err)
	}
	if provider.mode != config.TFTModeNormal || payload.Mode != config.TFTModeNormal || payload.MaxGames != 15 {
		t.Fatalf("unexpected TFT overlay payload: %#v (requested mode %q)", payload, provider.mode)
	}
	if payload.History.Batch.CurrentBatchCount != 20 || len(payload.History.Batch.RecentMatches) != 15 || payload.History.Ranked.Tier != "GOLD" {
		t.Fatalf("unexpected TFT history in overlay: %#v", payload.History)
	}

	iconRequest := httptest.NewRequest(http.MethodGet, "/api/tft/rank-icon?tier=gold", nil)
	iconResponse := httptest.NewRecorder()
	service.handleTFTRankIcon(iconResponse, iconRequest)
	if iconResponse.Code != http.StatusOK || iconResponse.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("TFT rank icon returned %d, headers=%v", iconResponse.Code, iconResponse.Header())
	}
	invalidIconRequest := httptest.NewRequest(http.MethodGet, "/api/tft/rank-icon?tier=../../secret", nil)
	invalidIconResponse := httptest.NewRecorder()
	service.handleTFTRankIcon(invalidIconResponse, invalidIconRequest)
	if invalidIconResponse.Code != http.StatusNotFound {
		t.Fatalf("invalid TFT rank icon tier returned %d", invalidIconResponse.Code)
	}
}
