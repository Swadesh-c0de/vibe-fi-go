package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"vibe-fi/internal/config"
	"vibe-fi/internal/eventbus"
	"vibe-fi/internal/integration/mpris"
	"vibe-fi/internal/player"
	"vibe-fi/internal/service/library"
	"vibe-fi/internal/service/lyrics"
	"vibe-fi/internal/service/playlist"
	"vibe-fi/internal/service/search"
	"vibe-fi/internal/tui/components"
	"vibe-fi/internal/tui/theme"
	"vibe-fi/internal/tui/views"
	"vibe-fi/internal/tui/visualizer"
	"vibe-fi/internal/utils/stringutil"
)

// AppModel is the central Bubble Tea application state model.
type AppModel struct {
	Player          player.AudioPlayer
	Library         *library.Library
	PlaylistManager *playlist.PlaylistManager
	LyricsManager   *lyrics.LyricsManager
	Visualizer      *visualizer.Visualizer
	MprisServer     *mpris.Server
	PrepareStream   func(context.Context) (string, error)
	EventBus        *eventbus.Bus

	Mode          components.ViewMode
	Width         int
	Height        int
	Theme         theme.Theme
	Styles        theme.Styles
	StatusMessage string
	Autoplay      bool

	renderPlayer       playerView
	sessionTrackLoaded bool
	requestID          uint64
	requestCancel      context.CancelFunc
	statusID           uint64
	cachedPlayback     *cachedPlayback

	CurrentPath  string
	LibraryItems []library.LibraryItem

	SearchQuery   string
	SearchResults []search.SearchResult

	Playlists             []playlist.Playlist
	PlaylistSongs         []playlist.PlaylistSong
	CurrentPlaylistName   string
	PreviewSongs          []playlist.PlaylistSong
	IsPlayingFromPlaylist bool
	PlayingPlaylistName   string

	PlayQueue  []playlist.PlaylistSong
	QueueIndex int

	SelectionIndex int
	ScrollOffset   int

	LyricsData         lyrics.LyricsData
	LyricsLoading      bool
	AnimFrame          int
	LyricsScrollOffset int
	LyricsAutoScroll   bool
	LyricsRequestID    uint64
	CurrentLyricsTitle string
	LastPlayedPath     string

	// Modals & Overlays
	ShowConfirmQuit      bool
	ConfirmQuitSelection int // 0: YES, 1: NO

	ShowConfirmDialog      bool
	ConfirmDialogTitle     string
	ConfirmDialogPrompt    string
	ConfirmDialogSelection int // 0: YES, 1: NO
	ConfirmDialogCallback  func() tea.Cmd

	ShowInputPrompt     bool
	InputPromptTitle    string
	InputPromptText     string
	InputPromptCallback func(text string) tea.Cmd

	ShowHelpModal  bool
	PlaybackLayout views.PlaybackLayout

	// In-view live filtering
	FilterMode     bool
	FilterQuery    string
	libraryFilter  filteredList[library.LibraryItem]
	playlistFilter filteredList[playlist.Playlist]
	songFilter     filteredList[playlist.PlaylistSong]
	queueFilter    filteredList[playlist.PlaylistSong]

	SongToMoveIndex  int
	SongToMoveOrigin string
	SongToAdd        playlist.PlaylistSong
	PreviousMode     *components.ViewMode

	Quitting bool
}

// NewAppModel creates a fully initialized AppModel.
func NewAppModel(p player.AudioPlayer) *AppModel {
	theme.InitThemes(config.GetVibeDir())
	th := theme.GetTheme(config.DefaultTheme)
	st, _ := config.LoadState()
	if st.Theme != "" {
		th = theme.GetTheme(st.Theme)
	}

	if p != nil {
		_ = p.SetVolume(st.Volume)
	}

	pm := playlist.NewPlaylistManager()
	pls := pm.ListPlaylists()

	lib := library.NewLibrary()
	homeDir := lib.GetHomeMusicDir()
	items, _ := lib.ListDirectory(homeDir)

	return &AppModel{
		Player:               p,
		Library:              lib,
		PlaylistManager:      pm,
		Playlists:            pls,
		LyricsManager:        lyrics.NewLyricsManager(),
		Visualizer:           visualizer.NewVisualizer(),
		EventBus:             eventbus.New(),
		Mode:                 components.ViewModeIntro,
		Theme:                th,
		Styles:               theme.MakeStyles(th),
		CurrentPath:          homeDir,
		LibraryItems:         items,
		QueueIndex:           -1,
		PlaybackLayout:       views.LayoutSplit,
		Autoplay:             st.Autoplay,
		LyricsAutoScroll:     true,
		ConfirmQuitSelection: 1, // Default NO
		LastPlayedPath:       st.Path,
		CurrentLyricsTitle:   st.Title,
	}
}

