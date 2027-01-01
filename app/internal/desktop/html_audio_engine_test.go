package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

func TestHTMLAudioPlaybackEngineUsesStructuredResourceAndSession(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(name string, payload any) {
		if name != musicHTMLAudioCommandEvent { t.Fatalf("unexpected event %q", name) }
		commands = append(commands, payload.(htmlAudioCommand))
	})
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/song.mp3", SourceID:"tx", TrackID:"track-1", Quality:"128k"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	if len(commands) != 1 || commands[0].Command != "load" || commands[0].Resource.URL != resource.URL { t.Fatalf("resource was not bridged: %#v", commands) }
	session := commands[0].SessionID
	if err := engine.Report(session+1, "playing", 0, 10000, ""); err != nil { t.Fatal(err) }
	snapshot, _ := engine.Snapshot(context.Background())
	if snapshot.State != music.PlaybackLoading { t.Fatalf("stale session changed state: %s", snapshot.State) }
	if err := engine.Report(session, "playing", 0, 10000, ""); err != nil { t.Fatal(err) }
	snapshot, _ = engine.Snapshot(context.Background())
	if snapshot.State != music.PlaybackPlaying { t.Fatalf("playing event not applied: %s", snapshot.State) }
}

func TestHTMLAudioPlaybackEngineExposesTrackDurationBeforeMetadata(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-duration", SourceID:"tx", DurationMS:187000}
	resource := music.PlaybackResource{URL:"https://media.example/song.mp3", SourceID:"tx", TrackID:"track-duration"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	snapshot, err := engine.Snapshot(context.Background())
	if err != nil { t.Fatal(err) }
	if snapshot.DurationMS != 187000 { t.Fatalf("duration before loadedmetadata = %d, want 187000", snapshot.DurationMS) }
	if err := engine.Seek(42000); err != nil { t.Fatal(err) }
	seek := commands[len(commands)-1]
	if seek.Command != "seek" || seek.PositionMS != 42000 { t.Fatalf("seek command before metadata = %#v", seek) }
}

func TestHTMLAudioPlaybackEngineRejectsTrackResourceMismatch(t *testing.T) {
	engine := newHTMLAudioPlaybackEngine(nil)
	err := engine.LoadResource(context.Background(), music.Track{ID:"track-1", SourceID:"tx"}, music.PlaybackResource{URL:"https://media.example/a.mp3", SourceID:"kw", TrackID:"track-1"})
	if err == nil { t.Fatal("expected mismatched resource to be rejected") }
}

func TestHTMLAudioPlaybackEngineRefreshesFailedMediaAtMostOnce(t *testing.T) {
	refreshCalls := 0
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(func(track music.Track, failed music.PlaybackResource) (music.PlaybackResource, error) {
		refreshCalls++
		return music.PlaybackResource{URL:"https://media.example/refreshed.mp3", SourceID:failed.SourceID, TrackID:failed.TrackID, Quality:failed.Quality}, nil
	})
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/expired.mp3", SourceID:"tx", TrackID:"track-1", Quality:"128k"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	session := commands[0].SessionID
	if err := engine.Report(session, "error", 42000, 100000, "network error"); err != nil { t.Fatal(err) }
	if refreshCalls != 1 || len(commands) != 2 || commands[1].Resource.URL != "https://media.example/refreshed.mp3" { t.Fatalf("refresh was not bridged once: calls=%d commands=%#v", refreshCalls, commands) }
	if commands[1].PositionMS != 42000 { t.Fatalf("refreshed playback position = %d, want 42000ms", commands[1].PositionMS) }
	if err := engine.Report(session, "error", 0, 10000, "retry failed"); err != nil { t.Fatal(err) }
	if refreshCalls != 1 { t.Fatalf("refresh repeated after retry: %d", refreshCalls) }
}

func TestHTMLAudioPlaybackEngineKeepsWatcherLoadingDuringRefresh(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	engine := newHTMLAudioPlaybackEngine(func(track music.Track, failed music.PlaybackResource) (music.PlaybackResource, error) {
		close(started)
		<-release
		return music.PlaybackResource{URL:"https://media.example/new.mp3", SourceID:failed.SourceID, TrackID:failed.TrackID, Quality:failed.Quality}, nil
	})
	var commands []htmlAudioCommand
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/old.mp3", SourceID:"tx", TrackID:"track-1", Quality:"128k"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	session := commands[0].SessionID
	done := make(chan error, 1)
	go func() { done <- engine.Report(session, "error", 0, 10000, "expired") }()
	<-started
	snapshot, _ := engine.Snapshot(context.Background())
	if snapshot.State != music.PlaybackLoading { t.Fatalf("watcher must not see terminal error during refresh: %s", snapshot.State) }
	if err := engine.Report(session, "error", 0, 10000, "duplicate"); err != nil { t.Fatal(err) }
	close(release)
	if err := <-done; err != nil { t.Fatal(err) }
	if len(commands) != 2 || commands[1].Resource.URL != "https://media.example/new.mp3" { t.Fatalf("refreshed URL was not loaded: %#v", commands) }
}

func TestMusicServiceBeginPlaybackResolutionCancelsPreviousRequest(t *testing.T) {
	service := &MusicService{}
	first, firstGeneration, firstCancel := service.beginPlaybackResolution(context.Background())
	defer firstCancel()
	second, secondGeneration, secondCancel := service.beginPlaybackResolution(context.Background())
	defer secondCancel()
	if firstGeneration == secondGeneration { t.Fatal("playback resolution generation did not advance") }
	select {
	case <-first.Done():
	default: t.Fatal("starting a new track did not cancel the previous URL resolution")
	}
	if err := second.Err(); err != nil { t.Fatalf("new playback resolution was cancelled: %v", err) }
	service.finishPlaybackResolution(firstGeneration)
	if !service.playbackResolutionCurrent(secondGeneration) { t.Fatal("finishing stale generation invalidated the active resolution") }
}

func TestHTMLAudioPlaybackEngineProxiesResourcesRequiringMediaTransport(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.Start(context.Background()); err != nil { t.Fatal(err) }
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/a.mp3", SourceID:"tx", TrackID:"track-1", RequiresProxy:true}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	got := commands[len(commands)-1].Resource.URL
	if !strings.HasPrefix(got, "http://127.0.0.1:") || got == resource.URL {
		t.Fatalf("media resource was not replaced with a loopback proxy URL: %q", got)
	}
	if err := engine.Close(); err != nil { t.Fatal(err) }
}

func TestHTMLAudioQueueEndDoesNotFallBackToLegacyPlayer(t *testing.T) {
	service := &MusicService{engine:newHTMLAudioPlaybackEngine(nil), queue:music.NewQueue(1)}
	if err := service.advanceAfterPlaybackEnd(music.PlaybackSnapshot{State:music.PlaybackStopped}, nil); err != nil { t.Fatalf("empty HTMLAudio queue should end normally: %v", err) }
}


func TestHTMLAudioPlaybackEnginePreservesVolumeAcrossTrackLoads(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.SetVolume(0.35); err != nil { t.Fatal(err) }
	track1 := music.Track{ID:"track-1", SourceID:"tx"}
	resource1 := music.PlaybackResource{URL:"https://media.example/one.mp3", SourceID:"tx", TrackID:"track-1"}
	if err := engine.LoadResource(context.Background(), track1, resource1); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1].Volume; got != 0.35 { t.Fatalf("first load volume = %v, want 0.35", got) }
	track2 := music.Track{ID:"track-2", SourceID:"kw"}
	resource2 := music.PlaybackResource{URL:"https://media.example/two.mp3", SourceID:"kw", TrackID:"track-2"}
	if err := engine.LoadResource(context.Background(), track2, resource2); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1].Volume; got != 0.35 { t.Fatalf("volume was not preserved across source switch: %v", got) }
}

