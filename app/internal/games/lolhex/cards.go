package lolhex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxHexCards = 100

var ErrHexCardNotFound = errors.New("找不到要删除的卡片记录")

type HexCard struct {
	Key       string `json:"key"`
	Filename  string `json:"filename"`
	OCRText   string `json:"ocr_text"`
	Name      string `json:"name"`
	AugmentID string `json:"augment_id"`
	Reason    string `json:"reason"`
	Level     string `json:"level"`
	CreatedAt string `json:"created_at"`
	IsMutated bool   `json:"is_mutated,omitempty"`
}

type HexCardState struct {
	Cards               []HexCard `json:"cards"`
	UpdatedAt           float64   `json:"updated_at"`
	DisplayOrderVersion int       `json:"display_order_version,omitempty"`
}

type HexCardStore struct {
	mu           sync.Mutex
	statePath    string
	screenshotDir string
	state        HexCardState
	loaded       bool
}

func NewHexCardStore(statePath, screenshotDir string) (*HexCardStore, error) {
	if strings.TrimSpace(statePath) == "" || strings.TrimSpace(screenshotDir) == "" {
		return nil, errors.New("LOL Hex state path and screenshot directory are required")
	}
	return &HexCardStore{statePath: statePath, screenshotDir: screenshotDir}, nil
}

func (s *HexCardStore) Load() (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return cloneHexCardState(s.state), nil
	}
	state := HexCardState{Cards: []HexCard{}}
	changed := false
	data, err := os.ReadFile(s.statePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return HexCardState{}, fmt.Errorf("read LOL Hex card state: %w", err)
	}
	if err == nil {
		if decodeErr := json.Unmarshal(data, &state); decodeErr != nil {
			backupPath := fmt.Sprintf("%s.corrupt-%d", s.statePath, time.Now().UnixNano())
			if backupErr := os.WriteFile(backupPath, data, 0600); backupErr != nil {
				return HexCardState{}, fmt.Errorf("decode LOL Hex card state: %w (preserve corrupt backup: %v)", decodeErr, backupErr)
			}
			state = HexCardState{Cards: []HexCard{}}
			changed = true
		}
	}
	if state.Cards == nil {
		state.Cards = []HexCard{}
		changed = true
	}
	if len(state.Cards) > maxHexCards {
		state.Cards = append([]HexCard(nil), state.Cards[len(state.Cards)-maxHexCards:]...)
		changed = true
	}
	if state.DisplayOrderVersion != 2 {
		for left, right := 0, len(state.Cards)-1; left < right; left, right = left+1, right-1 {
			state.Cards[left], state.Cards[right] = state.Cards[right], state.Cards[left]
		}
		state.DisplayOrderVersion = 2
		changed = true
	}
	if changed {
		state.UpdatedAt = float64(time.Now().UnixNano()) / 1e9
		if err := writeHexCardState(s.statePath, state); err != nil {
			return HexCardState{}, err
		}
	}
	s.state, s.loaded = state, true
	return cloneHexCardState(state), nil
}

func (s *HexCardStore) Snapshot() (HexCardState, error) {
	return s.Load()
}