// Init triggers initial commands and starts the playback polling loop.
func (m *AppModel) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.tickCmd(),
	}

	// Start playback from arguments after the integrations have subscribed to events.
	if m.Mode == components.ViewModePlayback && m.QueueIndex >= 0 && m.QueueIndex < len(m.PlayQueue) {
		first := m.PlayQueue[m.QueueIndex]
		cmds = append(cmds, m.StartTrackPlayback(first.Title, first.URL, first.Duration, first.Artist))
	}

	return tea.Batch(cmds...)
}

func (m *AppModel) tickCmd() tea.Cmd {
	interval := 150 * time.Millisecond
	if m.Mode == components.ViewModePlayback &&
		(m.LyricsLoading || (m.PlaybackLayout != views.LayoutFullLyrics &&
			(m.Player.IsPlaying() || m.Player.IsLoading() || m.Player.IsBuffering()))) {
		interval = 16 * time.Millisecond
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

func (m *AppModel) statusClearCmd() tea.Cmd {
	id := m.statusID
	return tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
		return ClearStatusMsg{ID: id}
	})
}

// ShowStatus displays a temporary alert for 3 seconds.
func (m *AppModel) ShowStatus(msg string) tea.Cmd {
	m.statusID++
	m.StatusMessage = msg
	return m.statusClearCmd()
}

// SetMode switches active view and resets selection.
func (m *AppModel) SetMode(newMode components.ViewMode) {
	if newMode != m.Mode {
		m.cancelRequest()
	}
	m.Mode = newMode
	m.SelectionIndex = 0
	m.ScrollOffset = 0
	m.FilterMode = false
	m.FilterQuery = ""
	if m.Mode == components.ViewModePlaylistBrowser {
		m.Playlists = m.PlaylistManager.ListPlaylists()
		m.updatePreviewSongs()
	}
}

func (m *AppModel) currentTrackForPlaylist() (playlist.PlaylistSong, bool) {
	if m.QueueIndex >= 0 && m.QueueIndex < len(m.PlayQueue) {
		song := m.PlayQueue[m.QueueIndex]
		if song.Title != "" || song.URL != "" {
			return song, true
		}
	}
	if m.LastPlayedPath != "" {
		title := m.CurrentLyricsTitle
		if title == "" {
			title = filepath.Base(m.LastPlayedPath)
		}
		dur := ""
		if m.Player != nil && m.Player.Duration() > 0 {
			dur = stringutil.FormatDuration(m.Player.Duration())
		}
		return playlist.PlaylistSong{
			Title:    title,
			URL:      m.LastPlayedPath,
			Duration: dur,
		}, true
	}
	return playlist.PlaylistSong{}, false
}

func (m *AppModel) savePreferences() {
	m.persistState(false)
}

func (m *AppModel) saveCurrentState() {
	m.persistState(m.sessionTrackLoaded)
}

func (m *AppModel) persistState(saveTrack bool) {
	volume := config.DefaultState().Volume
	var position float64
	if m.Player != nil {
		volume = m.Player.Volume()
		if saveTrack {
			position = m.Player.Position()
		}
	}
	themeName := m.Theme.Name
	if themeName == "" {
		themeName = config.DefaultTheme
	}
	_ = config.UpdateState(func(st *config.SessionState) {
		st.Volume = volume
		st.Theme = themeName
		st.Autoplay = m.Autoplay
		if saveTrack {
			st.Path = m.LastPlayedPath
			st.Title = m.CurrentLyricsTitle
			st.Position = position
			st.Index = m.QueueIndex
			st.Playlist = ""
			if m.IsPlayingFromPlaylist {
				st.Playlist = m.PlayingPlaylistName
			}
		}
	})
}