func TestHTMLAudioPlaybackEngineClampsAndAppliesVolumeToActiveSession(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/song.mp3", SourceID:"tx", TrackID:"track-1"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	if err := engine.SetVolume(1.5); err != nil { t.Fatal(err) }
	last := commands[len(commands)-1]
	if last.Command != "volume" || last.Volume != 1 { t.Fatalf("volume command = %#v, want clamped 1", last) }
	if err := engine.SetVolume(-0.5); err != nil { t.Fatal(err) }
	last = commands[len(commands)-1]
	if last.Command != "volume" || last.Volume != 0 { t.Fatalf("mute command = %#v, want 0", last) }
}


func TestHTMLAudioPlaybackEngineVolumePersistsAcrossSourceSwitchAndMuteRestore(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })

	if err := engine.SetVolume(0.42); err != nil { t.Fatal(err) }
	track1 := music.Track{ID:"track-1", SourceID:"tx"}
	resource1 := music.PlaybackResource{URL:"https://media.example/one.mp3", SourceID:"tx", TrackID:"track-1"}
	if err := engine.LoadResource(context.Background(), track1, resource1); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1].Volume; got != 0.42 { t.Fatalf("initial load volume = %v, want 0.42", got) }

	if err := engine.SetVolume(0); err != nil { t.Fatal(err) }
	mute := commands[len(commands)-1]
	if mute.Command != "volume" || mute.Volume != 0 { t.Fatalf("mute command = %#v", mute) }
	if err := engine.SetVolume(0.42); err != nil { t.Fatal(err) }
	unmute := commands[len(commands)-1]
	if unmute.Command != "volume" || unmute.Volume != 0.42 { t.Fatalf("restore command = %#v", unmute) }

	track2 := music.Track{ID:"track-2", SourceID:"kw"}
	resource2 := music.PlaybackResource{URL:"https://media.example/two.mp3", SourceID:"kw", TrackID:"track-2"}
	if err := engine.LoadResource(context.Background(), track2, resource2); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1].Volume; got != 0.42 { t.Fatalf("volume after source switch = %v, want 0.42", got) }
}

