package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestStateLoadSave(t *testing.T) {
	tempDir := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	state := SessionState{
		Path:       "https://example.com/audio.mp3",
		Title:      "Test Song",
		Position:   45.5,
		Volume:     85,
		Playlist:   "Favorites",
		Index:      2,
		Theme:      "Matrix",
		Visualizer: 1,
		Autoplay:   true,
	}

	if err := SaveState(state); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}

	stateFile := filepath.Join(tempDir, ".vibe-fi", "state.ini")
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("state.ini not created: %v", err)
	}

	loaded, err := LoadState()
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}

	if loaded.Title != state.Title {
		t.Errorf("expected Title %q, got %q", state.Title, loaded.Title)
	}
	if loaded.Theme != state.Theme {
		t.Errorf("expected Theme %q, got %q", state.Theme, loaded.Theme)
	}
	if loaded.Volume != state.Volume {
		t.Errorf("expected Volume %d, got %d", state.Volume, loaded.Volume)
	}
	if loaded.Visualizer != state.Visualizer {
		t.Errorf("expected Visualizer %d, got %d", state.Visualizer, loaded.Visualizer)
	}
	if loaded.Autoplay != state.Autoplay {
		t.Errorf("expected Autoplay %v, got %v", state.Autoplay, loaded.Autoplay)
	}
}

func TestUpdateStatePreservesConcurrentChanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const path = "https://example.org/track"
	const version = "v2.1.0"

	var updates sync.WaitGroup
	for _, update := range []func(*SessionState){
		func(state *SessionState) {
			state.Path = path
			state.Position = 45
		},
		func(state *SessionState) {
			state.AvailableUpdate = version
			state.LastUpdateCheck = 1234
		},
	} {
		updates.Add(1)
		go func(update func(*SessionState)) {
			defer updates.Done()
			if err := UpdateState(update); err != nil {
				t.Errorf("UpdateState: %v", err)
			}
		}(update)
	}
	updates.Wait()

	got, err := LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != path || got.Position != 45 || got.AvailableUpdate != version || got.LastUpdateCheck != 1234 {
		t.Errorf("session fields lost after concurrent updates: %+v", got)
	}
}

func TestDefaultState(t *testing.T) {
	def := DefaultState()
	if !def.Autoplay {
		t.Errorf("expected default Autoplay to be true, got %v", def.Autoplay)
	}
	if def.Volume != 100 {
		t.Errorf("expected default Volume to be 100, got %d", def.Volume)
	}
}

func TestStateLoadSaveAutoplayFalse(t *testing.T) {
	tempDir := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	// When no state.ini exists, LoadState returns DefaultState (Autoplay: true, Volume: 100)
	initial, err := LoadState()
	if err == nil { // no error or file not found fallback
		if !initial.Autoplay {
			t.Errorf("expected initial Autoplay true, got %v", initial.Autoplay)
		}
		if initial.Volume != 100 {
			t.Errorf("expected initial Volume 100, got %d", initial.Volume)
		}
	}

	// Now save state with Autoplay: false, Volume: 65
	st := SessionState{
		Volume:   65,
		Autoplay: false,
	}
	if err := SaveState(st); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}

	loaded, err := LoadState()
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	if loaded.Autoplay {
		t.Errorf("expected Autoplay false after saving false, got %v", loaded.Autoplay)
	}
	if loaded.Volume != 65 {
		t.Errorf("expected Volume 65 after saving 65, got %d", loaded.Volume)
	}
}

func TestSessionStringsRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	want := DefaultState()
	want.Path = "/music/a\nb=雪.flac "
	want.Title = "  A \"quoted\" title\r\nvolume=100"
	want.Playlist = "favorites\t"
	want.Theme = "custom \"dark\""
	want.AvailableUpdate = "v2.1.0"
	want.UpdateDismissedVersion = "v2.0.1"
	want.Volume = 23
	if err := SaveState(want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState()
	if err != nil || got != want {
		t.Fatalf("session round trip = %+v, %v; want %+v", got, err, want)
	}
}

func TestLegacySessionPreservesLiteralQuotes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := "path=/music/example.flac\ntitle=\"literal quotes\"\nvolume=0\n"
	if err := os.WriteFile(filepath.Join(home, ".vibe-fi-state.ini"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState()
	if err != nil || got.Path != "/music/example.flac" || got.Title != "\"literal quotes\"" || got.Volume != 0 {
		t.Fatalf("legacy session = %+v, %v", got, err)
	}
}