// LoadState restores saved session settings.
func (m *AppModel) LoadState() tea.Cmd {
	m.cancelRequest()
	st, err := config.LoadState()
	if err != nil {
		return m.ShowStatus("No saved session found.")
	}

	if st.Theme != "" {
		m.Theme = theme.GetTheme(st.Theme)
		m.Styles = theme.MakeStyles(m.Theme)
	}
	m.Autoplay = st.Autoplay
	if m.Player != nil {
		_ = m.Player.SetVolume(st.Volume)
	}

	if st.Path == "" {
		return m.ShowStatus("No previous track found in session.")
	}
	return m.withStreamHelper(st.Path, func() tea.Cmd { return m.restoreTrack(st) })
}

func (m *AppModel) restoreTrack(st config.SessionState) tea.Cmd {
	if err := m.loadTrack(st.Title, st.Path, st.Position); err != nil {
		return m.ShowStatus("Resume failed: " + err.Error())
	}

	m.sessionTrackLoaded = true
	m.LastPlayedPath = st.Path
	m.CurrentLyricsTitle = st.Title
	m.LyricsScrollOffset = 0
	m.LyricsAutoScroll = true
	song := playlist.PlaylistSong{Title: st.Title, URL: st.Path}
	m.PlayQueue = []playlist.PlaylistSong{song}
	m.QueueIndex = 0
	m.IsPlayingFromPlaylist = false
	m.PlayingPlaylistName = ""
	if st.Playlist != "" {
		queue := m.PlaylistManager.GetPlaylistSongs(st.Playlist)
		// The playlist may have been reordered or edited since this session.
		for i, entry := range queue {
			if entry.URL == st.Path {
				m.PlayQueue = queue
				m.QueueIndex = i
				m.IsPlayingFromPlaylist = true
				m.PlayingPlaylistName = st.Playlist
				song = entry
				break
			}
		}
	}

	duration := stringutil.ParseDuration(song.Duration)
	if m.EventBus != nil {
		m.EventBus.Publish(eventbus.EventTrackStarted, eventbus.TrackStartedEvent{
			Title: st.Title, Artist: song.Artist, URL: st.Path, Duration: duration, Playlist: m.PlayingPlaylistName,
		})
		m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StatePlaying})
	}
	m.SetMode(components.ViewModePlayback)
	m.prefetchUpcomingTracks()
	return tea.Batch(m.ShowStatus("Resuming session..."), m.fetchLyricsCmd(st.Title, st.Path, duration, song.Artist))
}

