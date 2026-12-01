package lolhex

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/ocr"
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

type RecognitionPipeline struct {
	store         *HexCardStore
	ocr           SharedOCRRecognizer
	screenshotDir string
	candidates    func() []AugmentCandidate
	logger        *log.Logger
	scanInterval  time.Duration

	mu         sync.Mutex
	generation uint64
}

func NewRecognitionPipeline(store *HexCardStore, recognizer SharedOCRRecognizer, screenshotDir string, candidates func() []AugmentCandidate, logger *log.Logger) (*RecognitionPipeline, error) {
	if store == nil || recognizer == nil || strings.TrimSpace(screenshotDir) == "" {
		return nil, errors.New("LOL Hex recognition pipeline requires card store, shared OCR and screenshot directory")
	}
	if candidates == nil {
		candidates = func() []AugmentCandidate { return nil }
	}
	if logger == nil {
		logger = log.Default()
	}
	return &RecognitionPipeline{store: store, ocr: recognizer, screenshotDir: screenshotDir, candidates: candidates, logger: logger, scanInterval: screenshotScanInterval}, nil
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
	pending := make(map[string]time.Time)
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
			if p.validScreenshotPath(path) {
				pending[path] = time.Time{}
			}
		case <-ticker.C:
			paths, err := p.scanScreenshots()
			if err != nil {
				p.logger.Printf("[LOL Hex] 扫描截图目录失败：%v", err)
			} else {
				for _, path := range paths {
					if _, exists := pending[path]; !exists {
						pending[path] = time.Time{}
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
				done, processErr := p.Process(ctx, path)
				if processErr != nil {
					p.logger.Printf("[LOL Hex] 截图处理失败，稍后重试 %s：%v", filepath.Base(path), processErr)
				}
				if done {
					delete(pending, path)
				}
			}
		}
	}
}

func (p *RecognitionPipeline) Process(ctx context.Context, path string) (bool, error) {
	if p == nil || ctx == nil || !p.validScreenshotPath(path) {
		return false, errors.New("LOL Hex screenshot path is invalid")
	}
	if err := waitForStableScreenshot(ctx, path); err != nil {
		return false, err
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
	p.mu.Lock()
	generation := p.generation
	p.mu.Unlock()

	ocrCtx, cancel := context.WithTimeout(ctx, screenshotOCRTimeout)
	result, recognizeErr := p.ocr.Recognize(ocrCtx, path)
	cancel()
	if recognizeErr != nil {
		return false, fmt.Errorf("shared OCR request failed: %w", recognizeErr)
	}
	match := MatchAugment(result.Text, p.candidates())
	reason := match.Reason
	if strings.TrimSpace(result.Error) != "" {
		reason = "OCR: " + strings.TrimSpace(result.Error)
	} else if strings.TrimSpace(result.Text) == "" {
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
	p.logger.Printf("[LOL Hex] 截图识别完成：%s | OCR=%s | 匹配=%s | 原因=%s", filename, result.Text, match.Name, reason)
	return true, nil
}

func (p *RecognitionPipeline) Delete(key string) (HexCardState, error) {
	if p == nil {
		return HexCardState{}, errors.New("LOL Hex recognition pipeline unavailable")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	return p.store.Delete(key)
}

func (p *RecognitionPipeline) Clear() (HexCardState, error) {
	if p == nil {
		return HexCardState{}, errors.New("LOL Hex recognition pipeline unavailable")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	return p.store.Clear()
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
		paths = append(paths, filepath.Join(p.screenshotDir, entry.Name()))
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
