package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

// resolveAndStartLXTrack resolves a provider result through My-LiveHub's
// playback pipeline. If the current provider cannot start, it searches the
// remaining enabled providers in configured priority order and verifies each candidate.
const (
	playbackResolutionTimeout = 60 * time.Second
	fallbackSourceSearchTimeout = 5 * time.Second
	fallbackSourceResolveTimeout = 10 * time.Second
)

// playbackResolutionContextError distinguishes cancellation of the caller's
// playback request from expiration of this track's aggregate resolution budget.
// Caller cancellation preserves the queue item; the aggregate deadline must be
// returned as DeadlineExceeded so playNext retires this track and advances.
func playbackResolutionContextError(parentCtx, totalCtx context.Context) error {
	if parentCtx != nil && parentCtx.Err() != nil {
		return context.Canceled
	}
	if totalCtx != nil {
		return totalCtx.Err()
	}
	return nil
}

func (s *MusicService) resolvePlaybackResource(ctx context.Context, track music.Track) (music.PlaybackResource, error) {
	s.mu.RLock()
	resolver, cache := s.scriptRuntime, s.playbackResourceCache
	s.mu.RUnlock()
	if resolver == nil { return music.PlaybackResource{}, nil }
	return music.NewUnifiedSourceService(scriptAwareSourceSearcher{service: s}, resolver).ResolvePlaybackResource(ctx, track, track.SelectedQuality, cache)
}

func (s *MusicService) resolveAndStartLXTrack(parent context.Context, original music.Track, skipCurrent bool) (music.Track, error) {
	return s.resolveAndStartLXTrackForItem(parent, original, "", skipCurrent)
}

