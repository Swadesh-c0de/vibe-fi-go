package tui

import (
	"time"

	"vibe-fi/internal/player"
)

type frameValue[T any] struct {
	value T
	frame uint64
}

func (v *frameValue[T]) get(frame uint64, read func() T) T {
	if v.frame != frame {
		v.frame, v.value = frame, read()
	}
	return v.value
}

// playerView shares player reads across the pane, status bar, and visualizer.
type playerView struct {
	player.AudioPlayer
	frame         uint64
	metadataUntil time.Time
	metadata      map[string]string
	playing       frameValue[bool]
	paused        frameValue[bool]
	idle          frameValue[bool]
	loading       frameValue[bool]
	buffering     frameValue[bool]
	position      frameValue[float64]
	duration      frameValue[float64]
	volume        frameValue[int]
	stats         frameValue[player.AudioLevelStats]
}

func (v *playerView) nextFrame(p player.AudioPlayer) {
	v.AudioPlayer = p
	v.frame++
	if now := time.Now(); !now.Before(v.metadataUntil) {
		clear(v.metadata)
		v.metadataUntil = now.Add(500 * time.Millisecond)
	}
}

func (v *playerView) GetMetadata(key string) string {
	if value, ok := v.metadata[key]; ok {
		return value
	}
	if v.metadata == nil {
		v.metadata = make(map[string]string)
	}
	value := v.AudioPlayer.GetMetadata(key)
	v.metadata[key] = value
	return value
}

func (v *playerView) IsPlaying() bool {
	return v.playing.get(v.frame, v.AudioPlayer.IsPlaying)
}

func (v *playerView) IsPaused() bool {
	return v.paused.get(v.frame, v.AudioPlayer.IsPaused)
}

func (v *playerView) IsIdle() bool {
	return v.idle.get(v.frame, v.AudioPlayer.IsIdle)
}

func (v *playerView) IsLoading() bool {
	return v.loading.get(v.frame, v.AudioPlayer.IsLoading)
}

func (v *playerView) IsBuffering() bool {
	return v.buffering.get(v.frame, v.AudioPlayer.IsBuffering)
}

func (v *playerView) Position() float64 {
	return v.position.get(v.frame, v.AudioPlayer.Position)
}

func (v *playerView) Duration() float64 {
	return v.duration.get(v.frame, v.AudioPlayer.Duration)
}

func (v *playerView) Volume() int {
	return v.volume.get(v.frame, v.AudioPlayer.Volume)
}

func (v *playerView) GetAudioStats() player.AudioLevelStats {
	return v.stats.get(v.frame, v.AudioPlayer.GetAudioStats)
}