// Update processes incoming messages and keyboard events.
func (m *AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.Width = msg.Width
		m.Height = msg.Height
		return m, nil

	case TickMsg:
		if m.Quitting {
			return m, nil
		}
		for _, event := range m.Player.PollEvents() {
			if event.Type == player.EventFileLoaded || event.Type == player.EventStartFile {
				m.renderPlayer.metadataUntil = time.Time{}
			}
		}

		// Background prefetch next track in queue as current track nears completion (>75% or <25s remaining)
		if len(m.PlayQueue) > 1 && m.Player.IsPlaying() {
			pos := m.Player.Position()
			dur := m.Player.Duration()
			if dur > 0 && (dur-pos < 25 || pos/dur > 0.75) {
				m.prefetchUpcomingTracks()
			}
		}

		// Natural EOF check for autoplay
		if m.Player.ConsumeTrackFinished() {
			if m.Autoplay {
				nextCmd := m.playNext()
				return m, tea.Batch(nextCmd, m.tickCmd())
			} else {
				if m.EventBus != nil {
					m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StateStopped})
				}
			}
		}

		if m.Player.ConsumePlaybackError() {
			if m.retryCachedPlayback() {
				return m, tea.Batch(m.ShowStatus("Retrying from the source URL..."), m.tickCmd())
			}
			if m.EventBus != nil {
				m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StateStopped})
			}
			errStr := m.Player.GetLastError()
			if errStr == "" {
				errStr = "Playback error occurred"
			}
			statusCmd := m.ShowStatus("[error] " + errStr)
			return m, tea.Batch(statusCmd, m.tickCmd())
		}

		m.AnimFrame++
		return m, m.tickCmd()

	case ClearStatusMsg:
		if msg.ID == m.statusID {
			m.StatusMessage = ""
		}
		return m, nil

	case LyricsFetchedMsg:
		if msg.RequestID == m.LyricsRequestID {
			m.LyricsData = msg.Data
			m.LyricsLoading = false
		}
		return m, nil

	case SearchResultsMsg:
		if !m.finishRequest(msg.RequestID) {
			return m, nil
		}
		if msg.Err != nil {
			return m, m.ShowStatus("Search failed: " + msg.Err.Error())
		}
		m.SearchResults = msg.Results
		m.SetMode(components.ViewModeSearchResults)
		return m, nil

	case StreamResolvedMsg:
		if !m.finishRequest(msg.RequestID) {
			return m, nil
		}
		if msg.Err != nil {
			return m, m.ShowStatus(msg.Err.Error())
		}
		if msg.Info.StreamURL == "" {
			return m, m.ShowStatus("Failed to resolve stream URL.")
		}
		displayTitle := msg.Info.Title
		if msg.Info.Artist != "" && !strings.Contains(displayTitle, " - ") {
			displayTitle = msg.Info.Artist + " - " + displayTitle
		}
		if displayTitle == "" {
			displayTitle = msg.URL
		}
		m.IsPlayingFromPlaylist = false
		m.PlayingPlaylistName = ""
		song := playlist.PlaylistSong{
			Title: displayTitle, URL: msg.URL, Duration: stringutil.FormatDuration(msg.Info.Duration), Artist: msg.Info.Artist,
		}
		m.PlayQueue = []playlist.PlaylistSong{song}
		m.QueueIndex = 0
		m.SetMode(components.ViewModePlayback)
		statusCmd := m.ShowStatus("Playing: " + displayTitle)
		playCmd := m.StartTrackPlayback(song.Title, song.URL, song.Duration, song.Artist)
		return m, tea.Batch(statusCmd, playCmd)

	case streamHelperReadyMsg:
		if !m.finishRequest(msg.requestID) {
			return m, nil
		}
		if msg.err != nil {
			return m, m.ShowStatus(msg.err.Error())
		}
		return m, msg.play()

	case UpdateDiscoveredMsg:
		return m, m.ShowStatus(fmt.Sprintf("Update %s available. Rerun the installer or see GitHub Releases.", msg.Version))

	case StatusMsg:
		return m, m.ShowStatus(msg.Message)

	case RestoreSessionMsg:
		return m, m.LoadState()

	case MprisActionMsg:
		return m, m.handleMprisAction(msg.Action)

	case tea.KeyMsg:
		// Modal Key Handling
		if m.ShowConfirmQuit {
			return m, m.handleConfirmQuitKey(msg)
		}
		if m.ShowConfirmDialog {
			return m, m.handleConfirmDialogKey(msg)
		}
		if m.ShowInputPrompt {
			return m, m.handleInputPromptKey(msg)
		}
		if m.ShowHelpModal {
			m.ShowHelpModal = false
			return m, nil
		}

		// View Key Handling
		return m, m.handleKey(msg)
	}

	return m, nil
}

func (m *AppModel) handleMprisAction(action MprisAction) tea.Cmd {
	switch action {
	case MprisPlayPause:
		_ = m.Player.TogglePause()
		if m.EventBus != nil {
			st := eventbus.StatePlaying
			if m.Player.IsPaused() {
				st = eventbus.StatePaused
			}
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: st})
		}
	case MprisPlay:
		_ = m.Player.Play()
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StatePlaying})
		}
	case MprisPause:
		_ = m.Player.Pause()
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StatePaused})
		}
	case MprisNext:
		return m.playNext()
	case MprisPrevious:
		return m.playPrevious()
	case MprisStop:
		_ = m.Player.Stop()
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StateStopped})
		}
	}
	return nil
}

func (m *AppModel) handleConfirmQuitKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "left", "right", "h", "l", "tab":
		m.ConfirmQuitSelection = 1 - m.ConfirmQuitSelection
	case "enter":
		if m.ConfirmQuitSelection == 0 { // YES
			m.saveCurrentState()
			_ = m.Player.Stop()
			if m.EventBus != nil {
				m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StateStopped})
			}
			m.Quitting = true
			return tea.Quit
		}
		m.ShowConfirmQuit = false
	case "esc", "n", "N":
		m.ShowConfirmQuit = false
	case "y", "Y":
		m.saveCurrentState()
		_ = m.Player.Stop()
		if m.EventBus != nil {
			m.EventBus.Publish(eventbus.EventPlaybackStateChanged, eventbus.PlaybackStateChangedEvent{State: eventbus.StateStopped})
		}
		m.Quitting = true
		return tea.Quit
	}
	return nil
}

