package music

import (
	"errors"
	"testing"
)

func testTrack(id string) Track {
	return Track{ID:id, SourceID:"netease", Title:"测试歌曲-" + id, Artist:"测试歌手", DurationMS:180000}
}

func TestQueueCurrentReturnsOnlyCurrentItem(t *testing.T) {
	queue := NewQueue(3)
	pending, err := queue.Enqueue(testTrack("pending"), "观众")
	if err != nil { t.Fatal(err) }
	if got := queue.Current(); got != nil { t.Fatalf("Current() before playback = %#v, want nil", got) }

	current := QueueItem{ID: "current", Track: testTrack("current")}
	if err := queue.SetCurrent(current); err != nil { t.Fatal(err) }
	got := queue.Current()
	if got == nil || got.ID != current.ID || got.Track.ID != current.Track.ID {
		t.Fatalf("Current() = %#v, want current item %#v", got, current)
	}
	if snapshot := queue.Snapshot(); len(snapshot.Items) != 1 || snapshot.Items[0].ID != pending.ID {
		t.Fatalf("Current() changed pending queue: %#v", snapshot.Items)
	}
	got.ID = "caller-mutated"
	if actual := queue.Current(); actual == nil || actual.ID != current.ID {
		t.Fatalf("mutating Current() result changed queue state: %#v", actual)
	}
	queue.FinishCurrent()
	if got := queue.Current(); got != nil { t.Fatalf("Current() after FinishCurrent = %#v, want nil", got) }
}

func TestQueueEnqueueTakeNextAndFinish(t *testing.T) {
	queue := NewQueue(2)
	first, err := queue.Enqueue(testTrack("one"), "观众甲")
	if err != nil { t.Fatal(err) }
	if _, err := queue.Enqueue(testTrack("two"), "观众乙"); err != nil { t.Fatal(err) }
	if _, err := queue.Enqueue(testTrack("three"), "观众丙"); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected queue full, got %v", err)
	}
	item, ok := queue.TakeNext()
	if !ok || item.ID != first.ID { t.Fatalf("unexpected next item: %#v, %v", item, ok) }
	snapshot := queue.Snapshot()
	if snapshot.Current == nil || snapshot.Current.ID != first.ID || len(snapshot.Items) != 1 {
		t.Fatalf("unexpected snapshot: %#v", snapshot)
	}
	queue.FinishCurrent()
	if queue.Snapshot().Current != nil { t.Fatal("expected current item to finish") }
}

func TestQueueRemoveAndClearPreserveCurrent(t *testing.T) {
	queue := NewQueue(4)
	first, _ := queue.Enqueue(testTrack("one"), "")
	second, _ := queue.Enqueue(testTrack("two"), "")
	queue.SetCurrent(QueueItem{ID:"current", Track:testTrack("current")})
	if !queue.Remove(first.ID) { t.Fatal("expected item to be removed") }
	if queue.Remove("missing") { t.Fatal("unexpected removal of missing item") }
	queue.Clear()
	snapshot := queue.Snapshot()
	if len(snapshot.Items) != 0 { t.Fatalf("expected empty pending queue: %#v", snapshot.Items) }
	if snapshot.Current == nil || snapshot.Current.ID != "current" { t.Fatal("clear should preserve current playback") }
	if second.ID == "" { t.Fatal("test fixture was not created") }
}

func TestQueueMoveReordersPendingItemsAndPreservesCurrent(t *testing.T) {
	queue := NewQueue(4)
	first, _ := queue.Enqueue(testTrack("first"), "甲")
	second, _ := queue.Enqueue(testTrack("second"), "乙")
	third, _ := queue.Enqueue(testTrack("third"), "丙")
	queue.SetCurrent(QueueItem{ID:"current", Track:testTrack("current")})
	if err := queue.Move(third.ID, 0); err != nil { t.Fatal(err) }
	if err := queue.Move(first.ID, 2); err != nil { t.Fatal(err) }
	snapshot := queue.Snapshot()
	if got := []string{snapshot.Items[0].ID, snapshot.Items[1].ID, snapshot.Items[2].ID}; got[0] != third.ID || got[1] != second.ID || got[2] != first.ID {
		t.Fatalf("unexpected queue order: %#v", got)
	}
	if snapshot.Current == nil || snapshot.Current.ID != "current" { t.Fatal("move should preserve current playback") }
	if err := queue.Move("missing", 0); err == nil { t.Fatal("expected missing item error") }
	if err := queue.Move(first.ID, 3); err == nil { t.Fatal("expected out-of-range error") }
}

