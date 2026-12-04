package discord

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultClientID = "1198647007788449902"
	ipcTimeout      = 250 * time.Millisecond
)

type presence struct {
	title, artist string
	clear         bool
}

// Client delivers the latest presence update on a background IPC worker.
type Client struct {
	mu      sync.Mutex
	updates chan presence
	done    chan struct{}
	closed  bool
}

func NewClient(clientID string) *Client {
	if clientID == "" {
		clientID = defaultClientID
	}
	return startClient(clientID, nil)
}

func startClient(clientID string, conn net.Conn) *Client {
	c := &Client{updates: make(chan presence, 1), done: make(chan struct{})}
	go c.run(clientID, conn)
	return c
}

func (c *Client) run(clientID string, conn net.Conn) {
	defer close(c.done)
	for update := range c.updates {
		if conn == nil && !update.clear {
			conn = connect(clientID)
		}
		if conn != nil && sendPresence(conn, update) != nil {
			_ = conn.Close()
			conn = nil
		}
	}
	if conn != nil {
		_ = sendFrame(conn, 2, []byte("{}"))
		_ = conn.Close()
	}
}

func connect(clientID string) net.Conn {
	ctx, cancel := context.WithTimeout(context.Background(), ipcTimeout)
	defer cancel()
	dialer := net.Dialer{}
	handshake, _ := json.Marshal(map[string]any{"v": 1, "client_id": clientID})
	for _, dir := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()} {
		if dir == "" {
			continue
		}
		for i := 0; i < 10 && ctx.Err() == nil; i++ {
			path := filepath.Join(dir, fmt.Sprintf("discord-ipc-%d", i))
			conn, err := dialer.DialContext(ctx, "unix", path)
			if err != nil {
				continue
			}
			if sendFrame(conn, 0, handshake) == nil {
				return conn
			}
			_ = conn.Close()
		}
	}
	return nil
}

func sendFrame(conn net.Conn, opcode uint32, payload []byte) error {
	if err := conn.SetWriteDeadline(time.Now().Add(ipcTimeout)); err != nil {
		return err
	}
	frame := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(frame, opcode)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(payload)))
	copy(frame[8:], payload)
	n, err := conn.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}

func sendPresence(conn net.Conn, update presence) error {
	var activity map[string]any
	if !update.clear {
		activity = map[string]any{
			"details": update.title,
			"state":   update.artist,
			"assets": map[string]string{
				"large_image": "vibe_fi_logo",
				"large_text":  "Vibe-Fi Terminal Music Player",
			},
			"timestamps": map[string]int64{"start": time.Now().Unix()},
		}
	}

	payload, err := json.Marshal(map[string]any{
		"cmd": "SET_ACTIVITY",
		"args": map[string]any{
			"pid":      os.Getpid(),
			"activity": activity,
		},
		"nonce": fmt.Sprintf("%d", time.Now().UnixNano()),
	})
	if err != nil {
		return err
	}
	return sendFrame(conn, 1, payload)
}

func (c *Client) post(update presence) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.updates <- update:
		return
	default:
	}
	// The worker may have taken the queued update after the first select.
	select {
	case <-c.updates:
	default:
	}
	c.updates <- update
}

func (c *Client) UpdatePresence(songTitle, artist string) {
	c.post(presence{title: songTitle, artist: artist})
}

func (c *Client) ClearPresence() {
	c.post(presence{clear: true})
}

// Close delivers the last queued update and disconnects the worker.
func (c *Client) Close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.updates)
	}
	c.mu.Unlock()
	<-c.done
}
