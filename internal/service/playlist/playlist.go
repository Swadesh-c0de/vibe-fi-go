package playlist

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"vibe-fi/internal/config"
	"vibe-fi/internal/utils/atomicfile"
	"vibe-fi/internal/utils/filelock"
	"vibe-fi/internal/utils/stringutil"
)

// PlaylistSong represents a song record in a playlist.
type PlaylistSong struct {
	Title    string `json:"title"`
	URL      string `json:"url"`
	Duration string `json:"duration"`
	Artist   string `json:"artist,omitempty"`
}

// Playlist represents an overview record of a playlist file.
type Playlist struct {
	Name      string
	Path      string
	SongCount int
}

// PlaylistManager reads and updates playlists in one directory.
type PlaylistManager struct {
	playlistsDir string
}

// NewPlaylistManager creates and initializes PlaylistManager.
func NewPlaylistManager() *PlaylistManager {
	dir := config.GetPlaylistsDir()
	return &PlaylistManager{playlistsDir: dir}
}

func (m *PlaylistManager) playlistPath(name string) string {
	cleanName := strings.ReplaceAll(name, "/", "_")
	return filepath.Join(m.playlistsDir, cleanName+".txt")
}

func (m *PlaylistManager) jsonPlaylistPath(name string) string {
	cleanName := strings.ReplaceAll(name, "/", "_")
	return filepath.Join(m.playlistsDir, cleanName+".json")
}

// ParsePlaylistLine parses a single line from a text playlist file.
// Format is Title|URL|Duration. Since song titles frequently contain pipe characters
// (e.g. "Song | Trap | NCS" or "Artist - Title | Official Video"), parsing is done
// from right-to-left to ensure the URL and Duration are correctly extracted.
func ParsePlaylistLine(line string) (PlaylistSong, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return PlaylistSong{}, false
	}

	lastPipe := strings.LastIndex(line, "|")
	if lastPipe == -1 {
		return PlaylistSong{}, false
	}

	secondLast := strings.LastIndex(line[:lastPipe], "|")
	if secondLast != -1 {
		title := stringutil.SanitizeText(line[:secondLast])
		url := strings.TrimSpace(line[secondLast+1 : lastPipe])
		duration := strings.TrimSpace(line[lastPipe+1:])
		if duration == "" {
			duration = "--:--"
		}
		if title == "" && url == "" {
			return PlaylistSong{}, false
		}
		artist, _ := stringutil.CleanTrackTitle(title)
		return PlaylistSong{
			Title:    title,
			URL:      url,
			Duration: duration,
			Artist:   artist,
		}, true
	}

	// Single pipe fallback: Title|URL
	title := stringutil.SanitizeText(line[:lastPipe])
	url := strings.TrimSpace(line[lastPipe+1:])
	if title == "" && url == "" {
		return PlaylistSong{}, false
	}
	artist, _ := stringutil.CleanTrackTitle(title)
	return PlaylistSong{
		Title:    title,
		URL:      url,
		Duration: "--:--",
		Artist:   artist,
	}, true
}

// ListPlaylists lists all available playlists with their song counts.
func (m *PlaylistManager) ListPlaylists() []Playlist {
	var lists []Playlist
	_ = filelock.Shared(m.lockPath(), func() error {
		lists = m.listPlaylists()
		return nil
	})
	return lists
}

func (m *PlaylistManager) listPlaylists() []Playlist {
	var result []Playlist
	entries, err := os.ReadDir(m.playlistsDir)
	if err != nil {
		return result
	}

	seen := make(map[string]bool)

	// First scan .txt playlists (vibe-fi standard)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".txt") {
			pName := strings.TrimSuffix(name, ".txt")
			pPath := filepath.Join(m.playlistsDir, name)
			count := m.countSongs(pPath)
			seen[pName] = true
			result = append(result, Playlist{
				Name:      pName,
				Path:      pPath,
				SongCount: count,
			})
		}
	}

	// Fallback scan: include .json playlists if no corresponding .txt exists
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".json") {
			pName := strings.TrimSuffix(name, ".json")
			if !seen[pName] {
				pPath := filepath.Join(m.playlistsDir, name)
				count := m.countSongs(pPath)
				seen[pName] = true
				result = append(result, Playlist{
					Name:      pName,
					Path:      pPath,
					SongCount: count,
				})
			}
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})

	return result
}

