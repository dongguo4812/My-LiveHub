const startedAt = Date.now()
const track = {
  id: 'memory-test-track',
  source_id: 'tx',
  lx_source_key: 'tx',
  title: 'Renderer Memory Test',
  artist: 'My-LiveHub',
  album: 'Diagnostic',
  cover_url: '',
  duration_ms: 600_000,
  qualities: [],
}
const lyrics = Array.from({ length: 300 }, (_, index) => {
  const seconds = index * 2
  const minutes = Math.floor(seconds / 60)
  const remainder = seconds % 60
  return `[${String(minutes).padStart(2, '0')}:${String(remainder).padStart(2, '0')}.00]Diagnostic lyric line ${index + 1}`
}).join('\n')

function playbackSnapshot() {
  return {
    state: 'playing',
    position_ms: Math.min(600_000, Date.now() - startedAt),
    duration_ms: 600_000,
    resolution_status: 'ready',
    error: '',
    track,
  }
}

export async function GetConfig() {
  return { enabled: true, enabled_search_sources: ['tx'], volume: 0.8 }
}
export async function SetVolume() {}
export async function GetQueue() { return { items: [], current: null } }
export async function GetStatus() { return { lx_runtime_status: 'ready', lx_runtime_error: '' } }
export async function GetCachedPlaybackStatus() { return playbackSnapshot() }
export async function GetPlaybackStatus() { return playbackSnapshot() }
export async function CanPrevious() { return false }
export async function GetPlaylistPlaybackMode() { return 'sequential' }
export async function GetPlaylistPlaybackActive() { return false }
export async function GetLyricsForRequest() { return lyrics }
export function CancelLyrics() {}
export async function SaveConfig() {}
export async function Search() { return { tracks: [], total: 0 } }
export async function SearchPage() { return { tracks: [], total: 0, page: 1, max_page: 0 } }
export async function SearchSourcePage() { return { tracks: [], total: 0, page: 1, max_page: 0 } }
export async function ListPlaylists() { return [] }
export async function AddPlaylistTrack() {}
export async function ClearQueue() {}
export async function Enqueue() {}
export async function MoveQueueItem() {}
export async function Next() {}
export async function Pause() {}
export async function PlayTrackNow() {}
export async function Previous() {}
export async function RemoveQueueItem() {}
export async function Resume() {}
export async function Seek() {}
export async function SetPlaylistPlaybackMode() {}
export async function Stop() {}
