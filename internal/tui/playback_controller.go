package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"vibe-fi/internal/eventbus"
	"vibe-fi/internal/service/lyrics"
	"vibe-fi/internal/service/search"
	"vibe-fi/internal/tui/components"
	"vibe-fi/internal/tui/theme"
	"vibe-fi/internal/tui/views"
	"vibe-fi/internal/utils/stringutil"
)

// StartTrackPlayback loads and plays a track, publishing domain events and requesting lyrics.
func (m *AppModel) StartTrackPlayback(title, url, duration, artistHint string) tea.Cmd {
	m.cancelRequest()
	return m.withStreamHelper(url, func() tea.Cmd { return m.startTrack(title, url, duration, artistHint) })
}

func (m *AppModel) startTrack(title, url, duration, artistHint string) tea.Cmd {
	if err := m.loadTrack(title, url, 0); err != nil {
		return m.ShowStatus("Playback failed: " + err.Error())
	}
	m.sessionTrackLoaded = true
	m.LastPlayedPath = url
	m.LyricsScrollOffset = 0
	m.LyricsAutoScroll = true
	m.CurrentLyricsTitle = title

	m.prefetchUpcomingTracks()

	durSec := stringutil.ParseDuration(duration)

	if m.EventBus != nil {
		m.EventBus.Publish(eventbus.EventTrackStarted, eventbus.TrackStartedEvent{
			Title:    title,
			Artist:   artistHint,
			URL:      url,
			Duration: durSec,
			Playlist: m.PlayingPlaylistName,
		})
		m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{
			State: eventbus.StatePlaying,
		})
	}

	m.saveCurrentState()
	return m.fetchLyricsCmd(title, url, durSec, artistHint)
}

type cachedPlayback struct {
	title, source, stream string
	position              float64
}

func (m *AppModel) loadTrack(title, source string, position float64) error {
	m.cachedPlayback = nil
	if cached, ok := search.DefaultStreamCache.Get(source); ok && cached.StreamURL != source {
		if err := m.playPath(title, cached.StreamURL, position); err == nil {
			m.cachedPlayback = &cachedPlayback{title: title, source: source, stream: cached.StreamURL, position: position}
			return nil
		}
		search.DefaultStreamCache.Invalidate(source, cached.StreamURL)
	}
	return m.playPath(title, source, position)
}

func (m *AppModel) playPath(title, path string, position float64) error {
	if err := m.Player.LoadAt(path, "replace", position); err != nil {
		return err
	}
	m.renderPlayer.metadataUntil = time.Time{}
	_ = m.Player.SetProperty("force-media-title", title)
	return m.Player.Play()
}

func (m *AppModel) retryCachedPlayback() bool {
	attempt := m.cachedPlayback
	if attempt == nil {
		return false
	}
	m.cachedPlayback = nil
	search.DefaultStreamCache.Invalidate(attempt.source, attempt.stream)
	return m.playPath(attempt.title, attempt.source, attempt.position) == nil
}

func (m *AppModel) fetchLyricsCmd(title, filePath string, duration float64, artistHint string) tea.Cmd {
	m.LyricsRequestID++
	reqID := m.LyricsRequestID
	m.LyricsLoading = true
	m.LyricsData = lyrics.LyricsData{}
	mgr := m.LyricsManager

	return func() tea.Msg {
		cleanArtistHint := strings.TrimSpace(artistHint)
		cleanArtistHint = strings.TrimSuffix(cleanArtistHint, " - Topic")
		cleanArtistHint = strings.TrimSuffix(cleanArtistHint, " - topic")

		artist, track := stringutil.CleanTrackTitle(title)
		if cleanArtistHint != "" && artist == "" {
			artist = cleanArtistHint
		}
		data, err := mgr.FetchLyricsWithFile(filePath, artist, track, duration)
		return LyricsFetchedMsg{
			RequestID: reqID,
			Title:     title,
			Artist:    artist,
			Data:      data,
			Err:       err,
		}
	}
}

func (m *AppModel) playNext() tea.Cmd {
	if len(m.PlayQueue) == 0 {
		return nil
	}
	nextIdx := m.QueueIndex + 1
	if nextIdx >= len(m.PlayQueue) {
		if m.Autoplay {
			nextIdx = 0
		} else {
			return nil
		}
	}
	m.QueueIndex = nextIdx
	song := m.PlayQueue[m.QueueIndex]

	statusCmd := m.ShowStatus("Playing: " + song.Title)
	artistHint := song.Artist
	if artistHint == "" {
		artistHint = m.PlayingPlaylistName
	}
	playCmd := m.StartTrackPlayback(song.Title, song.URL, song.Duration, artistHint)
	return tea.Batch(statusCmd, playCmd)
}

func (m *AppModel) playPrevious() tea.Cmd {
	if len(m.PlayQueue) == 0 {
		return nil
	}
	prevIdx := m.QueueIndex - 1
	if prevIdx < 0 {
		if m.Autoplay {
			prevIdx = len(m.PlayQueue) - 1
		} else {
			prevIdx = 0
		}
	}
	m.QueueIndex = prevIdx
	song := m.PlayQueue[m.QueueIndex]

	statusCmd := m.ShowStatus("Playing: " + song.Title)
	artistHint := song.Artist
	if artistHint == "" {
		artistHint = m.PlayingPlaylistName
	}
	playCmd := m.StartTrackPlayback(song.Title, song.URL, song.Duration, artistHint)
	return tea.Batch(statusCmd, playCmd)
}

