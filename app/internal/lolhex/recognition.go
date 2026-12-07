package lolhex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const (
	screenshotScanInterval = time.Second
	screenshotStablePoll   = 250 * time.Millisecond
	screenshotOCRTimeout   = 30 * time.Second
)

type SharedOCRRecognizer interface {
	Recognize(context.Context, string) (ocr.Result, error)
}

type ScreenshotEventSource interface {
	Events() <-chan string
}

type screenshotRetryState struct {
	nextAttempt time.Time
	modifiedAt  time.Time
	size        int64
	attempts    int
}

type RecognitionPipeline struct {
	store         *HexCardStore
	ocr           SharedOCRRecognizer
	screenshotDir string
	candidates    func() []AugmentCandidate
	logger        logging.Logger
	scanInterval  time.Duration

	mu                 sync.Mutex
	generation         uint64
	clearedAt          time.Time
	ignoredScreenshots map[string]struct{}
}

func NewRecognitionPipeline(store *HexCardStore, recognizer SharedOCRRecognizer, screenshotDir string, candidates func() []AugmentCandidate, logger logging.Logger) (*RecognitionPipeline, error) {
	if store == nil || recognizer == nil || strings.TrimSpace(screenshotDir) == "" {
		return nil, errors.New("LOL Hex recognition pipeline requires card store, shared OCR and screenshot directory")
	}
	if candidates == nil {
		candidates = func() []AugmentCandidate { return nil }
	}
	if logger == nil {
		logger = logging.NewModuleLogger(nil, "lolhex")
	}
	return &RecognitionPipeline{
		store: store, ocr: recognizer, screenshotDir: screenshotDir,
		candidates: candidates, logger: logger, scanInterval: screenshotScanInterval,
		ignoredScreenshots: make(map[string]struct{}),
	}, nil
}

// Run consumes shared selector notifications and also scans the directory so
// a dropped event or a process restart cannot permanently lose a screenshot.
func (p *RecognitionPipeline) SetScanInterval(interval time.Duration) {
	if p == nil {
		return
	}
	if interval < 200*time.Millisecond || interval > time.Minute {
		interval = screenshotScanInterval
	}
	p.scanInterval = interval
}

func (p *RecognitionPipeline) Run(ctx context.Context, source ScreenshotEventSource) error {
	if p == nil || ctx == nil {
		return errors.New("LOL Hex recognition pipeline context is unavailable")
	}
	ticker := time.NewTicker(p.scanInterval)
	defer ticker.Stop()
	pending := make(map[string]screenshotRetryState)
	var events <-chan string
	if source != nil {
		events = source.Events()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case path, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if p.validScreenshotPath(path) && !p.shouldIgnoreScreenshot(path) {
				if _, exists := pending[path]; !exists {
					pending[path] = screenshotRetryState{}
					p.logger.Info(fmt.Sprintf("[LOL Hex] 收到 F1 截图事件：%s", path))
				}
			} else {
				p.logger.Info(fmt.Sprintf("[LOL Hex] 忽略无效或已清理的 F1 截图事件：%s（截图目录：%s）", path, p.screenshotDir))
			}
		case <-ticker.C:
			paths, err := p.scanScreenshots()
			if err != nil {
				p.logger.Polling().Warn("扫描截图目录失败", "error", err)
			} else {
				for _, path := range paths {
					if _, exists := pending[path]; !exists {
						pending[path] = screenshotRetryState{}
					}
				}
			}
			ordered := make([]string, 0, len(pending))
			modified := make(map[string]time.Time, len(pending))
			for path := range pending {
				if !p.validScreenshotPath(path) {
					delete(pending, path)
					continue
				}
				info, statErr := os.Stat(path)
				if errors.Is(statErr, os.ErrNotExist) {
					delete(pending, path)
					continue
				}
				if statErr != nil {
					continue
				}
				retry := pending[path]
				if !retry.modifiedAt.IsZero() && (!retry.modifiedAt.Equal(info.ModTime()) || retry.size != info.Size()) {
					retry.attempts = 0
					retry.nextAttempt = time.Time{}
				}
				retry.modifiedAt = info.ModTime()
				retry.size = info.Size()
				pending[path] = retry
				ordered = append(ordered, path)
				modified[path] = info.ModTime()
			}
			sort.Slice(ordered, func(i, j int) bool {
				left, right := modified[ordered[i]], modified[ordered[j]]
				if left.Equal(right) {
					return ordered[i] < ordered[j]
				}
				return left.Before(right)
			})
			for _, path := range ordered {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				retry := pending[path]
				if time.Now().Before(retry.nextAttempt) {
					continue
				}
				done, processErr := p.Process(ctx, path)
				if done {
					delete(pending, path)
					continue
				}
				retry.attempts++
				retry.nextAttempt = time.Now().Add(screenshotRetryDelay(retry.attempts))
				pending[path] = retry
				if processErr != nil {
					p.logger.Polling().Info("截图处理失败，等待后重试", "retry_after", retry.nextAttempt.Sub(time.Now()).Round(time.Millisecond), "screenshot", filepath.Base(path), "error", processErr)
				}
			}
		}
	}
}

func screenshotRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 5 {
		attempt = 5
	}
	return time.Second * time.Duration(1<<(attempt-1))
}

