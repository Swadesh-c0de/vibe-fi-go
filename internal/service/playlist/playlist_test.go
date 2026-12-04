package playlist

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func TestPlaylistManager(t *testing.T) {
	tempDir := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	mgr := NewPlaylistManager()

	if err := mgr.CreatePlaylist("Synthwave"); err != nil {
		t.Fatalf("CreatePlaylist failed: %v", err)
	}

	song := PlaylistSong{
		Title:    "Resonance",
		URL:      "https://example.com/resonance.mp3",
		Duration: "03:32",
	}
	if err := mgr.AddSongToPlaylist("Synthwave", song); err != nil {
		t.Fatalf("AddSongToPlaylist failed: %v", err)
	}

	songs := mgr.GetPlaylistSongs("Synthwave")
	if len(songs) != 1 {
		t.Fatalf("expected 1 song, got %d", len(songs))
	}
	if songs[0].Title != "Resonance" {
		t.Errorf("expected title Resonance, got %q", songs[0].Title)
	}

	// Test M3U export
	m3uPath := filepath.Join(tempDir, "test.m3u")
	if err := mgr.ExportToM3U("Synthwave", m3uPath); err != nil {
		t.Fatalf("ExportToM3U failed: %v", err)
	}
	content, err := os.ReadFile(m3uPath)
	if err != nil {
		t.Fatalf("failed to read m3u: %v", err)
	}
	if len(content) == 0 {
		t.Errorf("m3u file is empty")
	}
}

func TestParsePlaylistLineWithPipes(t *testing.T) {
	line := "BEAUZ & Heleen - Alone | Trap | NCS - Copyright Free Music|https://www.youtube.com/watch?v=A2xYanbip1w|2:38"
	song, ok := ParsePlaylistLine(line)
	if !ok {
		t.Fatalf("failed to parse valid line with pipes")
	}

	expectedTitle := "BEAUZ & Heleen - Alone | Trap | NCS - Copyright Free Music"
	expectedURL := "https://www.youtube.com/watch?v=A2xYanbip1w"
	expectedDur := "2:38"

	if song.Title != expectedTitle {
		t.Errorf("expected title %q, got %q", expectedTitle, song.Title)
	}
	if song.URL != expectedURL {
		t.Errorf("expected URL %q, got %q", expectedURL, song.URL)
	}
	if song.Duration != expectedDur {
		t.Errorf("expected duration %q, got %q", expectedDur, song.Duration)
	}
}

func TestDuplicateURLAvoidance(t *testing.T) {
	tempDir := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	mgr := NewPlaylistManager()
	_ = mgr.CreatePlaylist("Dupes")

	song := PlaylistSong{
		Title:    "Track 1",
		URL:      "https://example.com/same.mp3",
		Duration: "2:00",
	}

	_ = mgr.AddSongToPlaylist("Dupes", song)
	_ = mgr.AddSongToPlaylist("Dupes", song) // Should be ignored

	songs := mgr.GetPlaylistSongs("Dupes")
	if len(songs) != 1 {
		t.Errorf("expected 1 song after duplicate add, got %d", len(songs))
	}
}

