package desktop

import (
	"fmt"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

var benchmarkPlaybackStatusSink music.PlaybackSnapshot

// BenchmarkGetCachedPlaybackStatusCurrentQueueItem measures the allocation cost
// of the 100ms lyrics-overlay polling path when attachCurrentQueueTrack calls
// Queue.Current only to read the current item.
func BenchmarkGetCachedPlaybackStatusCurrentQueueItem(b *testing.B) {
	for _, pending := range []int{0, 100, 1000} {
		b.Run(fmt.Sprintf("pending_%d", pending), func(b *testing.B) {
			capacity := pending
			if capacity == 0 {
				capacity = 1
			}
			queue := music.NewQueue(capacity)
			for index := 0; index < pending; index++ {
				track := music.Track{
					ID:        fmt.Sprintf("track-%d", index),
					SourceID:  "tx",
					Title:     fmt.Sprintf("Benchmark track %d", index),
					Artist:    "My-LiveHub allocation benchmark",
					Qualities: []music.TrackQuality{{Type: "flac", Size: "8MB"}},
					SourceData: map[string]string{
						"provider_id": fmt.Sprintf("native-%d", index),
					},
				}
				if _, err := queue.Enqueue(track, "benchmark"); err != nil {
					b.Fatal(err)
				}
			}

			current := music.Track{
				ID:       "current-track",
				SourceID: "tx",
				Title:    "Current benchmark track",
				Artist:   "My-LiveHub allocation benchmark",
			}
			if err := queue.SetCurrent(music.QueueItem{ID: "current", Track: current}); err != nil {
				b.Fatal(err)
			}

			service := &MusicService{
				queue:  queue,
				engine: newHTMLAudioPlaybackEngine(nil),
			}
			b.ReportAllocs()
			b.ResetTimer()
			for index := 0; index < b.N; index++ {
				snapshot, err := service.GetCachedPlaybackStatus()
				if err != nil {
					b.Fatal(err)
				}
				benchmarkPlaybackStatusSink = snapshot
			}
		})
	}
}
