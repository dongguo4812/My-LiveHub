package desktop

import "time"

// observeRendererMemoryGrowth is called while MonitorService.mu is held.
// Each WebView2 renderer is evaluated independently; browser/GPU/utility
// processes are deliberately excluded.
func (s *MonitorService) observeRendererMemoryGrowth(processes []WebView2ProcessSnapshot, at time.Time) []RendererMemoryGrowthSnapshot {
	if s.rendererMemoryGrowth == nil {
		s.rendererMemoryGrowth = make(map[uint32]RendererMemoryGrowthState)
	}
	out := make([]RendererMemoryGrowthSnapshot, 0)
	seen := make(map[uint32]struct{})
	for _, process := range processes {
		if process.ProcessType != "renderer" || process.PID == 0 {
			continue
		}
		seen[process.PID] = struct{}{}
		state, ok := s.rendererMemoryGrowth[process.PID]
		delta := int64(0)
		if !ok {
			state = RendererMemoryGrowthState{
				LastPrivateBytes: process.PrivateBytes,
				BaselineBytes: process.PrivateBytes,
				InitialPrivateBytes: process.PrivateBytes,
				Samples: 1,
				FirstSampleAt: at,
				LastSampleAt: at,
			}
		} else {
			delta = int64(process.PrivateBytes) - int64(state.LastPrivateBytes)
			state.Samples++
			if delta > 0 {
				if state.PositiveDeltaStreak == 0 {
					state.GrowthStartedAt = at
					state.BaselineBytes = state.LastPrivateBytes
				}
				state.PositiveDeltaStreak++
			} else {
				state.PositiveDeltaStreak = 0
				state.GrowthStartedAt = time.Time{}
				state.BaselineBytes = process.PrivateBytes
			}
			state.LastPrivateBytes = process.PrivateBytes
			state.LastSampleAt = at
		}
		state.History = append(state.History, RendererMemorySample{At: at, PrivateBytes: process.PrivateBytes, DeltaBytes: delta})
		if len(state.History) > 720 {
			state.History = append([]RendererMemorySample(nil), state.History[len(state.History)-720:]...)
		}
		netGrowth := int64(process.PrivateBytes) - int64(state.BaselineBytes)
		growthSinceStart := int64(process.PrivateBytes) - int64(state.InitialPrivateBytes)
		duration := time.Duration(0)
		if !state.GrowthStartedAt.IsZero() { duration = at.Sub(state.GrowthStartedAt) }
		// Require a sustained sequence, meaningful net growth and at least
		// 30 seconds of evidence. A single spike or peak cannot qualify.
		state.Sustained = state.Samples >= 8 &&
			state.PositiveDeltaStreak >= 6 &&
			netGrowth >= 32<<20 &&
			duration >= 30*time.Second
		s.rendererMemoryGrowth[process.PID] = state
		out = append(out, RendererMemoryGrowthSnapshot{
			PID: process.PID,
			ParentPID: process.ParentPID,
			PrivateBytes: process.PrivateBytes,
			InitialPrivateBytes: state.InitialPrivateBytes,
			GrowthSinceStartBytes: growthSinceStart,
			BaselineBytes: state.BaselineBytes,
			NetGrowthBytes: netGrowth,
			DeltaBytes: delta,
			Samples: state.Samples,
			PositiveDeltaStreak: state.PositiveDeltaStreak,
			DurationSeconds: duration.Seconds(),
			FirstSampleAt: state.FirstSampleAt,
			GrowthStartedAt: state.GrowthStartedAt,
			Sustained: state.Sustained,
		})
	}
	// Retain absent PIDs briefly for historical output, then discard their
	// state so a later process cannot inherit an old PID's trend.
	for pid, state := range s.rendererMemoryGrowth {
		if _, ok := seen[pid]; ok {
			continue
		}
		if at.Sub(state.LastSampleAt) > 30*time.Second {
			delete(s.rendererMemoryGrowth, pid)
		}
	}
	return out
}
