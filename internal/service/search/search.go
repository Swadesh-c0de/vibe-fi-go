package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"vibe-fi/internal/utils/bottle"
	"vibe-fi/internal/utils/stringutil"
)

// SearchResult represents a single YouTube search hit.
type SearchResult struct {
	Title    string
	URL      string
	Duration string
	Uploader string
}

// StreamInfo represents resolved direct stream info.
type StreamInfo struct {
	Title     string
	Artist    string
	Duration  float64
	StreamURL string
}

type videoInfo struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Uploader   string  `json:"uploader"`
	Channel    string  `json:"channel"`
	WebpageURL string  `json:"webpage_url"`
	URL        string  `json:"url"`
	Duration   float64 `json:"duration"`
}

func (info videoInfo) artist() string {
	name := info.Uploader
	if name == "" {
		name = info.Channel
	}
	return strings.TrimSuffix(stringutil.SanitizeText(name), " - Topic")
}

// SearchYouTube invokes yt-dlp and decodes one JSON object per match.
func SearchYouTube(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	program, err := bottle.EnsureYtdlp(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	searchTerm := fmt.Sprintf("ytsearch%d:%s", limit, query)
	out, err := runYtdlp(ctx, program, "--flat-playlist", "--", searchTerm)
	if err != nil {
		return nil, err
	}

	var results []SearchResult
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var info videoInfo
		err := decoder.Decode(&info)
		if err == io.EOF {
			return results, nil
		}
		if err != nil {
			return nil, fmt.Errorf("invalid yt-dlp search output: %w", err)
		}
		title := stringutil.SanitizeText(info.Title)
		artist := info.artist()
		if title == "" {
			continue
		}
		if artist != "" && !strings.Contains(title, " - ") {
			title = artist + " - " + title
		}

		source := info.WebpageURL
		if !stringutil.IsURL(source) {
			source = info.URL
		}
		if !stringutil.IsURL(source) && info.ID != "" {
			source = "https://www.youtube.com/watch?v=" + url.QueryEscape(info.ID)
		}
		if !stringutil.IsURL(source) {
			continue
		}
		duration := "--:--"
		if info.Duration > 0 {
			duration = stringutil.FormatDuration(info.Duration)
		}
		results = append(results, SearchResult{Title: title, URL: source, Duration: duration, Uploader: artist})
	}
}

// ResolveStreamInfo extracts a single audio stream and its metadata.
func ResolveStreamInfo(ctx context.Context, source string) (StreamInfo, error) {
	program, err := bottle.EnsureYtdlp(ctx)
	if err != nil {
		return StreamInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := runYtdlp(ctx, program, "--no-playlist",
		"-f", "251/140/bestaudio[ext=m4a]/bestaudio[ext=webm]/bestaudio/best", "--", source)
	if err != nil {
		return StreamInfo{}, err
	}
	var info videoInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return StreamInfo{}, fmt.Errorf("invalid yt-dlp stream output: %w", err)
	}
	if !stringutil.IsURL(info.URL) {
		return StreamInfo{}, fmt.Errorf("yt-dlp returned no playable stream URL")
	}
	return StreamInfo{Title: stringutil.SanitizeText(info.Title), Artist: info.artist(), Duration: info.Duration, StreamURL: info.URL}, nil
}

func runYtdlp(ctx context.Context, program string, args ...string) ([]byte, error) {
	options := []string{"--dump-json", "--skip-download", "--no-warnings", "--extractor-args", "youtube:player_client=android,web"}
	commandArgs := append(options, args...)
	out, err := exec.CommandContext(ctx, program, commandArgs...).Output()
	if isTransientYtdlpError(err) && ctx.Err() == nil {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			out, err = exec.CommandContext(ctx, program, commandArgs...).Output()
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if message := ytdlpErrorMessage(err); message != "" {
			return nil, fmt.Errorf("yt-dlp: %s: %w", message, err)
		}
		return nil, fmt.Errorf("yt-dlp: %w", err)
	}
	return out, nil
}

func isTransientYtdlpError(err error) bool {
	message := strings.ToLower(ytdlpErrorMessage(err))
	for _, detail := range []string{
		"timed out", "temporary failure in name resolution", "failed to resolve",
		"connection reset", "remote end closed connection",
		"http error 500", "http error 502", "http error 503", "http error 504",
	} {
		if strings.Contains(message, detail) {
			return true
		}
	}
	return false
}