func TestJSONPlaylistFallback(t *testing.T) {
	tempDir := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	pDir := filepath.Join(tempDir, ".vibe-fi", "playlists")
	_ = os.MkdirAll(pDir, 0755)

	jsonContent := `{
  "name": "OnlyJSON",
  "songs": [
    {
      "title": "Acoustic Morning",
      "url": "https://example.com/acoustic.mp3",
      "duration": "3:15"
    }
  ]
}`
	_ = os.WriteFile(filepath.Join(pDir, "OnlyJSON.json"), []byte(jsonContent), 0644)

	mgr := NewPlaylistManager()
	pls := mgr.ListPlaylists()
	found := false
	for _, pl := range pls {
		if pl.Name == "OnlyJSON" && pl.SongCount == 1 {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected to find OnlyJSON in ListPlaylists")
	}

	songs := mgr.GetPlaylistSongs("OnlyJSON")
	if len(songs) != 1 {
		t.Fatalf("expected 1 song from JSON playlist, got %d", len(songs))
	}
	if songs[0].Title != "Acoustic Morning" {
		t.Errorf("expected title Acoustic Morning, got %q", songs[0].Title)
	}
	if songs[0].URL != "https://example.com/acoustic.mp3" {
		t.Errorf("expected URL https://example.com/acoustic.mp3, got %q", songs[0].URL)
	}
}

func TestMoveToSamePlaylist(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewPlaylistManager()
	if err := m.CreatePlaylist("favorites"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddSongToPlaylist("favorites", PlaylistSong{Title: "One", URL: "/one.flac"}); err != nil {
		t.Fatal(err)
	}
	err := m.MoveSong("favorites", 0, "favorites")
	songs := m.GetPlaylistSongs("favorites")
	if len(songs) == 0 {
		t.Fatalf("move to the same playlist deleted its song (error=%v)", err)
	}
}

func TestAddToJSONPlaylist(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewPlaylistManager()
	err := os.WriteFile(m.jsonPlaylistPath("legacy"), []byte(`{"songs":[{"title":"One","url":"/one.flac"}]}`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AddSongToPlaylist("legacy", PlaylistSong{Title: "Two", URL: "/two.flac"}); err != nil {
		t.Fatal(err)
	}
	if songs := m.GetPlaylistSongs("legacy"); len(songs) != 2 {
		t.Fatalf("legacy add hid existing songs: %+v", songs)
	}
}

func TestRenamePreservesDestinationAcrossFormats(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manager := NewPlaylistManager()
	legacy := manager.jsonPlaylistPath("Legacy")
	if err := os.WriteFile(legacy, []byte(`{"songs":[{"title":"Legacy","url":"/legacy.flac"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := manager.CreatePlaylist("Current"); err != nil {
		t.Fatal(err)
	}
	song := PlaylistSong{Title: "Current", URL: "/current.flac"}
	if err := manager.AddSongToPlaylist("Current", song); err != nil {
		t.Fatal(err)
	}
	if err := manager.RenamePlaylist("Current", "Legacy"); err == nil {
		t.Fatal("expected rename collision")
	}
	if err := manager.RenamePlaylist("Legacy", "Renamed"); err != nil {
		t.Fatal(err)
	}
	if songs := manager.GetPlaylistSongs("Renamed"); len(songs) != 1 || songs[0].URL != "/legacy.flac" {
		t.Fatalf("renamed legacy playlist: %+v", songs)
	}
	if songs := manager.GetPlaylistSongs("Current"); len(songs) != 1 || songs[0].URL != song.URL {
		t.Fatalf("source changed after rejected rename: %+v", songs)
	}
}

func TestConcurrentManagersKeepEveryTrack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manager := NewPlaylistManager()
	if err := manager.CreatePlaylist("Shared"); err != nil {
		t.Fatal(err)
	}
	const count = 40
	start := make(chan struct{})
	var writers sync.WaitGroup
	for i := 0; i < count; i++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			<-start
			title := fmt.Sprintf("track-%d", i)
			if err := NewPlaylistManager().AddSongToPlaylist("Shared", PlaylistSong{Title: title, URL: "/" + title}); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	writers.Wait()
	if got := len(manager.GetPlaylistSongs("Shared")); got != count {
		t.Fatalf("stored %d of %d tracks", got, count)
	}
}

func TestConcurrentProcessesKeepEveryTrack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manager := NewPlaylistManager()
	if err := manager.CreatePlaylist("Shared"); err != nil {
		t.Fatal(err)
	}

	const count = 4
	var processes sync.WaitGroup
	for i := 0; i < count; i++ {
		processes.Add(1)
		go func() {
			defer processes.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestPlaylistWriterProcess$")
			cmd.Env = append(os.Environ(), fmt.Sprintf("VIBE_PLAYLIST_WRITER=%d", i))
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("writer %d: %v\n%s", i, err, output)
			}
		}()
	}
	processes.Wait()
	if got := len(manager.GetPlaylistSongs("Shared")); got != count*10 {
		t.Fatalf("stored %d of %d tracks", got, count*10)
	}
}

func TestPlaylistWriterProcess(t *testing.T) {
	writer := os.Getenv("VIBE_PLAYLIST_WRITER")
	if writer == "" {
		t.Skip("only runs as a child of the concurrent process test")
	}
	manager := NewPlaylistManager()
	for i := 0; i < 10; i++ {
		title := fmt.Sprintf("writer-%s-track-%d", writer, i)
		if err := manager.AddSongToPlaylist("Shared", PlaylistSong{Title: title, URL: "/" + title}); err != nil {
			t.Fatal(err)
		}
	}
}