func TestQueueRejectsInvalidTrack(t *testing.T) {
	queue := NewQueue(2)
	if _, err := queue.Enqueue(Track{}, ""); err == nil { t.Fatal("expected invalid track error") }
	if got := NewQueue(0).Snapshot().Capacity; got != DefaultQueueCapacity { t.Fatalf("default capacity = %d", got) }
	if got := NewQueue(MaxQueueCapacity + 1).Snapshot().Capacity; got != MaxQueueCapacity { t.Fatalf("max capacity = %d", got) }
}

func TestQueueEnqueueFrontPreservesPendingOrder(t *testing.T) {
	queue := NewQueue(3)
	first, _ := queue.Enqueue(testTrack("first"), "")
	second, _ := queue.Enqueue(testTrack("second"), "")
	front := QueueItem{ID:"previous", Track:testTrack("previous"), AddedAt:first.AddedAt}
	if err := queue.EnqueueFront(front); err != nil { t.Fatal(err) }
	snapshot := queue.Snapshot()
	if len(snapshot.Items) != 3 || snapshot.Items[0].ID != front.ID || snapshot.Items[1].ID != first.ID || snapshot.Items[2].ID != second.ID {
		t.Fatalf("unexpected front-inserted order: %#v", snapshot.Items)
	}
	if err := queue.EnqueueFront(front); err != ErrQueueFull { t.Fatalf("expected full queue error, got %v", err) }
}

func TestQueueResizePreservesItemsAndRejectsTooSmallCapacity(t *testing.T) {
	queue := NewQueue(3)
	if _, err := queue.Enqueue(testTrack("one"), ""); err != nil { t.Fatal(err) }
	if _, err := queue.Enqueue(testTrack("two"), ""); err != nil { t.Fatal(err) }
	if err := queue.Resize(1); err == nil { t.Fatal("expected resize below pending item count to fail") }
	if err := queue.Resize(2); err != nil { t.Fatal(err) }
	if got := queue.Snapshot().Capacity; got != 2 { t.Fatalf("capacity = %d, want 2", got) }
	if err := queue.Resize(MaxQueueCapacity + 1); err == nil { t.Fatal("expected out-of-range capacity to fail") }
}


func TestQueueSetCurrentTrackDoesNotEnqueuePendingAudienceRequests(t *testing.T) {
	queue := NewQueue(4)
	first, _ := queue.Enqueue(testTrack("viewer-one"), "观众甲")
	second, _ := queue.Enqueue(testTrack("viewer-two"), "观众乙")
	item, err := queue.SetCurrentTrack(testTrack("play-now"), "__my_livehub_search_play__")
	if err != nil { t.Fatalf("SetCurrentTrack() error = %v", err) }
	snapshot := queue.Snapshot()
	if snapshot.Current == nil || snapshot.Current.ID != item.ID || snapshot.Current.Track.ID != "play-now" {
		t.Fatalf("immediate track was not set as current: %#v", snapshot.Current)
	}
	if snapshot.Current.RequestedBy != "__my_livehub_search_play__" {
		t.Fatalf("immediate playback marker = %q", snapshot.Current.RequestedBy)
	}
	if len(snapshot.Items) != 2 || snapshot.Items[0].ID != first.ID || snapshot.Items[1].ID != second.ID {
		t.Fatalf("immediate playback changed pending audience queue: %#v", snapshot.Items)
	}
}

func TestQueueRejectsDuplicateSongByTitleAndArtist(t *testing.T) {
	queue := NewQueue(5)
	first := Track{ID:"song-1", SourceID:"provider-a", Title:"晴天", Artist:"周杰伦"}
	if _, err := queue.Enqueue(first, "观众甲"); err != nil { t.Fatal(err) }
	duplicate := Track{ID:"song-99", SourceID:"provider-b", Title:" 晴天 ", Artist:" 周杰伦 "}
	if _, err := queue.Enqueue(duplicate, "观众乙"); !errors.Is(err, ErrDuplicateTrack) {
		t.Fatalf("duplicate title+artist error = %v, want ErrDuplicateTrack", err)
	}
	differentArtist := Track{ID:"song-2", SourceID:"provider-a", Title:"晴天", Artist:"其他歌手"}
	if _, err := queue.Enqueue(differentArtist, "观众丙"); err != nil {
		t.Fatalf("same title by different artist should be allowed: %v", err)
	}
}

func TestQueueRejectsDuplicateSongAlreadyPlaying(t *testing.T) {
	queue := NewQueue(5)
	current := QueueItem{ID:"current", Track:Track{ID:"current-track", SourceID:"provider-a", Title:"晴天", Artist:"周杰伦"}}
	if err := queue.SetCurrent(current); err != nil { t.Fatal(err) }
	requested := Track{ID:"other-id", SourceID:"provider-b", Title:"晴天", Artist:"周杰伦"}
	if _, err := queue.Enqueue(requested, "观众"); !errors.Is(err, ErrDuplicateTrack) {
		t.Fatalf("duplicate current song error = %v, want ErrDuplicateTrack", err)
	}
}
