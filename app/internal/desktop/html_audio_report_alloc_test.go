package desktop

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
	"github.com/wailsapp/wails/v3/pkg/application"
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


// TestWailsBindingDispatcherAllocations exercises Wails v3.1's real bound
// method decoder/reflection call, plus the JSON argument/result marshaling and
// request-map lifecycle used by MessageProcessor.processCallMethod. It does
// not exercise the WebView2 transport itself.
func TestWailsBindingDispatcherAllocations(t *testing.T) {
	if application.Get() == nil {
		application.New(application.Options{})
	}
	service := newHTMLAudioReportBenchmarkService()
	bindings := application.NewBindings(nil, nil)
	if err := bindings.Add(application.NewService(service)); err != nil {
		t.Fatal(err)
	}
	serviceType := reflect.TypeOf(service).Elem()
	methodName := serviceType.PkgPath() + "." + serviceType.Name() + ".ReportHTMLAudioEvent"
	method := bindings.Get(&application.CallOptions{MethodName: methodName})
	if method == nil {
		t.Fatalf("Wails binding method not registered: %s", methodName)
	}

	args := []json.RawMessage{
		json.RawMessage("1"),
		json.RawMessage(`"timeupdate"`),
		json.RawMessage("12345"),
		json.RawMessage("240000"),
		json.RawMessage(`""`),
	}
	ctx := context.Background()
	directService := newHTMLAudioReportBenchmarkService()
	directAllocs := testing.AllocsPerRun(10_000, func() {
		htmlAudioReportErr = directService.ReportHTMLAudioEvent(1, "timeupdate", 12_345, 240_000, "")
	})
	if htmlAudioReportErr != nil {
		t.Fatal(htmlAudioReportErr)
	}

	runningCalls := make(map[string]context.CancelFunc)
	windowCalls := make(map[uint]map[string]bool)
	const callID = "renderer-memory-diagnostic"
	const windowID uint = 1
	dispatchAllocs := testing.AllocsPerRun(10_000, func() {
		callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		runningCalls[callID] = cancel
		if windowCalls[windowID] == nil {
			windowCalls[windowID] = make(map[string]bool)
		}
		windowCalls[windowID][callID] = true

		jsonArgs, _ := json.Marshal(args)
		result, err := method.Call(callCtx, args)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		jsonResult, _ := json.Marshal(result)
		_ = string(jsonArgs)
		_ = string(jsonResult)

		delete(runningCalls, callID)
		delete(windowCalls[windowID], callID)
		if len(windowCalls[windowID]) == 0 {
			delete(windowCalls, windowID)
		}
		cancel()
	})
	if len(runningCalls) != 0 || len(windowCalls) != 0 {
		t.Fatalf("Wails request lifecycle retained calls: running=%d windows=%d", len(runningCalls), len(windowCalls))
	}
	if dispatchAllocs <= directAllocs {
		t.Fatalf("Wails dispatcher did not show expected transient allocations: direct=%.2f dispatcher=%.2f allocs/op", directAllocs, dispatchAllocs)
	}
	t.Logf("Wails bound-method dispatcher: %.2f allocs/op; direct Go method: %.2f allocs/op", dispatchAllocs, directAllocs)
}
