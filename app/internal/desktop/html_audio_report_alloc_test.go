package desktop

import (
	"encoding/json"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

type htmlAudioTimeupdatePayload struct {
	SessionID  uint64 `json:"session_id"`
	Event      string `json:"event"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Message    string `json:"message"`
}

var htmlAudioReportErr error

func newHTMLAudioReportBenchmarkService() *MusicService {
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.sessionID = 1
	engine.snapshot = music.PlaybackSnapshot{State: music.PlaybackPlaying, DurationMS: 240_000}
	return &MusicService{engine: engine}
}

// TestHTMLAudioReportAllocations measures allocations in the Go report path
// and in a JSON encode/decode proxy for binding serialization. The latter is
// not a substitute for measuring Wails' private IPC implementation.
func TestHTMLAudioReportAllocations(t *testing.T) {
	directService := newHTMLAudioReportBenchmarkService()
	directAllocs := testing.AllocsPerRun(10_000, func() {
		htmlAudioReportErr = directService.ReportHTMLAudioEvent(1, "timeupdate", 12_345, 240_000, "")
	})
	if htmlAudioReportErr != nil {
		t.Fatal(htmlAudioReportErr)
	}

	serializedService := newHTMLAudioReportBenchmarkService()
	payload := htmlAudioTimeupdatePayload{SessionID: 1, Event: "timeupdate", DurationMS: 240_000}
	serializedAllocs := testing.AllocsPerRun(10_000, func() {
		payload.PositionMS += 100
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var decoded htmlAudioTimeupdatePayload
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		htmlAudioReportErr = serializedService.ReportHTMLAudioEvent(
			decoded.SessionID, decoded.Event, decoded.PositionMS, decoded.DurationMS, decoded.Message,
		)
	})
	if htmlAudioReportErr != nil {
		t.Fatal(htmlAudioReportErr)
	}

	if directAllocs != 0 {
		t.Fatalf("direct ReportHTMLAudioEvent unexpectedly allocates: %.2f allocs/op", directAllocs)
	}
	if serializedAllocs <= directAllocs {
		t.Fatalf("JSON encode/decode proxy did not show additional allocations: direct=%.2f serialized=%.2f allocs/op", directAllocs, serializedAllocs)
	}
	t.Logf("HTMLAudio ReportHTMLAudioEvent direct: %.2f allocs/op", directAllocs)
	t.Logf("HTMLAudio JSON encode/decode + Report proxy: %.2f allocs/op", serializedAllocs)
}