func (m *AppModel) handleConfirmDialogKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "left", "right", "h", "l", "tab":
		m.ConfirmDialogSelection = 1 - m.ConfirmDialogSelection
	case "enter":
		if m.ConfirmDialogSelection == 0 { // YES
			m.ShowConfirmDialog = false
			if m.ConfirmDialogCallback != nil {
				cb := m.ConfirmDialogCallback
				m.ConfirmDialogCallback = nil
				return cb()
			}
			return nil
		}
		m.ShowConfirmDialog = false
		m.ConfirmDialogCallback = nil
	case "esc", "n", "N":
		m.ShowConfirmDialog = false
		m.ConfirmDialogCallback = nil
	case "y", "Y":
		m.ShowConfirmDialog = false
		if m.ConfirmDialogCallback != nil {
			cb := m.ConfirmDialogCallback
			m.ConfirmDialogCallback = nil
			return cb()
		}
	}
	return nil
}

func (m *AppModel) handleInputPromptKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.ShowInputPrompt = false
		m.InputPromptText = ""
	case "enter":
		text := strings.TrimSpace(m.InputPromptText)
		m.ShowInputPrompt = false
		m.InputPromptText = ""
		if m.InputPromptCallback != nil {
			return m.InputPromptCallback(text)
		}
	case "backspace":
		if len(m.InputPromptText) > 0 {
			m.InputPromptText = stringutil.TrimLastRune(m.InputPromptText)
		}
	default:
		if len(msg.Runes) > 0 {
			m.InputPromptText += string(msg.Runes)
		}
	}
	return nil
}