func (m *PlaylistManager) countSongs(path string) int {
	if strings.HasSuffix(path, ".json") {
		data, err := os.ReadFile(path)
		if err != nil {
			return 0
		}
		var pj struct {
			Songs []struct {
				Title string `json:"title"`
			} `json:"songs"`
		}
		if err := json.Unmarshal(data, &pj); err == nil {
			return len(pj.Songs)
		}
		return 0
	}

	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()

	count := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if _, ok := ParsePlaylistLine(scanner.Text()); ok {
			count++
		}
	}
	if err := scanner.Err(); err != nil {
		return count
	}
	return count
}

// GetPlaylistSongs loads all songs from a playlist.
func (m *PlaylistManager) GetPlaylistSongs(name string) []PlaylistSong {
	var songs []PlaylistSong
	_ = filelock.Shared(m.lockPath(), func() error {
		_, songs, _ = m.readPlaylist(name)
		return nil
	})
	return songs
}

type jsonPlaylist struct {
	Name  string         `json:"name,omitempty"`
	Songs []PlaylistSong `json:"songs"`
}

func (m *PlaylistManager) readPlaylist(name string) (string, []PlaylistSong, error) {
	path := m.playlistPath(name)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		jsonPath := m.jsonPlaylistPath(name)
		data, err := os.ReadFile(jsonPath)
		if err != nil {
			return path, nil, err
		}
		var legacy jsonPlaylist
		if err := json.Unmarshal(data, &legacy); err != nil {
			return jsonPath, nil, err
		}
		for i := range legacy.Songs {
			song := &legacy.Songs[i]
			song.Title = stringutil.SanitizeText(song.Title)
			if song.Duration == "" {
				song.Duration = "--:--"
			}
		}
		return jsonPath, legacy.Songs, nil
	}
	if err != nil {
		return path, nil, err
	}
	defer f.Close()

	var songs []PlaylistSong
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if song, ok := ParsePlaylistLine(scanner.Text()); ok {
			songs = append(songs, song)
		}
	}
	return path, songs, scanner.Err()
}

func writePlaylist(path string, songs []PlaylistSong) error {
	return atomicfile.Write(path, 0644, func(w io.Writer) error {
		if filepath.Ext(path) == ".json" {
			if songs == nil {
				songs = []PlaylistSong{}
			}
			name := strings.TrimSuffix(filepath.Base(path), ".json")
			return json.NewEncoder(w).Encode(jsonPlaylist{Name: name, Songs: songs})
		}

		buffer := bufio.NewWriter(w)
		lineBreaks := strings.NewReplacer("\r", " ", "\n", " ")
		for _, song := range songs {
			if strings.ContainsAny(song.URL, "|\r\n") || strings.ContainsAny(song.Duration, "|\r\n") {
				return fmt.Errorf("track %q cannot be stored in a text playlist", song.Title)
			}
			title := lineBreaks.Replace(song.Title)
			duration := song.Duration
			if duration == "" {
				duration = "--:--"
			}
			if _, err := fmt.Fprintf(buffer, "%s|%s|%s\n", title, song.URL, duration); err != nil {
				return err
			}
		}
		return buffer.Flush()
	})
}

func (m *PlaylistManager) lockPath() string {
	return filepath.Join(m.playlistsDir, ".playlists.lock")
}

func (m *PlaylistManager) edit(update func() error) error {
	return filelock.Exclusive(m.lockPath(), update)
}

func (m *PlaylistManager) checkNameAvailable(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("playlist name cannot be empty")
	}
	for _, path := range []string{m.playlistPath(name), m.jsonPlaylistPath(name)} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("playlist %q already exists", name)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// CreatePlaylist creates an empty playlist file.