func (s *HexCardStore) Append(card HexCard) (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	if strings.TrimSpace(card.Filename) == "" || filepath.Base(card.Filename) != card.Filename {
		return HexCardState{}, errors.New("LOL Hex screenshot filename is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoadedLocked(); err != nil {
		return HexCardState{}, err
	}
	for _, existing := range s.state.Cards {
		if existing.Filename == card.Filename {
			return cloneHexCardState(s.state), nil
		}
	}
	if card.Key == "" {
		card.Key = fmt.Sprintf("%s-%d", card.Filename, time.Now().UnixNano())
	}
	if card.CreatedAt == "" {
		card.CreatedAt = time.Now().Format("2006-01-02 15:04:05")
	}
	next := cloneHexCardState(s.state)
	next.Cards = append(next.Cards, card)
	if len(next.Cards) > maxHexCards {
		next.Cards = append([]HexCard(nil), next.Cards[len(next.Cards)-maxHexCards:]...)
	}
	return s.commitLocked(next)
}

func (s *HexCardStore) Delete(key string) (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoadedLocked(); err != nil {
		return HexCardState{}, err
	}
	index := -1
	for i, card := range s.state.Cards {
		if card.Key == key {
			index = i
			break
		}
	}
	if index < 0 {
		return cloneHexCardState(s.state), ErrHexCardNotFound
	}
	filename := s.state.Cards[index].Filename
	if filename != "" && filepath.Base(filename) != filename {
		return HexCardState{}, errors.New("LOL Hex card contains an unsafe screenshot filename")
	}
	screenshot := filepath.Join(s.screenshotDir, filename)
	tombstone := fmt.Sprintf("%s.%d.deleting", screenshot, time.Now().UnixNano())
	renamed := false
	if filename != "" {
		if err := os.Rename(screenshot, tombstone); err == nil {
			renamed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return HexCardState{}, fmt.Errorf("stage screenshot deletion: %w", err)
		}
	}
	next := cloneHexCardState(s.state)
	next.Cards = append(next.Cards[:index], next.Cards[index+1:]...)
	result, err := s.commitLocked(next)
	if err != nil {
		if renamed {
			_ = os.Rename(tombstone, screenshot)
		}
		return HexCardState{}, err
	}
	if renamed {
		if err := os.Remove(tombstone); err != nil {
			return result, fmt.Errorf("card deleted but screenshot cleanup failed: %w", err)
		}
	}
	return result, nil
}

func (s *HexCardStore) Move(key string, delta int) (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	if delta != -1 && delta != 1 {
		return HexCardState{}, errors.New("card move delta must be -1 or 1")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoadedLocked(); err != nil {
		return HexCardState{}, err
	}
	next := cloneHexCardState(s.state)
	for i := range next.Cards {
		if next.Cards[i].Key != key {
			continue
		}
		target := i + delta
		if target < 0 || target >= len(next.Cards) {
			return cloneHexCardState(s.state), nil
		}
		next.Cards[i], next.Cards[target] = next.Cards[target], next.Cards[i]
		return s.commitLocked(next)
	}
	return cloneHexCardState(s.state), nil
}

func (s *HexCardStore) UpdateLevels(assets map[string]HexAsset) (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoadedLocked(); err != nil {
		return HexCardState{}, err
	}
	next := cloneHexCardState(s.state)
	changed := false
	for i := range next.Cards {
		asset, ok := assets[next.Cards[i].AugmentID]
		if !ok {
			continue
		}
		if asset.Level != "kSilver" && asset.Level != "kGold" && asset.Level != "kPrismatic" {
			continue
		}
		if next.Cards[i].Level != asset.Level {
			next.Cards[i].Level = asset.Level
			changed = true
		}
	}
	if !changed {
		return cloneHexCardState(s.state), nil
	}
	return s.commitLocked(next)
}

func (s *HexCardStore) Clear() (HexCardState, error) {
	if s == nil {
		return HexCardState{}, errors.New("LOL Hex card store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoadedLocked(); err != nil {
		return HexCardState{}, err
	}
	next := cloneHexCardState(s.state)
	next.Cards = []HexCard{}
	result, err := s.commitLocked(next)
	if err != nil {
		return HexCardState{}, err
	}
	entries, err := os.ReadDir(s.screenshotDir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("read screenshot directory: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		managedPNG := strings.HasPrefix(name, "GameShot_") && strings.EqualFold(filepath.Ext(name), ".png")
		deletionTombstone := strings.HasPrefix(name, "GameShot_") &&
			strings.Contains(strings.ToLower(name), ".png.") &&
			strings.HasSuffix(strings.ToLower(name), ".deleting")
		if !managedPNG && !deletionTombstone {
			continue
		}
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(s.screenshotDir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, fmt.Errorf("remove screenshot %q: %w", name, err)
		}
	}
	return result, nil
}

func (s *HexCardStore) ensureLoadedLocked() error {
	if s.loaded {
		return nil
	}
	state := HexCardState{Cards: []HexCard{}}
	data, err := os.ReadFile(s.statePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read LOL Hex card state: %w", err)
	}
	if err == nil {
		if decodeErr := json.Unmarshal(data, &state); decodeErr != nil {
			backupPath := fmt.Sprintf("%s.corrupt-%d", s.statePath, time.Now().UnixNano())
			if backupErr := os.WriteFile(backupPath, data, 0600); backupErr != nil {
				return fmt.Errorf("decode LOL Hex card state: %w (preserve corrupt backup: %v)", decodeErr, backupErr)
			}
			state = HexCardState{Cards: []HexCard{}}
			changed = true
		}
	}
	changed := false
	if state.Cards == nil {
		state.Cards = []HexCard{}
		changed = true
	}
	if len(state.Cards) > maxHexCards {
		state.Cards = append([]HexCard(nil), state.Cards[len(state.Cards)-maxHexCards:]...)
		changed = true
	}
	if state.DisplayOrderVersion != 2 {
		for left, right := 0, len(state.Cards)-1; left < right; left, right = left+1, right-1 {
			state.Cards[left], state.Cards[right] = state.Cards[right], state.Cards[left]
		}
		state.DisplayOrderVersion = 2
		changed = true
	}
	if changed {
		state.UpdatedAt = float64(time.Now().UnixNano()) / 1e9
		if err := writeHexCardState(s.statePath, state); err != nil {
			return err
		}
	}
	s.state, s.loaded = state, true
	return nil
}

func (s *HexCardStore) commitLocked(next HexCardState) (HexCardState, error) {
	next.UpdatedAt = float64(time.Now().UnixNano()) / 1e9
	next.DisplayOrderVersion = 2
	if err := writeHexCardState(s.statePath, next); err != nil {
		return HexCardState{}, err
	}
	s.state = next
	return cloneHexCardState(next), nil
}

func writeHexCardState(path string, state HexCardState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create LOL Hex state directory: %w", err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode LOL Hex card state: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create LOL Hex state temp file: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write LOL Hex card state: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync LOL Hex card state: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close LOL Hex card state: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("replace LOL Hex card state: %w", err)
	}
	return nil
}

func cloneHexCardState(state HexCardState) HexCardState {
	state.Cards = append([]HexCard(nil), state.Cards...)
	if state.Cards == nil {
		state.Cards = []HexCard{}
	}
	return state
}