func (s *MusicService) resolveAndStartLXTrackForItem(parent context.Context, original music.Track, itemID string, skipCurrent bool) (music.Track, error) {
	if s == nil || s.engine == nil {
		return music.Track{}, errors.New("音乐播放服务尚未初始化")
	}
	if parent == nil { parent = context.Background() }
	resolutionCtx, resolutionGeneration, resolutionCancel := s.beginPlaybackResolution(parent)
	defer func() { s.finishPlaybackResolution(resolutionGeneration); resolutionCancel() }()
	ctx, cancel := context.WithTimeout(resolutionCtx, playbackResolutionTimeout)
	defer cancel()

	priority := s.enabledSearchSourceIDs()
	currentSource := firstNonEmpty(original.LXSourceKey, original.SourceID)
	ordered := make([]string, 0, len(priority))
	currentIndex := -1
	for i, source := range priority { if source == currentSource { currentIndex = i; break } }
	if currentIndex >= 0 {
		if !skipCurrent { ordered = append(ordered, currentSource) }
		ordered = append(ordered, priority[currentIndex+1:]...)
		ordered = append(ordered, priority[:currentIndex]...)
	} else {
		// A result from a platform that has since been disabled must not be
		// played; only the currently enabled priority list is eligible.
		ordered = append(ordered, priority...)
	}

	var failures []string
	seen := make(map[string]bool)
	attemptedSources := s.playbackSourcesAlreadyAttempted(itemID)
	for _, source := range ordered {
		if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil { return music.Track{}, err }
		if source == "" || seen[source] || attemptedSources[source] { continue }
		seen[source] = true
		// Record before searching/resolving/loading: provider failures count as attempts.
		s.markPlaybackSourceAttempt(itemID, source)
		candidates := []music.Track{}
		if source == currentSource {
			candidates = append(candidates, original)
		} else {
			query := strings.TrimSpace(original.Title + " " + original.Artist)
			searchCtx, searchCancel := context.WithTimeout(ctx, fallbackSourceSearchTimeout)
			s.mu.RLock()
			resolver := s.scriptRuntime
			s.mu.RUnlock()
			page, searchErr := music.NewUnifiedSourceService(scriptAwareSourceSearcher{service: s}, resolver).SearchSource(searchCtx, source, query, 1)
			searchCancel()
			if searchErr != nil {
				if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil { return music.Track{}, err }
				if errors.Is(searchErr, context.Canceled) { return music.Track{}, context.Canceled }
				failures = append(failures, source+": 搜索失败："+searchErr.Error())
				continue
			}
			for _, item := range page.Tracks {
				if sameLXTrackIdentity(original, item) { candidates = append(candidates, item) }
			}
			if len(candidates) == 0 {
				failures = append(failures, source+": 未找到歌名和歌手均匹配的歌曲")
				continue
			}
		}

		for _, candidate := range candidates {
			s.logOperation("播放资源解析开始：generation=%d track_id=%s track=%q artist=%q source=%s skip_current=%t", resolutionGeneration, candidate.ID, candidate.Title, candidate.Artist, source, skipCurrent)
			candidate.ResolvedQuality = ""
			if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil { return music.Track{}, err }
			resolveCtx, resolveCancel := context.WithTimeout(ctx, fallbackSourceResolveTimeout)
			resource, resolveErr := s.resolvePlaybackResource(resolveCtx, candidate)
			resolveCancel()
			if resolveErr != nil {
				if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil { return music.Track{}, err }
				if errors.Is(resolveErr, context.DeadlineExceeded) {
					failures = append(failures, fmt.Sprintf("%s: 播放资源解析超时（单音源上限 %s）", source, fallbackSourceResolveTimeout))
				} else {
					failures = append(failures, source+": 播放资源解析失败："+resolveErr.Error())
				}
				s.logOperation("播放资源解析失败：generation=%d track_id=%s source=%s error=%v", resolutionGeneration, candidate.ID, source, resolveErr)
				continue
			}
			// Keep the signed URL and media request context process-local. Track's
			// JSON representation deliberately excludes this field.
			if resource.Quality != "" { candidate.ResolvedQuality = resource.Quality }
			if strings.TrimSpace(resource.URL) != "" { candidate.PlaybackResource = &resource }
			s.logOperation("播放资源解析成功：generation=%d track_id=%s source=%s quality=%s url_present=%t requires_proxy=%t header_count=%d", resolutionGeneration, candidate.ID, source, resource.Quality, strings.TrimSpace(resource.URL) != "", resource.RequiresProxy, len(resource.Headers))
			var loadErr error
			s.mu.RLock()
			generationCurrent := s.playResolveGeneration == resolutionGeneration
			engine := s.engine
			resourceEngine, resourceAware := engine.(interface {
				LoadResource(context.Context, music.Track, music.PlaybackResource) error
			})
			s.mu.RUnlock()
			if !generationCurrent {
				return music.Track{}, context.Canceled
			}
			if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil {
				return music.Track{}, err
			}
			// Do not hold MusicService.mu while calling the engine. Stop must be
			// able to acquire the lock and cancel this in-flight Load operation.
			if resource.URL != "" && resourceAware {
				s.logOperation("播放引擎加载开始：generation=%d track_id=%s source=%s engine=resource_aware", resolutionGeneration, candidate.ID, source)
				loadErr = resourceEngine.LoadResource(ctx, candidate, resource)
			} else {
				s.logOperation("播放引擎加载开始：generation=%d track_id=%s source=%s engine=legacy", resolutionGeneration, candidate.ID, source)
				loadErr = engine.Load(ctx, candidate)
			}
			if loadErr != nil {
				s.logOperation("播放引擎加载失败：generation=%d track_id=%s source=%s error=%v", resolutionGeneration, candidate.ID, source, loadErr)
			} else {
				s.logOperation("播放引擎加载调用成功：generation=%d track_id=%s source=%s", resolutionGeneration, candidate.ID, source)
			}
			if loadErr != nil && resource.URL != "" && resourceAware {
				// A resource-aware engine gets exactly one invalidation/re-resolution
				// retry. Media adapters still own the final HTTP failure signal.
				s.mu.RLock()
				generationCurrent = s.playResolveGeneration == resolutionGeneration
				cache := s.playbackResourceCache
				resolver := s.scriptRuntime
				s.mu.RUnlock()
				if !generationCurrent {
					return music.Track{}, context.Canceled
				}
				if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil {
					return music.Track{}, err
				}
				fresh, refreshErr := music.NewUnifiedSourceService(scriptAwareSourceSearcher{service: s}, resolver).RefreshPlaybackResource(ctx, candidate, resource, cache)
				if refreshErr == nil {
					candidate.ResolvedQuality = fresh.Quality
					candidate.PlaybackResource = &fresh
					resource = fresh
					s.mu.RLock()
					generationCurrent = s.playResolveGeneration == resolutionGeneration
					s.mu.RUnlock()
					if !generationCurrent {
						return music.Track{}, context.Canceled
					}
					if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil {
						return music.Track{}, err
					}
					s.logOperation("播放资源刷新成功，重试引擎加载：generation=%d track_id=%s source=%s quality=%s", resolutionGeneration, candidate.ID, source, fresh.Quality)
					loadErr = resourceEngine.LoadResource(ctx, candidate, fresh)
					if loadErr != nil {
						s.logOperation("刷新资源后引擎加载仍失败：generation=%d track_id=%s source=%s error=%v", resolutionGeneration, candidate.ID, source, loadErr)
					} else {
						s.logOperation("刷新资源后引擎加载调用成功：generation=%d track_id=%s source=%s", resolutionGeneration, candidate.ID, source)
					}
				} else {
					loadErr = fmt.Errorf("%v; refresh failed: %w", loadErr, refreshErr)
				}
			}
			if loadErr != nil {
				// Cancellation is control flow, not a provider failure. Do not
				// flatten it into the per-provider failure list: playNext must
				// be able to recognize it and preserve the current queue item.
				if errors.Is(loadErr, context.Canceled) { return music.Track{}, context.Canceled }
				if err := playbackResolutionContextError(resolutionCtx, ctx); err != nil { return music.Track{}, err }
				s.mu.RLock()
				cache := s.playbackResourceCache
				s.mu.RUnlock()
				if cache != nil && resource.Quality != "" { cache.Invalidate(candidate, resource.Quality) }
				failures = append(failures, source+": 播放引擎未能确认播放："+loadErr.Error())
				continue
			}
			return candidate, nil
		}
	}
	if len(failures) == 0 { return music.Track{}, errors.New("没有可用于自动换源的已启用平台") }
	return music.Track{}, fmt.Errorf("所有可用音源均无法播放：%s", strings.Join(failures, "；"))
}

func sameLXTrackIdentity(a, b music.Track) bool {
	return normalizeLXTrackIdentity(a.Title) == normalizeLXTrackIdentity(b.Title) &&
		normalizeLXTrackIdentity(a.Artist) == normalizeLXTrackIdentity(b.Artist)
}

func normalizeLXTrackIdentity(value string) string {
	var result strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) { continue }
		result.WriteRune(r)
	}
	return result.String()
}
