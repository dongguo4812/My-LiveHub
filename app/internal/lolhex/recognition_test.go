package lolhex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
)

type fakeSharedOCR struct {
	result ocr.Result
	err error
	started chan struct{}
	release chan struct{}
}

func (f *fakeSharedOCR) Recognize(ctx context.Context, imagePath string) (ocr.Result, error) {
	if f.started != nil {
		close(f.started)
		select {
		case <-ctx.Done():
			return ocr.Result{}, ctx.Err()
		case <-f.release:
		}
	}
	return f.result, f.err
}

func newRecognitionTestPipeline(t *testing.T, recognizer SharedOCRRecognizer) (*RecognitionPipeline, string) {
	t.Helper()
	root := t.TempDir()
	screenshotDir := filepath.Join(root, "screenshots")
	if err := os.MkdirAll(screenshotDir, 0755); err != nil {
		t.Fatal(err)
	}
	store, err := NewHexCardStore(filepath.Join(root, "cache", "lolhex", "state.json"), screenshotDir)
	if err != nil {
		t.Fatal(err)
	}
	pipeline, err := NewRecognitionPipeline(store, recognizer, screenshotDir, func() []AugmentCandidate {
		return []AugmentCandidate{{ID: "a1", Name: "火焰飞弹", Level: "kGold"}}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pipeline, screenshotDir
}

func TestRecognitionPipelineUsesSharedOCRAndPersistsMutatedCard(t *testing.T) {
	recognizer := &fakeSharedOCR{result: ocr.Result{Text: "已质变：火焰飞弹"}}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	path := filepath.Join(screenshotDir, "GameShot_one.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	done, err := pipeline.Process(context.Background(), path)
	if err != nil || !done {
		t.Fatalf("Process() = (%v, %v)", done, err)
	}
	state, err := pipeline.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 1 {
		t.Fatalf("card count = %d, want 1", len(state.Cards))
	}
	card := state.Cards[0]
	if !card.IsMutated || card.Name != "火焰飞弹" || card.AugmentID != "a1" || card.Level != "kGold" || card.OCRText != "已质变：火焰飞弹" {
		t.Fatalf("mutated card fields were not preserved: %+v", card)
	}
}

func TestRecognitionPipelineRetriesOCRResultError(t *testing.T) {
	recognizer := &fakeSharedOCR{result: ocr.Result{Error: "worker unavailable"}}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	path := filepath.Join(screenshotDir, "GameShot_result_error.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	done, err := pipeline.Process(context.Background(), path)
	if done || err == nil {
		t.Fatalf("OCR result error should be retryable: done=%v err=%v", done, err)
	}
	state, stateErr := pipeline.store.Snapshot()
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("OCR result error unexpectedly persisted a card: %#v", state.Cards)
	}
}

func TestRecognitionPipelineRetriesSharedOCRRequestFailure(t *testing.T) {
	recognizer := &fakeSharedOCR{err: errors.New("shared OCR offline")}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	path := filepath.Join(screenshotDir, "GameShot_retry.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	done, err := pipeline.Process(context.Background(), path)
	if done || err == nil {
		t.Fatalf("OCR request failure should be retryable: done=%v err=%v", done, err)
	}
	state, stateErr := pipeline.store.Snapshot()
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("failed OCR request unexpectedly persisted a card: %#v", state.Cards)
	}
}

func TestRecognitionPipelineDropsOCRResultAfterClear(t *testing.T) {
	recognizer := &fakeSharedOCR{
		result: ocr.Result{Text: "火焰飞弹"},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	path := filepath.Join(screenshotDir, "GameShot_old.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := pipeline.Process(context.Background(), path)
		result <- err
	}()
	select {
	case <-recognizer.started:
	case <-time.After(3 * time.Second):
		t.Fatal("OCR request did not start")
	}
	if _, err := pipeline.Clear(); err != nil {
		t.Fatal(err)
	}
	close(recognizer.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("stale OCR result should be discarded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("screenshot processing did not finish")
	}
	state, err := pipeline.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("stale card was persisted after clear: %#v", state.Cards)
	}
}


func TestRecognitionPipelineDeleteDoesNotDiscardOtherPendingScreenshot(t *testing.T) {
	recognizer := &fakeSharedOCR{
		result: ocr.Result{Text: "火焰飞弹"},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	if _, err := pipeline.store.Append(HexCard{Key: "existing", Filename: "GameShot_existing.png"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(screenshotDir, "GameShot_pending.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := pipeline.Process(context.Background(), path)
		result <- err
	}()
	select {
	case <-recognizer.started:
	case <-time.After(3 * time.Second):
		t.Fatal("OCR request did not start")
	}
	if _, err := pipeline.Delete("existing"); err != nil {
		t.Fatal(err)
	}
	close(recognizer.release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("deleting an unrelated card discarded pending OCR: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("screenshot processing did not finish")
	}
	state, err := pipeline.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 1 || state.Cards[0].Filename != "GameShot_pending.png" {
		t.Fatalf("pending screenshot was not preserved: %#v", state.Cards)
	}
}


func TestRecognitionPipelineIgnoresOldScreenshotThatSurvivesClear(t *testing.T) {
	recognizer := &fakeSharedOCR{started: make(chan struct{}), release: make(chan struct{})}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	path := filepath.Join(screenshotDir, "GameShot_stale.png")
	if err := os.WriteFile(path, []byte("old capture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.Clear(); err != nil {
		t.Fatal(err)
	}
	// Simulate a file that could not be removed during cleanup and is still
	// present when the directory watcher retries it.
	if err := os.WriteFile(path, []byte("old capture"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	done, err := pipeline.Process(context.Background(), path)
	if err != nil || !done {
		t.Fatalf("stale screenshot should be ignored: done=%v err=%v", done, err)
	}
	select {
	case <-recognizer.started:
		t.Fatal("stale screenshot was sent to OCR after cleanup")
	default:
	}
	state, err := pipeline.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("stale screenshot was persisted after cleanup: %#v", state.Cards)
	}
}


func TestScreenshotRetryDelayUsesBoundedExponentialBackoff(t *testing.T) {
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 16 * time.Second}
	for attempt, expected := range want {
		if got := screenshotRetryDelay(attempt + 1); got != expected {
			t.Fatalf("retry delay for attempt %d = %s, want %s", attempt, got, expected)
		}
	}
}

type channelScreenshotEventSource struct {
	events chan string
}

func (s channelScreenshotEventSource) Events() <-chan string { return s.events }

type countingRecognitionOCR struct {
	calls int
}

func (f *countingRecognitionOCR) Recognize(context.Context, string) (ocr.Result, error) {
	f.calls++
	return ocr.Result{Text: "火焰飞弹"}, nil
}

func TestRecognitionPipelineRunConsumesScreenshotEventAndPersistsOneCard(t *testing.T) {
	recognizer := &countingRecognitionOCR{}
	pipeline, screenshotDir := newRecognitionTestPipeline(t, recognizer)
	pipeline.SetScanInterval(200 * time.Millisecond)
	source := channelScreenshotEventSource{events: make(chan string, 2)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- pipeline.Run(ctx, source) }()

	path := filepath.Join(screenshotDir, "GameShot_e2e.png")
	if err := os.WriteFile(path, []byte("complete png"), 0600); err != nil {
		t.Fatal(err)
	}
	source.events <- path
	source.events <- path

	deadline := time.Now().Add(5 * time.Second)
	var state HexCardState
	var err error
	for time.Now().Before(deadline) {
		state, err = pipeline.store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Cards) == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(state.Cards) != 1 || state.Cards[0].Name != "火焰飞弹" {
		t.Fatalf("pipeline did not persist the event screenshot: %#v", state.Cards)
	}

	// Allow the duplicate event and directory scan to pass through the pipeline.
	time.Sleep(350 * time.Millisecond)
	cancel()
	select {
	case runErr := <-runDone:
		if !errors.Is(runErr, context.Canceled) {
			t.Fatalf("pipeline shutdown error = %v, want context.Canceled", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("recognition pipeline did not stop after cancellation")
	}
	if recognizer.calls != 1 {
		t.Fatalf("duplicate screenshot was OCR-processed %d times, want once", recognizer.calls)
	}
	state, err = pipeline.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 1 {
		t.Fatalf("duplicate screenshot created multiple cards: %#v", state.Cards)
	}
}
