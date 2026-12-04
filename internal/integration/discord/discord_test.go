package discord

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDiscordClientOffline(t *testing.T) {
	socketDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", socketDir)
	t.Setenv("TMPDIR", socketDir)
	client := NewClient("1234567890")
	if client == nil {
		t.Fatalf("expected NewClient to return a non-nil client")
	}

	// Should safely no-op when Discord socket is not open
	client.UpdatePresence("Song Title", "Artist Name")
	client.ClearPresence()
	client.Close()
}

func TestStalledDiscordDoesNotBlockUpdatesOrShutdown(t *testing.T) {
	conn, peer := net.Pipe()
	defer peer.Close()
	client := startClient("test", conn)

	posted := make(chan struct{})
	go func() {
		client.UpdatePresence("Track", "Artist")
		close(posted)
	}()
	select {
	case <-posted:
	case <-time.After(ipcTimeout / 2):
		t.Fatal("posting an update waited for the socket")
	}

	stopped := make(chan struct{})
	go func() {
		client.Close()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(4 * ipcTimeout):
		t.Fatal("closing the client waited for the stalled peer")
	}
	client.ClearPresence()
	client.Close()
}

func TestDiscordCoalescesPendingPresenceUpdates(t *testing.T) {
	conn, peer := net.Pipe()
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	client := startClient("test", conn)
	defer client.Close()
	client.UpdatePresence("First", "Artist")

	header := make([]byte, 8)
	if _, err := io.ReadFull(peer, header); err != nil {
		t.Fatal(err)
	}
	client.UpdatePresence("Obsolete", "Artist")
	client.ClearPresence()

	body := make([]byte, binary.LittleEndian.Uint32(header[4:]))
	if _, err := io.ReadFull(peer, body); err != nil || !strings.Contains(string(body), "First") {
		t.Fatalf("first frame = %q, %v", body, err)
	}
	if _, err := io.ReadFull(peer, header); err != nil {
		t.Fatal(err)
	}
	body = make([]byte, binary.LittleEndian.Uint32(header[4:]))
	if _, err := io.ReadFull(peer, body); err != nil || !strings.Contains(string(body), `"activity":null`) {
		t.Fatalf("pending frame = %q, %v; want clear presence", body, err)
	}
	peer.Close()
}