// View computes the final terminal display frame.
func (m *AppModel) View() string {
	m.renderPlayer.nextFrame(m.Player)
	viewPlayer := &m.renderPlayer
	if m.Width == 0 || m.Height == 0 {
		return ""
	}

	if m.Quitting {
		return ""
	}

	// Active Modal Overlays
	if m.ShowConfirmQuit {
		return components.RenderConfirmQuit(m.Width, m.Height, m.ConfirmQuitSelection, m.Styles)
	}
	if m.ShowConfirmDialog {
		return components.RenderConfirmDialog(m.Width, m.Height, m.ConfirmDialogTitle, m.ConfirmDialogPrompt, m.ConfirmDialogSelection, m.Styles)
	}
	if m.ShowInputPrompt {
		return components.RenderInputPrompt(m.Width, m.Height, m.InputPromptTitle, m.InputPromptText, m.Styles)
	}
	if m.ShowHelpModal {
		return components.RenderHelpModal(m.Width, m.Height, m.Styles)
	}

	// Intro view has no audio playback active and renders full-screen without status or help bars
	if m.Mode == components.ViewModeIntro {
		introState := views.IntroViewState{
			SelectedIndex: m.SelectionIndex,
			ResumeTitle:   m.CurrentLyricsTitle,
			PlaylistCount: len(m.Playlists),
			Theme:         m.Theme,
			StatusMessage: m.StatusMessage,
		}
		if introState.ResumeTitle == "" && m.LastPlayedPath != "" {
			introState.ResumeTitle = m.LastPlayedPath
		}
		return views.RenderIntroState(m.Width, m.Height, introState, m.Styles)
	}

	// Layout breakdown:
	// statusH = 5
	// helpH   = 3
	// mainH   = height - statusH - helpH
	statusH := 5
	helpH := 3
	mainH := m.Height - statusH - helpH
	if mainH < 6 {
		mainH = 6
	}

	var mainView string
	switch m.Mode {
	case components.ViewModePlayback:
		pbState := views.PlaybackViewState{
			Layout:        m.PlaybackLayout,
			LyricsData:    m.LyricsData,
			LyricsLoading: m.LyricsLoading,
			AnimFrame:     m.AnimFrame,
			ScrollOffset:  m.LyricsScrollOffset,
			AutoScroll:    m.LyricsAutoScroll,
		}
		mainView = views.RenderPlaybackState(m.Width, mainH, &pbState, viewPlayer, m.Visualizer, m.Styles)
		m.LyricsScrollOffset = pbState.ScrollOffset
		m.LyricsAutoScroll = pbState.AutoScroll

	case components.ViewModeLibrary:
		libState := views.LibraryViewState{
			CurrentPath:   m.CurrentPath,
			Items:         m.getFilteredLibraryItems(),
			SelectedIndex: m.SelectionIndex,
			ScrollOffset:  m.ScrollOffset,
			FilterQuery:   m.FilterQuery,
		}
		mainView = views.RenderLibraryState(m.Width, mainH, libState, m.Styles)

	case components.ViewModeSearchInput:
		mainView = views.RenderSearchInput(m.Width, mainH, m.SearchQuery, m.Styles)

	case components.ViewModeSearchResults:
		searchState := views.SearchResultsState{
			Results:       m.SearchResults,
			SelectedIndex: m.SelectionIndex,
			ScrollOffset:  m.ScrollOffset,
		}
		mainView = views.RenderSearchResultsState(m.Width, mainH, searchState, m.Styles)

	case components.ViewModePlaylistBrowser:
		browserState := views.PlaylistBrowserState{
			Playlists:     m.getFilteredPlaylists(),
			PreviewSongs:  m.PreviewSongs,
			SelectedIndex: m.SelectionIndex,
			ScrollOffset:  m.ScrollOffset,
			FilterQuery:   m.FilterQuery,
		}
		mainView = views.RenderPlaylistsBrowserState(m.Width, mainH, browserState, m.Styles)

	case components.ViewModePlaylistView:
		songsState := views.PlaylistSongsState{
			PlaylistName:  m.CurrentPlaylistName,
			Songs:         m.getFilteredPlaylistSongs(),
			SelectedIndex: m.SelectionIndex,
			ScrollOffset:  m.ScrollOffset,
			FilterQuery:   m.FilterQuery,
		}
		mainView = views.RenderPlaylistSongsState(m.Width, mainH, songsState, m.Styles)

	case components.ViewModePlaylistSelectAdd:
		mainView = views.RenderPlaylistSelectDialog(m.Width, mainH, false, m.Playlists, m.SelectionIndex, m.ScrollOffset, m.Styles)

	case components.ViewModePlaylistSelectMove:
		mainView = views.RenderPlaylistSelectDialog(m.Width, mainH, true, m.Playlists, m.SelectionIndex, m.ScrollOffset, m.Styles)

	case components.ViewModeQueue:
		queueState := views.QueueViewState{
			Queue:         m.getFilteredQueue(),
			QueueIndex:    m.visibleQueueIndex(),
			SelectedIndex: m.SelectionIndex,
			ScrollOffset:  m.ScrollOffset,
			FilterQuery:   m.FilterQuery,
		}
		mainView = views.RenderQueueState(m.Width, mainH, queueState, m.Styles)

	case components.ViewModeLyrics:
		var newOffset int
		var newAutoScroll bool
		mainView, newOffset, newAutoScroll = views.RenderFullscreenLyricsView(m.Width, mainH, viewPlayer, m.LyricsData, m.LyricsLoading, m.AnimFrame, m.LyricsScrollOffset, m.LyricsAutoScroll, m.Styles)
		m.LyricsScrollOffset = newOffset
		m.LyricsAutoScroll = newAutoScroll
	}

	statusBar := components.RenderStatusBar(m.Width, viewPlayer, m.Styles)
	helpBar := components.RenderHelpBar(m.Width, m.Mode, m.StatusMessage, m.Autoplay, m.Styles)

	return mainView + "\n" + statusBar + "\n" + helpBar
}

func (m *AppModel) prefetchUpcomingTracks() {
	if len(m.PlayQueue) <= 1 {
		return
	}
	nextIdx := m.QueueIndex + 1
	if nextIdx >= len(m.PlayQueue) {
		if m.Autoplay {
			nextIdx = 0
		} else {
			return
		}
	}
	if nextIdx < len(m.PlayQueue) {
		nextSong := m.PlayQueue[nextIdx]
		if stringutil.IsURL(nextSong.URL) {
			search.DefaultStreamCache.PreFetch(nextSong.URL)
		}
	}
}