func TestHTMLAudioPlaybackEngineVolumeIsRetainedWhenMediaURLRefreshes(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(func(_ music.Track, failed music.PlaybackResource) (music.PlaybackResource, error) {
		return music.PlaybackResource{URL:"https://media.example/refreshed.mp3", SourceID:failed.SourceID, TrackID:failed.TrackID, Quality:failed.Quality}, nil
	})
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-1", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/expired.mp3", SourceID:"tx", TrackID:"track-1", Quality:"128k"}
	if err := engine.SetVolume(0.27); err != nil { t.Fatal(err) }
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	session := commands[0].SessionID
	if err := engine.Report(session, "error", 0, 10000, "expired"); err != nil { t.Fatal(err) }
	if len(commands) != 2 || commands[1].Command != "load" || commands[1].Volume != 0.27 {
		t.Fatalf("refreshed load did not retain volume: %#v", commands)
	}
}


func TestHTMLAudioPlaybackEngineSeekAndStopCommands(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID:"track-seek", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/seek.mp3", SourceID:"tx", TrackID:"track-seek"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	session := commands[0].SessionID
	if err := engine.Seek(42000); err != nil { t.Fatal(err) }
	seek := commands[len(commands)-1]
	if seek.Command != "seek" || seek.SessionID != session || seek.PositionMS != 42000 { t.Fatalf("seek command = %#v", seek) }
	if err := engine.Stop(context.Background()); err != nil { t.Fatal(err) }
	stop := commands[len(commands)-1]
	if stop.Command != "stop" || stop.SessionID != session { t.Fatalf("stop command = %#v", stop) }
	snapshot, _ := engine.Snapshot(context.Background())
	if snapshot.State != music.PlaybackIdle || snapshot.Track != nil || snapshot.PositionMS != 0 || snapshot.DurationMS != 0 {
		t.Fatalf("stopped snapshot did not return to the pre-playback state: %#v", snapshot)
	}
	if err := engine.Report(session, "pause", 42000, 90000, ""); err != nil { t.Fatal(err) }
	snapshot, _ = engine.Snapshot(context.Background())
	if snapshot.State != music.PlaybackIdle || snapshot.Track != nil || snapshot.DurationMS != 0 {
		t.Fatalf("late pause event repopulated the idle snapshot: %#v", snapshot)
	}
}


