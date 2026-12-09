package search

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"vibe-fi/internal/utils/bottle"
)

func TestStreamCacheGetSet(t *testing.T) {
	cache := NewStreamCache()

	url := "https://www.youtube.com/watch?v=test1234"
	info := StreamInfo{
		Title:     "Test Song",
		Artist:    "Test Artist",
		Duration:  180,
		StreamURL: "https://rr1---sn-test.googlevideo.com/videoplayback",
	}

	if _, ok := cache.Get(url); ok {
		t.Fatal("expected empty cache on init")
	}

	cache.Set(url, info)

	got, ok := cache.Get(url)
	if !ok {
		t.Fatal("expected item to be in cache")
	}
	if got.Title != info.Title || got.StreamURL != info.StreamURL {
		t.Errorf("mismatched cached info: got %+v, want %+v", got, info)
	}

	if !cache.Has(url) {
		t.Error("expected Has(url) to be true")
	}

	// Test expiration
	cache.TTL = 10 * time.Millisecond
	time.Sleep(15 * time.Millisecond)

	if _, ok := cache.Get(url); ok {
		t.Error("expected entry to be expired")
	}

	// Test clear
	cache.Set(url, info)
	cache.Clear()
	if _, ok := cache.Get(url); ok {
		t.Error("expected empty cache after Clear()")
	}
}

func TestStreamCacheHonorsSignedURLExpiry(t *testing.T) {
	c := NewStreamCache()
	source := "https://example.org/track"
	c.Set(source, StreamInfo{StreamURL: "https://example.org/old?expire=1234"})
	if c.Has(source) {
		t.Fatal("cache returned an expired stream")
	}
	c.Set(source, StreamInfo{StreamURL: "https://example.org/fresh"})
	c.Invalidate(source, "https://example.org/old?expire=1234")
	if !c.Has(source) {
		t.Fatal("invalidating an old stream removed its replacement")
	}
}

func TestPrefetchBacksOffAfterFailure(t *testing.T) {
	cache := NewStreamCache()
	const source = "https://example.org/track"
	called := make(chan struct{}, 2)
	resolve := func(context.Context, string) (StreamInfo, error) {
		called <- struct{}{}
		return StreamInfo{}, fmt.Errorf("failed")
	}
	cache.prefetch(source, resolve)
	deadline := time.Now().Add(time.Second)
	for {
		cache.mu.RLock()
		retryAt := cache.streams[source].retryAt
		cache.mu.RUnlock()
		if !retryAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prefetch did not record a failed attempt")
		}
		time.Sleep(time.Millisecond)
	}
	<-called
	cache.prefetch(source, resolve)
	cache.mu.RLock()
	pending := cache.streams[source].pending
	cache.mu.RUnlock()
	if pending || len(called) != 0 {
		t.Fatal("prefetch attempted another lookup during backoff")
	}
}

func TestYtdlpJSONPreservesPipesAndSourceURL(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VIBE_BOTTLE_DIR", root)
	argsFile := filepath.Join(root, "ytdlp.args")
	t.Setenv("VIBE_TEST_YTDLP_ARGS", argsFile)
	binDir := filepath.Join(root, "bin")
	if err := os.Mkdir(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$VIBE_TEST_YTDLP_ARGS"
printf '%s\n' '{"title":"Artist - Song | Official Audio","uploader":"Artist - Topic","duration":180,"url":"https://media.example.org/stream","webpage_url":"https://www.youtube.com/watch?v=example"}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hits, err := SearchYouTube(ctx, "song", 1)
	if err != nil || len(hits) != 1 {
		t.Fatalf("SearchYouTube = %+v, %v", hits, err)
	}
	if hit := hits[0]; hit.URL != "https://www.youtube.com/watch?v=example" || hit.Title != "Artist - Song | Official Audio" || hit.Duration != "03:00" {
		t.Fatalf("incorrect search result: %+v", hit)
	}
	stream, err := ResolveStreamInfo(ctx, hits[0].URL)
	if err != nil || stream.StreamURL != "https://media.example.org/stream" || stream.Title != hits[0].Title {
		t.Fatalf("ResolveStreamInfo = %+v, %v", stream, err)
	}
	argsData, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	argsText := string(argsData)
	if strings.Contains(argsText, "--extractor-args") || strings.Contains(argsText, "player_client=") {
		t.Fatalf("unexpected forced YouTube client args in %q", argsText)
	}
	if !strings.Contains(argsText, "-f "+bottle.PreferredAudioFormat) {
		t.Fatalf("expected audio format selector %q in %q", bottle.PreferredAudioFormat, argsText)
	}
}

func TestYtdlpRetriesTransientFailure(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "yt-dlp")
	t.Setenv("VIBE_YTDLP_ATTEMPT", filepath.Join(dir, "attempt"))
	script := `#!/bin/sh
if [ ! -f "$VIBE_YTDLP_ATTEMPT" ]; then
    touch "$VIBE_YTDLP_ATTEMPT"
    printf '%s\n' 'ERROR: HTTP Error 503: Service Unavailable' >&2
    exit 1
fi
printf '%s\n' '{"title":"Recovered"}'
`
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := runYtdlp(ctx, program)
	if err != nil || !strings.Contains(string(result), "Recovered") {
		t.Fatalf("extractor retry = %q, %v", result, err)
	}
}

func TestYtdlpReportsPermanentFailureWithoutLeakingURL(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "yt-dlp")
	attempts := filepath.Join(dir, "attempts")
	t.Setenv("VIBE_YTDLP_ATTEMPTS", attempts)
	script := `#!/bin/sh
printf '%s\n' run >> "$VIBE_YTDLP_ATTEMPTS"
printf '%s\n' 'ERROR: Video unavailable at https://example.org/audio?token=secret' >&2
exit 1
`
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := runYtdlp(context.Background(), program)
	if err == nil || !strings.Contains(err.Error(), "Video unavailable") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("extractor error = %v", err)
	}
	count, err := os.ReadFile(attempts)
	if err != nil || string(count) != "run\n" {
		t.Fatalf("permanent request was retried: %q, %v", count, err)
	}
}

func TestLiveSearchAndResolveStream(t *testing.T) {
	if os.Getenv("VIBE_LIVE_TESTS") != "1" {
		t.Skip("set VIBE_LIVE_TESTS=1 to exercise live YouTube extraction")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := ResolveStreamInfo(ctx, "https://www.youtube.com/watch?v=qmIo0F2uOGU")
	if err != nil {
		t.Fatalf("ResolveStreamInfo failed: %v", err)
	}
	if info.StreamURL == "" || info.Duration <= 0 {
		t.Fatalf("incomplete stream info: %+v", info)
	}
	hits, err := SearchYouTube(ctx, "Tame Impala Loser", 3)
	if err != nil || len(hits) == 0 {
		t.Fatalf("SearchYouTube = %+v, %v", hits, err)
	}
}