var diagnosticURL = regexp.MustCompile(`(?i)https?://[^\s<>]+`)

func ytdlpErrorMessage(err error) string {
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) {
		return ""
	}
	for _, line := range strings.Split(string(exitError.Stderr), "\n") {
		line = strings.TrimSpace(ansi.Strip(line))
		if message, ok := strings.CutPrefix(line, "ERROR:"); ok {
			message = diagnosticURL.ReplaceAllString(message, "<url>")
			message = strings.Join(strings.Fields(stringutil.SanitizeText(message)), " ")
			return ansi.Truncate(message, 240, "...")
		}
	}
	return ""
}

type cachedStream struct {
	info      StreamInfo
	storedAt  time.Time
	expiresAt time.Time
	retryAt   time.Time
	failures  int
	pending   bool
}

// StreamCache stores resolved streams and throttles failed background lookups.
type StreamCache struct {
	mu      sync.RWMutex
	streams map[string]*cachedStream
	TTL     time.Duration
}

var DefaultStreamCache = NewStreamCache()

func NewStreamCache() *StreamCache {
	return &StreamCache{streams: make(map[string]*cachedStream), TTL: 4 * time.Hour}
}

func (entry *cachedStream) valid(now time.Time, ttl time.Duration) bool {
	return entry != nil && entry.info.StreamURL != "" && now.Sub(entry.storedAt) <= ttl &&
		(entry.expiresAt.IsZero() || now.Before(entry.expiresAt))
}

func (c *StreamCache) Get(source string) (StreamInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if entry := c.streams[source]; entry.valid(time.Now(), c.TTL) {
		return entry.info, true
	}
	return StreamInfo{}, false
}

func (c *StreamCache) Set(source string, info StreamInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store(source, info)
}

func (c *StreamCache) store(source string, info StreamInfo) {
	entry := c.entry(source)
	*entry = cachedStream{info: info, storedAt: time.Now()}
	if parsed, err := url.Parse(info.StreamURL); err == nil {
		if seconds, err := strconv.ParseInt(parsed.Query().Get("expire"), 10, 64); err == nil && seconds > 0 {
			entry.expiresAt = time.Unix(seconds, 0).Add(-15 * time.Second)
		}
	}
}

func (c *StreamCache) entry(source string) *cachedStream {
	if entry := c.streams[source]; entry != nil {
		return entry
	}
	const maxEntries = 256
	if len(c.streams) >= maxEntries {
		var oldestKey string
		var oldest time.Time
		for key, entry := range c.streams {
			if !entry.pending && (oldestKey == "" || entry.storedAt.Before(oldest)) {
				oldestKey, oldest = key, entry.storedAt
			}
		}
		if oldestKey != "" {
			delete(c.streams, oldestKey)
		}
	}
	entry := &cachedStream{storedAt: time.Now()}
	c.streams[source] = entry
	return entry
}

func (c *StreamCache) Has(source string) bool {
	_, ok := c.Get(source)
	return ok
}

// Invalidate discards the stream that failed while preserving a newer resolution.
func (c *StreamCache) Invalidate(source, stream string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.streams[source]; entry != nil && entry.info.StreamURL == stream {
		entry.info = StreamInfo{}
		entry.retryAt = time.Now().Add(15 * time.Second)
	}
}

func (c *StreamCache) PreFetch(source string) {
	c.prefetch(source, ResolveStreamInfo)
}

func (c *StreamCache) prefetch(source string, resolve func(context.Context, string) (StreamInfo, error)) {
	if source == "" {
		return
	}
	c.mu.Lock()
	now := time.Now()
	entry := c.entry(source)
	if entry.valid(now, c.TTL) || entry.pending || now.Before(entry.retryAt) {
		c.mu.Unlock()
		return
	}
	entry.pending = true
	c.mu.Unlock()

	go func() {
		info, err := resolve(context.Background(), source)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.streams[source] != entry || !entry.pending {
			return
		}
		if err == nil {
			c.store(source, info)
			return
		}
		entry.pending = false
		entry.failures = min(entry.failures+1, 5)
		entry.retryAt = time.Now().Add(5 * time.Second << (entry.failures - 1))
	}()
}

func (c *StreamCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.streams)
}
