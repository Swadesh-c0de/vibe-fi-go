package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"vibe-fi/internal/service/search"
	"vibe-fi/internal/utils/bottle"
	"vibe-fi/internal/utils/stringutil"
)

func (m *AppModel) beginRequest() (context.Context, uint64) {
	m.cancelRequest()
	ctx, cancel := context.WithCancel(context.Background())
	m.requestID++
	m.requestCancel = cancel
	return ctx, m.requestID
}

func (m *AppModel) cancelRequest() {
	if m.requestCancel != nil {
		m.requestCancel()
		m.requestCancel = nil
	}
}

func (m *AppModel) finishRequest(id uint64) bool {
	if m.requestCancel == nil || id != m.requestID {
		return false
	}
	m.cancelRequest()
	return true
}

func (m *AppModel) searchYoutubeCmd(query string) tea.Cmd {
	ctx, id := m.beginRequest()
	return func() tea.Msg {
		results, err := search.SearchYouTube(ctx, query, 10)
		return SearchResultsMsg{RequestID: id, Query: query, Results: results, Err: err}
	}
}

func (m *AppModel) resolveStreamCmd(source string) tea.Cmd {
	ctx, id := m.beginRequest()
	return func() tea.Msg {
		info, ok := search.DefaultStreamCache.Get(source)
		var err error
		if !ok {
			info, err = search.ResolveStreamInfo(ctx, source)
			if err == nil {
				search.DefaultStreamCache.Set(source, info)
			}
		}
		return StreamResolvedMsg{RequestID: id, URL: source, Info: info, Err: err}
	}
}

type streamHelperReadyMsg struct {
	requestID uint64
	err       error
	play      func() tea.Cmd
}

func (m *AppModel) withStreamHelper(source string, play func() tea.Cmd) tea.Cmd {
	prepare := m.PrepareStream
	if prepare == nil || !stringutil.IsURL(source) || bottle.FindExecutable("yt-dlp") != "" ||
		search.DefaultStreamCache.Has(source) {
		return play()
	}
	ctx, id := m.beginRequest()
	return tea.Batch(m.ShowStatus("Preparing yt-dlp..."), func() tea.Msg {
		_, err := prepare(ctx)
		return streamHelperReadyMsg{requestID: id, err: err, play: play}
	})
}