func (m *PlaylistManager) CreatePlaylist(name string) error {
	return m.edit(func() error {
		name = strings.TrimSpace(name)
		if err := m.checkNameAvailable(name); err != nil {
			return err
		}
		f, err := os.OpenFile(m.playlistPath(name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		return f.Close()
	})
}

// DeletePlaylist deletes both playlist formats when present.
func (m *PlaylistManager) DeletePlaylist(name string) error {
	return m.edit(func() error {
		jsonErr := os.Remove(m.jsonPlaylistPath(name))
		if jsonErr != nil && !errors.Is(jsonErr, fs.ErrNotExist) {
			return jsonErr
		}
		txtErr := os.Remove(m.playlistPath(name))
		if jsonErr == nil && errors.Is(txtErr, fs.ErrNotExist) {
			return nil
		}
		return txtErr
	})
}

// RenamePlaylist preserves the existing format and rejects destination collisions.
func (m *PlaylistManager) RenamePlaylist(oldName, newName string) error {
	return m.edit(func() error {
		newName = strings.TrimSpace(newName)
		if m.playlistPath(oldName) == m.playlistPath(newName) {
			return nil
		}
		if err := m.checkNameAvailable(newName); err != nil {
			return err
		}

		oldPaths := []string{m.playlistPath(oldName), m.jsonPlaylistPath(oldName)}
		newPaths := []string{m.playlistPath(newName), m.jsonPlaylistPath(newName)}
		var renamed []int
		for i, oldPath := range oldPaths {
			// A hard link reserves the destination without overwriting an existing file.
			err := os.Link(oldPath, newPaths[i])
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				err = os.Remove(oldPath)
				if err != nil {
					err = errors.Join(err, os.Remove(newPaths[i]))
				}
			}
			if err != nil {
				for _, j := range renamed {
					err = errors.Join(err, os.Rename(newPaths[j], oldPaths[j]))
				}
				return err
			}
			renamed = append(renamed, i)
		}
		if len(renamed) == 0 {
			return fs.ErrNotExist
		}
		return nil
	})
}

// AddSongToPlaylist adds a track, keeping the active file format.
func (m *PlaylistManager) AddSongToPlaylist(playlistName string, song PlaylistSong) error {
	return m.edit(func() error {
		return m.addSongLocked(playlistName, song)
	})
}

func (m *PlaylistManager) addSongLocked(name string, song PlaylistSong) error {
	path, songs, err := m.readPlaylist(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, existing := range songs {
		if existing.URL == song.URL {
			return nil
		}
	}
	return writePlaylist(path, append(songs, song))
}

// RemoveSongFromPlaylist deletes a song at a given index.
func (m *PlaylistManager) RemoveSongFromPlaylist(name string, index int) error {
	return m.edit(func() error {
		path, songs, err := m.readPlaylist(name)
		if err != nil {
			return err
		}
		return removeSong(path, songs, index)
	})
}

func removeSong(path string, songs []PlaylistSong, index int) error {
	if index < 0 || index >= len(songs) {
		return fmt.Errorf("song index out of range")
	}
	return writePlaylist(path, append(songs[:index], songs[index+1:]...))
}

// MoveSong adds the track to the destination before removing the source.
func (m *PlaylistManager) MoveSong(srcPlaylist string, srcIndex int, destPlaylist string) error {
	return m.edit(func() error {
		if m.playlistPath(srcPlaylist) == m.playlistPath(destPlaylist) {
			return fmt.Errorf("choose a different destination playlist")
		}
		path, songs, err := m.readPlaylist(srcPlaylist)
		if err != nil {
			return err
		}
		if srcIndex < 0 || srcIndex >= len(songs) {
			return fmt.Errorf("song index out of range")
		}
		song := songs[srcIndex]
		if err := m.addSongLocked(destPlaylist, song); err != nil {
			return err
		}
		return removeSong(path, songs, srcIndex)
	})
}

// ExportToM3U exports a playlist to an M3U file.
func (m *PlaylistManager) ExportToM3U(playlistName string, outPath string) error {
	songs := m.GetPlaylistSongs(playlistName)
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	w := bufio.NewWriter(f)
	w.WriteString("#EXTM3U\n")

	for _, s := range songs {
		sec := int(stringutil.ParseDuration(s.Duration))
		if sec <= 0 {
			sec = -1
		}
		w.WriteString(fmt.Sprintf("#EXTINF:%d,%s\n%s\n", sec, s.Title, s.URL))
	}
	return w.Flush()
}