func TestHTMLAudioPlaybackEngineAppliesPersistedVolumeBeforeFirstTrack(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.SetVolume(0.23); err != nil { t.Fatal(err) }
	if len(commands) != 1 || commands[0].Command != "volume" || commands[0].SessionID != 0 || commands[0].Volume != 0.23 {
		t.Fatalf("initial volume command = %#v", commands)
	}
}


func TestHTMLAudioPlaybackEngineCloseStopsActiveSession(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID: "track-close", SourceID: "tx"}
	resource := music.PlaybackResource{URL: "https://media.example/close.mp3", SourceID: "tx", TrackID: "track-close"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	if err := engine.Close(); err != nil { t.Fatal(err) }
	if len(commands) != 2 || commands[1].Command != "stop" { t.Fatalf("Close commands = %#v, want load then stop", commands) }
	snapshot, err := engine.Snapshot(context.Background())
	if err != nil { t.Fatal(err) }
	if snapshot.State != music.PlaybackIdle || snapshot.Track != nil { t.Fatalf("snapshot after Close = %#v, want idle without track", snapshot) }
}

func TestHTMLAudioPlaybackEngineCloseIsIdempotentWhenIdle(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.Close(); err != nil { t.Fatal(err) }
	if err := engine.Close(); err != nil { t.Fatal(err) }
	if len(commands) != 0 { t.Fatalf("idle Close emitted commands: %#v", commands) }
}


func TestHTMLAudioPlaybackEngineAppliesLoudnessNormalizationToCurrentAndNextTracks(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.Start(context.Background()); err != nil { t.Fatal(err) }
	if err := engine.SetLoudnessNormalization(true); err != nil { t.Fatal(err) }
	if len(commands) != 0 { t.Fatal("normalization preference without an active track emitted a playback command") }
	track := music.Track{ID:"normalized-track", SourceID:"tx"}
	resource := music.PlaybackResource{URL:"https://media.example/song.mp3", SourceID:"tx", TrackID:"normalized-track"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1]; got.Command != "load" || !got.LoudnessNormalization || !strings.HasPrefix(got.Resource.URL, "http://127.0.0.1:") || !got.Autoplay {
		t.Fatalf("new track did not use normalized proxy playback: %#v", got)
	}
	session := commands[len(commands)-1].SessionID
	if err := engine.Report(session, "playing", 0, 180000, ""); err != nil { t.Fatal(err) }
	if err := engine.Report(session, "timeupdate", 12000, 180000, ""); err != nil { t.Fatal(err) }
	if err := engine.SetLoudnessNormalization(false); err != nil { t.Fatal(err) }
	if got := commands[len(commands)-1]; got.Command != "load" || got.LoudnessNormalization || got.Resource.URL != resource.URL || !got.Autoplay || got.PositionMS != 12000 {
		t.Fatalf("normalization disable did not restore direct playback at the current position: %#v", got)
	}
	if err := engine.Close(); err != nil { t.Fatal(err) }
}