func (p *RecognitionPipeline) Process(ctx context.Context, path string) (bool, error) {
	if p == nil || ctx == nil || !p.validScreenshotPath(path) {
		return false, errors.New("LOL Hex screenshot path is invalid")
	}
	path, _ = filepath.Abs(path)
	if p.shouldIgnoreScreenshot(path) {
		return true, nil
	}
	p.mu.Lock()
	generation := p.generation
	p.mu.Unlock()
	if err := waitForStableScreenshot(ctx, path); err != nil {
		return false, err
	}
	p.mu.Lock()
	stale := generation != p.generation
	p.mu.Unlock()
	if stale || p.shouldIgnoreScreenshot(path) {
		return true, nil
	}
	state, err := p.store.Snapshot()
	if err != nil {
		return false, err
	}
	filename := filepath.Base(path)
	for _, card := range state.Cards {
		if card.Filename == filename {
			return true, nil
		}
	}

	ocrCtx, cancel := context.WithTimeout(ctx, screenshotOCRTimeout)
	result, recognizeErr := p.ocr.Recognize(ocrCtx, path)
	cancel()
	if recognizeErr != nil {
		return false, fmt.Errorf("shared OCR request failed: %w", recognizeErr)
	}
	if ocrError := strings.TrimSpace(result.Error); ocrError != "" {
		return false, fmt.Errorf("shared OCR returned an error: %s", ocrError)
	}
	match := MatchAugment(result.Text, p.candidates())
	reason := match.Reason
	if strings.TrimSpace(result.Text) == "" {
		reason = "OCR 未识别到名称"
	}
	card := HexCard{
		Filename: filename, OCRText: result.Text, Name: match.Name,
		AugmentID: match.AugmentID, Reason: reason, Level: match.Level,
		IsMutated: match.IsMutated,
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if generation != p.generation {
		return false, errors.New("screenshot result discarded because the match was cleared")
	}
	if _, err := os.Stat(path); err != nil {
		return false, fmt.Errorf("screenshot disappeared before card commit: %w", err)
	}
	if _, err := p.store.Append(card); err != nil {
		return false, err
	}
	p.logger.Info(fmt.Sprintf("[LOL Hex] 截图识别完成：%s | OCR=%s | 匹配=%s | 原因=%s", filename, result.Text, match.Name, reason))
	return true, nil
}

func (p *RecognitionPipeline) Delete(key string) (HexCardState, error) {
	if p == nil {
		return HexCardState{}, errors.New("LOL Hex recognition pipeline unavailable")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.store.Delete(key)
}

func (p *RecognitionPipeline) Clear() (HexCardState, error) {
	if p == nil {
		return HexCardState{}, errors.New("LOL Hex recognition pipeline unavailable")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	if p.ignoredScreenshots == nil {
		p.ignoredScreenshots = make(map[string]struct{})
	}
	before, _ := p.scanScreenshotPaths()
	for _, path := range before {
		p.ignoredScreenshots[path] = struct{}{}
	}
	state, clearErr := p.store.Clear()
	// Capture any file created while Clear was deleting the previous batch.
	after, scanErr := p.scanScreenshotPaths()
	for _, path := range after {
		p.ignoredScreenshots[path] = struct{}{}
	}
	if len(after) > 0 && clearErr == nil {
		clearErr = fmt.Errorf("%d screenshot files appeared during cleanup; retrying cleanup", len(after))
	}
	p.clearedAt = time.Now()
	for path := range p.ignoredScreenshots {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			delete(p.ignoredScreenshots, path)
		}
	}
	return state, errors.Join(clearErr, scanErr)
}

func (p *RecognitionPipeline) shouldIgnoreScreenshot(path string) bool {
	if p == nil || strings.TrimSpace(path) == "" {
		return true
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return true
	}
	p.mu.Lock()
	if _, ignored := p.ignoredScreenshots[absolute]; ignored {
		if _, statErr := os.Stat(absolute); errors.Is(statErr, os.ErrNotExist) {
			delete(p.ignoredScreenshots, absolute)
		} else {
			p.mu.Unlock()
			return true
		}
	}
	clearedAt := p.clearedAt
	p.mu.Unlock()
	if clearedAt.IsZero() {
		return false
	}
	info, err := os.Stat(absolute)
	return err == nil && !info.ModTime().After(clearedAt)
}

func (p *RecognitionPipeline) validScreenshotPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	root, err := filepath.Abs(p.screenshotDir)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}
	name := filepath.Base(absolute)
	if !strings.HasPrefix(name, "GameShot_") || !strings.EqualFold(filepath.Ext(name), ".png") {
		return false
	}
	info, err := os.Lstat(absolute)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}

func (p *RecognitionPipeline) scanScreenshots() ([]string, error) {
	paths, err := p.scanScreenshotPaths()
	if err != nil {
		return nil, err
	}
	filtered := paths[:0]
	for _, path := range paths {
		if !p.shouldIgnoreScreenshot(path) {
			filtered = append(filtered, path)
		}
	}
	return filtered, nil
}

func (p *RecognitionPipeline) scanScreenshotPaths() ([]string, error) {
	entries, err := os.ReadDir(p.screenshotDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.HasPrefix(entry.Name(), "GameShot_") || !strings.EqualFold(filepath.Ext(entry.Name()), ".png") {
			continue
		}
		absolute, absErr := filepath.Abs(filepath.Join(p.screenshotDir, entry.Name()))
		if absErr == nil {
			paths = append(paths, absolute)
		}
	}
	return paths, nil
}

func waitForStableScreenshot(ctx context.Context, path string) error {
	var previousSize int64 = -1
	stable := 0
	for attempt := 0; attempt < 20; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("screenshot is not ready: %w", err)
		}
		if info.Size() > 0 && info.Size() == previousSize {
			stable++
			if stable >= 2 {
				return nil
			}
		} else {
			stable = 0
		}
		previousSize = info.Size()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(screenshotStablePoll):
		}
	}
	return errors.New("screenshot file did not become stable within 5 seconds")
}
