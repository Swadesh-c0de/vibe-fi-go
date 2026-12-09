package player

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"vibe-fi/internal/config"
	"vibe-fi/internal/utils/bottle"
)

func TestMPVLoadAtUsesFileStartPosition(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p, err := NewMPVPlayer()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetProperty("ao", "null"); err != nil {
		t.Fatal(err)
	}
	path := writeSilentWAV(t)
	if err := p.LoadAt(path, "replace", 4); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.PollEvents()
		if p.HasPlaybackError() {
			t.Fatal(p.GetLastError())
		}
		if pos := p.Position(); pos >= 4 && pos < 5 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("loaded position = %.2f seconds, want playback to start at 4 seconds", p.Position())
}

func writeSilentWAV(t *testing.T) string {
	t.Helper()
	const sampleRate = 8000
	const bytesPerSample = 2
	const dataSize = sampleRate * bytesPerSample * 8
	wav := make([]byte, 44+dataSize)

	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16) // PCM format chunk size
	binary.LittleEndian.PutUint16(wav[20:], 1)  // PCM encoding
	binary.LittleEndian.PutUint16(wav[22:], 1)  // mono
	binary.LittleEndian.PutUint32(wav[24:], sampleRate)
	binary.LittleEndian.PutUint32(wav[28:], sampleRate*bytesPerSample)
	binary.LittleEndian.PutUint16(wav[32:], bytesPerSample)
	binary.LittleEndian.PutUint16(wav[34:], bytesPerSample*8)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], dataSize)

	path := filepath.Join(t.TempDir(), "silence.wav")
	if err := os.WriteFile(path, wav, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitForEndFileError(t *testing.T, p *MPVPlayer) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, ev := range p.PollEvents() {
			if ev.Type == EventEndFileError {
				return ev.Error
			}
		}
		if p.HasPlaybackError() {
			return p.GetLastError()
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for EventEndFileError")
	return ""
}

func TestMPVYtdlOmitsPlayerClientAndSurfacesError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bottleRoot := t.TempDir()
	t.Setenv("VIBE_BOTTLE_DIR", bottleRoot)
	binDir := filepath.Join(bottleRoot, "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(bottleRoot, "ytdlp.args")
	t.Setenv("VIBE_TEST_MPV_YTDLP_ARGS", argsFile)
	script := `#!/bin/sh
printf '%s\n' "$*" > "$VIBE_TEST_MPV_YTDLP_ARGS"
printf '%s\n' 'ERROR: [youtube] qmIo0F2uOGU: Requested format is not available at https://secret.example.org/?token=leak' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	p, err := NewMPVPlayer()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetProperty("ao", "null"); err != nil {
		t.Fatal(err)
	}

	if err := p.LoadAt("https://www.youtube.com/watch?v=qmIo0F2uOGU", "replace", 0); err != nil {
		t.Fatal(err)
	}
	errMsg := waitForEndFileError(t, p)
	if !strings.Contains(errMsg, "Requested format is not available") || strings.Contains(errMsg, "leak") {
		t.Fatalf("unexpected ytdl playback error: %q", errMsg)
	}
	if p.GetLastError() != errMsg {
		t.Fatalf("GetLastError() = %q, want %q", p.GetLastError(), errMsg)
	}
	argsBytes, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	argsText := string(argsBytes)
	if strings.Contains(argsText, "--extractor-args") || strings.Contains(argsText, "player_client=") {
		t.Fatalf("unexpected player_client override in ytdl_hook args: %q", argsText)
	}
	if !strings.Contains(argsText, "--format "+bottle.PreferredAudioFormat) {
		t.Fatalf("expected format %q in ytdl_hook args: %q", bottle.PreferredAudioFormat, argsText)
	}

	// Ensure subsequent local corrupt-file error is not polluted by prior ytdlError.
	badFile := filepath.Join(t.TempDir(), "corrupt.mp3")
	if err := os.WriteFile(badFile, []byte("not audio data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.LoadAt(badFile, "replace", 0); err != nil {
		t.Fatal(err)
	}
	corruptErr := waitForEndFileError(t, p)
	if corruptErr != "unrecognized file format" {
		t.Fatalf("corrupt local file error = %q, want %q", corruptErr, "unrecognized file format")
	}
}

func TestMPVResolveEndFileErrorPriority(t *testing.T) {
	p := &MPVPlayer{}
	p.recordLogError("ytdl_hook", "\x1b[31mERROR:\x1b[0m [youtube] id: Video unavailable")
	p.recordLogError("ytdl_hook", "youtube-dl failed: unexpected error occurred")
	p.recordLogError("curl", "HTTP error 403 Forbidden")
	if got := p.resolveEndFileError("unrecognized file format"); got != "yt-dlp: [youtube] id: Video unavailable" {
		t.Fatalf("resolveEndFileError = %q", got)
	}

	p = &MPVPlayer{}
	p.recordLogError("ytdl_hook", "youtube-dl failed: not found or not enough permissions")
	if got := p.resolveEndFileError("loading failed"); got != "youtube-dl failed: not found or not enough permissions" {
		t.Fatalf("resolveEndFileError missing helper = %q", got)
	}

	p = &MPVPlayer{}
	p.recordLogError("curl", "HTTP error 404 Not Found")
	if got := p.resolveEndFileError("loading failed"); got != "HTTP error 404 Not Found" {
		t.Fatalf("resolveEndFileError curl = %q", got)
	}
}

func TestLiveMPVLoadsYouTubeAudio(t *testing.T) {
	if os.Getenv("VIBE_LIVE_TESTS") != "1" {
		t.Skip("set VIBE_LIVE_TESTS=1 to exercise live YouTube playback")
	}
	if bottle.FindExecutable("yt-dlp") == "" {
		t.Skip("yt-dlp not found")
	}
	t.Setenv("VIBE_BOTTLE_DIR", config.GetBottleDir())
	t.Setenv("HOME", t.TempDir())
	p, err := NewMPVPlayer()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetProperty("ao", "null"); err != nil {
		t.Fatal(err)
	}
	if err := p.LoadAt("https://www.youtube.com/watch?v=qmIo0F2uOGU", "replace", 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		for _, ev := range p.PollEvents() {
			switch ev.Type {
			case EventFileLoaded:
				if codec := p.GetMetadata("audio-codec-name"); codec == "" {
					t.Fatal("loaded stream reported empty audio-codec-name")
				}
				return
			case EventEndFileError:
				t.Fatalf("live playback error: %s", ev.Error)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for live EventFileLoaded")
}