func TestHTMLAudioPlaybackEnginePreservesPausedStateWhenTogglingNormalization(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	if err := engine.Start(context.Background()); err != nil { t.Fatal(err) }
	if err := engine.SetLoudnessNormalization(true); err != nil { t.Fatal(err) }
	track := music.Track{ID: "paused-track", SourceID: "tx"}
	resource := music.PlaybackResource{URL: "https://media.example/song.mp3", SourceID: "tx", TrackID: "paused-track"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil { t.Fatal(err) }
	session := commands[len(commands)-1].SessionID
	if err := engine.Report(session, "pause", 0, 180000, ""); err != nil { t.Fatal(err) }
	if err := engine.Report(session, "timeupdate", 42000, 180000, ""); err != nil { t.Fatal(err) }
	if err := engine.SetLoudnessNormalization(false); err != nil { t.Fatal(err) }
	command := commands[len(commands)-1]
	if command.Autoplay || command.PositionMS != 42000 || command.Resource.URL != resource.URL {
		t.Fatalf("paused normalization toggle did not preserve playback state: %#v", command)
	}
	if err := engine.Report(command.SessionID, "loadstart", 42000, 180000, ""); err != nil { t.Fatal(err) }
	snapshot, err := engine.Snapshot(context.Background())
	if err != nil { t.Fatal(err) }
	if snapshot.State != music.PlaybackPaused { t.Fatalf("loadstart changed paused state to %s", snapshot.State) }
	if err := engine.Close(); err != nil { t.Fatal(err) }
}


func TestHTMLAudioPlaybackEngineStopReleasesTrackAndResourceReferences(t *testing.T) {
	var commands []htmlAudioCommand
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(_ string, payload any) { commands = append(commands, payload.(htmlAudioCommand)) })
	track := music.Track{ID: "release-track", SourceID: "tx", Title: "释放测试"}
	resource := music.PlaybackResource{URL: "https://media.example/release.mp3", SourceID: "tx", TrackID: "release-track"}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil {
		t.Fatal(err)
	}
	oldSession := engine.sessionID
	if engine.resource.URL == "" || engine.track.ID == "" {
		t.Fatal("active session did not retain its playback resource")
	}
	if err := engine.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if engine.track.ID != "" || engine.track.Title != "" || engine.resource.URL != "" || engine.resource.SourceID != "" || engine.resource.TrackID != "" || engine.resource.Headers != nil {
		t.Fatalf("Stop retained track/resource references: track=%#v resource=%#v", engine.track, engine.resource)
	}
	if engine.sessionID <= oldSession {
		t.Fatalf("Stop did not invalidate old session: old=%d new=%d", oldSession, engine.sessionID)
	}
	if err := engine.Report(oldSession, "timeupdate", 12000, 90000, ""); err != nil {
		t.Fatal(err)
	}
	snapshot, err := engine.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.State != music.PlaybackIdle || snapshot.Track != nil {
		t.Fatalf("late event repopulated stopped playback: %#v", snapshot)
	}
}


// BenchmarkHTMLAudioPlaybackEngineReportTimeupdate isolates the Go engine's
// hot timeupdate branch from Wails serialization and Renderer Promise handling.
func BenchmarkHTMLAudioPlaybackEngineReportTimeupdate(b *testing.B) {
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(string, any) {})
	track := music.Track{ID: "benchmark-track", SourceID: "tx"}
	resource := music.PlaybackResource{URL: "https://media.example/benchmark.mp3", SourceID: "tx", TrackID: track.ID}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil {
		b.Fatal(err)
	}
	sessionID := engine.sessionID
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := engine.Report(sessionID, "timeupdate", int64(i), 180000, ""); err != nil {
			b.Fatal(err)
		}
	}
}


func TestParseHTMLAudioTimeupdateRawMessage(t *testing.T) {
	valid := `{"type":"mylivehub:html-audio-timeupdate","session_id":7,"position_ms":1200,"duration_ms":9000}`
	payload, ok := parseHTMLAudioTimeupdateRawMessage(valid)
	if !ok {
		t.Fatal("valid native timeupdate message was rejected")
	}
	if payload.SessionID != 7 || payload.PositionMS != 1200 || payload.DurationMS != 9000 {
		t.Fatalf("unexpected parsed payload: %#v", payload)
	}

	invalid := []string{
		"",
		strings.Repeat("x", 513),
		`{"type":"other","session_id":7,"position_ms":1,"duration_ms":2}`,
		`{"type":"mylivehub:html-audio-timeupdate","session_id":0,"position_ms":1,"duration_ms":2}`,
		`{"type":"mylivehub:html-audio-timeupdate","session_id":7,"position_ms":-1,"duration_ms":2}`,
		`{"type":"mylivehub:html-audio-timeupdate","session_id":7,"position_ms":1,"duration_ms":-2}`,
		`not-json`,
	}
	for _, message := range invalid {
		if _, ok := parseHTMLAudioTimeupdateRawMessage(message); ok {
			t.Errorf("invalid message was accepted: %q", message)
		}
	}
}