// handlePlaybackKey processes keyboard shortcuts when in playback view.
func (m *AppModel) handlePlaybackKey(keyStr string) tea.Cmd {
	switch keyStr {
	case "esc":
		if !m.hasActivePlayback() {
			m.SetMode(components.ViewModeIntro)
			return nil
		}
		m.ShowConfirmQuit = true
		m.ConfirmQuitSelection = 1
		return nil
	case "q", "Q":
		m.ShowConfirmQuit = true
		m.ConfirmQuitSelection = 1
		return nil

	case " ":
		_ = m.Player.TogglePause()
		if m.EventBus != nil {
			st := eventbus.StatePlaying
			if m.Player.IsPaused() {
				st = eventbus.StatePaused
			}
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: st})
		}
		return nil

	case "l", "L":
		m.SetMode(components.ViewModeLibrary)
		return nil

	case "s", "S":
		if len(m.SearchResults) > 0 {
			m.SetMode(components.ViewModeSearchResults)
			return nil
		}
		m.SearchQuery = ""
		m.SetMode(components.ViewModeSearchInput)
		return nil

	case "p", "P":
		m.Playlists = m.PlaylistManager.ListPlaylists()
		m.SetMode(components.ViewModePlaylistBrowser)
		return nil

	case "c", "C":
		m.SetMode(components.ViewModeQueue)
		return nil

	case "r", "R":
		if m.LastPlayedPath == "" {
			return nil
		}
		m.cancelRequest()
		path, title := m.LastPlayedPath, m.CurrentLyricsTitle
		return m.withStreamHelper(path, func() tea.Cmd {
			if err := m.loadTrack(title, path, 0); err != nil {
				return m.ShowStatus("Replay failed: " + err.Error())
			}
			if m.EventBus != nil {
				m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StatePlaying})
			}
			m.sessionTrackLoaded = true
			m.LyricsScrollOffset = 0
			m.LyricsAutoScroll = true
			return tea.Batch(m.ShowStatus("Replaying..."), m.fetchLyricsCmd(title, path, 0, ""))
		})

	case "left":
		_ = m.Player.Seek(-5.0)
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventSeeked, eventbus.SeekedEvent{PositionSeconds: m.Player.Position()})
		}
		return nil

	case "right":
		_ = m.Player.Seek(5.0)
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventSeeked, eventbus.SeekedEvent{PositionSeconds: m.Player.Position()})
		}
		return nil

	case "+", "=":
		newVol := m.Player.Volume() + 5
		_ = m.Player.SetVolume(newVol)
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventVolumeChanged, eventbus.VolumeChangedEvent{Volume: m.Player.Volume()})
		}
		m.savePreferences()
		return nil

	case "-", "_":
		newVol := m.Player.Volume() - 5
		_ = m.Player.SetVolume(newVol)
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventVolumeChanged, eventbus.VolumeChangedEvent{Volume: m.Player.Volume()})
		}
		m.savePreferences()
		return nil

	case "a", "A":
		if song, ok := m.currentTrackForPlaylist(); ok {
			m.SongToAdd = song
			prev := m.Mode
			m.PreviousMode = &prev
			m.Playlists = m.PlaylistManager.ListPlaylists()
			m.SetMode(components.ViewModePlaylistSelectAdd)
			return nil
		}
		return m.ShowStatus("No track currently playing.")

	case "y", "Y":
		m.LyricsAutoScroll = !m.LyricsAutoScroll
		if m.LyricsAutoScroll {
			return m.ShowStatus("Lyrics Auto-Scroll: ON")
		}
		return m.ShowStatus("Lyrics Auto-Scroll: OFF")

	case "o", "O":
		m.Autoplay = !m.Autoplay
		m.savePreferences()
		autoStr := "OFF"
		if m.Autoplay {
			autoStr = "ON"
		}
		return m.ShowStatus("Autoplay: " + autoStr)

	case "v", "V":
		switch m.PlaybackLayout {
		case views.LayoutSplit:
			m.PlaybackLayout = views.LayoutFullVisualizer
			return m.ShowStatus("Layout: Cinema Visualizer")
		case views.LayoutFullVisualizer:
			m.PlaybackLayout = views.LayoutFullLyrics
			return m.ShowStatus("Layout: Fullscreen Lyrics")
		default:
			m.PlaybackLayout = views.LayoutSplit
			return m.ShowStatus("Layout: Split (Visualizer + Lyrics)")
		}

	case "t", "T":
		m.Theme = theme.CycleTheme(m.Theme.Name)
		m.Styles = theme.MakeStyles(m.Theme)
		m.savePreferences()
		return m.ShowStatus("Theme: " + m.Theme.Name)

	case "u", "U":
		m.cancelRequest()
		m.ShowInputPrompt = true
		m.InputPromptTitle = "Paste YouTube URL"
		m.InputPromptText = ""
		m.InputPromptCallback = func(text string) tea.Cmd {
			text = strings.TrimSpace(text)
			if text == "" {
				return nil
			}
			if !stringutil.IsURL(text) {
				return m.ShowStatus("Enter an HTTP or HTTPS URL.")
			}
			statusCmd := m.ShowStatus("Resolving stream URL...")
			resolveCmd := m.resolveStreamCmd(text)
			return tea.Batch(statusCmd, resolveCmd)
		}
		return nil

	case ">", ".", "n", "N":
		return m.playNext()

	case "<", ",", "b", "B":
		return m.playPrevious()

	case "up", "k":
		if m.LyricsScrollOffset > 0 {
			m.LyricsScrollOffset--
		}
		m.LyricsAutoScroll = false
		return nil

	case "down", "j":
		m.LyricsScrollOffset++
		m.LyricsAutoScroll = false
		return nil
	}

	return nil
}
