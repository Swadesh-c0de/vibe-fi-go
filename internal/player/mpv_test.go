package player

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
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
