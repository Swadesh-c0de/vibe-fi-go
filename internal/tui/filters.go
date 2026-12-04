package tui

import (
	"slices"
	"strings"

	"vibe-fi/internal/service/library"
	"vibe-fi/internal/service/playlist"
)

// filteredList caches a query against the current list. List edits replace the
// slice or change its length, which also invalidates the cached row indices.
type filteredList[T any] struct {
	first   *T
	length  int
	query   string
	rows    []T
	indices []int
}

func (f *filteredList[T]) match(items []T, query string, label func(T) string) []T {
	if query == "" || len(items) == 0 {
		*f = filteredList[T]{}
		return items
	}
	if f.first == &items[0] && f.length == len(items) && f.query == query {
		return f.rows
	}

	f.first, f.length, f.query = &items[0], len(items), query
	f.rows = f.rows[:0]
	f.indices = f.indices[:0]
	needle := strings.ToLower(query)
	for index, item := range items {
		if strings.Contains(strings.ToLower(label(item)), needle) {
			f.rows = append(f.rows, item)
			f.indices = append(f.indices, index)
		}
	}
	return f.rows
}

func (m *AppModel) getFilteredLibraryItems() []library.LibraryItem {
	return m.libraryFilter.match(m.LibraryItems, m.FilterQuery, func(item library.LibraryItem) string { return item.Name })
}

func (m *AppModel) getFilteredPlaylists() []playlist.Playlist {
	return m.playlistFilter.match(m.Playlists, m.FilterQuery, func(list playlist.Playlist) string { return list.Name })
}

func (m *AppModel) getFilteredPlaylistSongs() []playlist.PlaylistSong {
	return m.songFilter.match(m.PlaylistSongs, m.FilterQuery, songTitle)
}

func (m *AppModel) getFilteredQueue() []playlist.PlaylistSong {
	return m.queueFilter.match(m.PlayQueue, m.FilterQuery, songTitle)
}

func songTitle(song playlist.PlaylistSong) string { return song.Title }

func (m *AppModel) visibleQueueIndex() int {
	if m.FilterQuery == "" {
		return m.QueueIndex
	}
	return slices.Index(m.queueFilter.indices, m.QueueIndex)
}
