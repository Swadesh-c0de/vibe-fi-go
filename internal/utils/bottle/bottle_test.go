package bottle

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestDownloadKeepsExistingHelperUntilComplete(t *testing.T) {
	target := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(target, []byte("existing"), 0755); err != nil {
		t.Fatal(err)
	}
	var size int64 = 20
	client := &http.Client{Transport: testTransport(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, ContentLength: size, Body: io.NopCloser(strings.NewReader("replacement"))}, nil
	})}
	if err := download(context.Background(), client, "https://example.org/yt-dlp", target); err == nil {
		t.Fatal("expected truncated download to fail")
	}
	if contents, err := os.ReadFile(target); err != nil || string(contents) != "existing" {
		t.Fatalf("existing helper was modified: %q (%v)", contents, err)
	}

	size = int64(len("replacement"))
	if err := download(context.Background(), client, "https://example.org/yt-dlp", target); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(target); err != nil || string(contents) != "replacement" {
		t.Fatalf("replacement helper: %q (%v)", contents, err)
	}
	if status, err := os.Stat(target); err != nil || status.Mode().Perm()&0111 == 0 {
		t.Fatalf("installed helper is not executable: %v (%v)", status, err)
	}
}