func TestIsTrustedHTMLAudioMainOrigin(t *testing.T) {
	valid := [][2]string{
		{"http://wails.localhost/#/", "http://wails.localhost/#/"},
		{"http://localhost:8769/", "http://localhost:8769/"},
		{"http://127.0.0.1:8769/", "http://127.0.0.1:8769/"},
	}
	for _, pair := range valid {
		if !isTrustedHTMLAudioMainOrigin(pair[0], pair[1]) {
			t.Errorf("trusted local origin was rejected: %q", pair[0])
		}
	}
	invalid := [][2]string{
		{"https://wails.localhost/", "https://wails.localhost/"},
		{"http://wails.localhost/", "http://evil.example/"},
		{"http://evil.example/", "http://evil.example/"},
		{"", "http://wails.localhost/"},
	}
	for _, pair := range invalid {
		if isTrustedHTMLAudioMainOrigin(pair[0], pair[1]) {
			t.Errorf("untrusted origin was accepted: %q", pair[0])
		}
	}
}


func TestHandleHTMLAudioTimeupdateRawMessageUpdatesPlaybackEngine(t *testing.T) {
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(name string, payload any) {
		if name != musicHTMLAudioCommandEvent {
			t.Fatalf("unexpected event %q", name)
		}
	})
	track := music.Track{ID: "raw-message-track", SourceID: "tx", DurationMS: 9000}
	resource := music.PlaybackResource{URL: "https://media.example/raw-message.mp3", SourceID: "tx", TrackID: track.ID}
	if err := engine.LoadResource(context.Background(), track, resource); err != nil {
		t.Fatal(err)
	}
	service := &MusicService{engine: engine}
	message := `{"type":"mylivehub:html-audio-timeupdate","session_id":1,"position_ms":2468,"duration_ms":9000}`
	if !HandleHTMLAudioTimeupdateRawMessage(service, "LiveHub-Main", message, "http://wails.localhost/", "http://wails.localhost/") {
		t.Fatal("trusted native timeupdate message was not dispatched")
	}
	snapshot, err := engine.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.PositionMS != 2468 || snapshot.DurationMS != 9000 {
		t.Fatalf("native timeupdate did not update playback snapshot: position=%d duration=%d", snapshot.PositionMS, snapshot.DurationMS)
	}
}


func TestHTMLAudioPlaybackEngineRetainsPlayingObservationUntilSessionChanges(t *testing.T) {
	engine := newHTMLAudioPlaybackEngine(nil)
	engine.setEmitter(func(string, any) {})
	first := music.Track{ID:"sticky-playing-first", SourceID:"tx"}
	firstResource := music.PlaybackResource{URL:"https://media.example/first.mp3", SourceID:"tx", TrackID:first.ID}
	if err := engine.LoadResource(context.Background(), first, firstResource); err != nil { t.Fatal(err) }
	firstSession := engine.sessionID
	if engine.HasObservedPlaying() { t.Fatal("new session must not inherit a previous playing observation") }
	if err := engine.Report(firstSession, "playing", 0, 800, ""); err != nil { t.Fatal(err) }
	if !engine.HasObservedPlaying() { t.Fatal("playing event was not retained") }
	if err := engine.Report(firstSession, "ended", 800, 800, ""); err != nil { t.Fatal(err) }
	if !engine.HasObservedPlaying() { t.Fatal("ended event erased the authoritative playing observation") }

	second := music.Track{ID:"sticky-playing-second", SourceID:"tx"}
	secondResource := music.PlaybackResource{URL:"https://media.example/second.mp3", SourceID:"tx", TrackID:second.ID}
	if err := engine.LoadResource(context.Background(), second, secondResource); err != nil { t.Fatal(err) }
	if engine.HasObservedPlaying() { t.Fatal("new session inherited the previous session's playing observation") }
	if err := engine.Report(firstSession, "playing", 0, 800, ""); err != nil { t.Fatal(err) }
	if engine.HasObservedPlaying() { t.Fatal("stale playing event marked the new session as played") }
	if err := engine.Report(engine.sessionID, "playing", 0, 800, ""); err != nil { t.Fatal(err) }
	if !engine.HasObservedPlaying() { t.Fatal("current session playing event was not retained") }
}
