package bottle

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
	"vibe-fi/internal/config"
	"vibe-fi/internal/utils/atomicfile"
)

// PreferredAudioFormat defines the shared yt-dlp audio format selector.
const PreferredAudioFormat = "251/140/bestaudio[ext=m4a]/bestaudio[ext=webm]/bestaudio/best"

// FindExecutable searches for an executable in bottle/bin first, then in PATH.
func FindExecutable(name string) string {
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".exe", name}
	}

	for _, cand := range candidates {
		bottleBin := filepath.Join(config.GetBottleBinDir(), cand)
		if fi, err := os.Stat(bottleBin); err == nil && !fi.IsDir() {
			if runtime.GOOS == "windows" || fi.Mode()&0111 != 0 {
				return bottleBin
			}
		}

		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
	}

	return ""
}

var (
	downloadGate   = make(chan struct{}, 1)
	downloadClient = &http.Client{Timeout: 30 * time.Second}
)

// YtdlpPath is the destination for the bundled helper.
func YtdlpPath() string {
	name := "yt-dlp"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(config.GetBottleBinDir(), name)
}

// EnsureYtdlp returns an existing helper or installs it on demand.
func EnsureYtdlp(ctx context.Context) (string, error) {
	if path := FindExecutable("yt-dlp"); path != "" {
		return path, nil
	}
	select {
	case downloadGate <- struct{}{}:
		defer func() { <-downloadGate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if path := FindExecutable("yt-dlp"); path != "" {
		return path, nil
	}

	target := YtdlpPath()
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return "", err
	}

	var asset string
	switch runtime.GOOS {
	case "darwin":
		asset = "yt-dlp_macos"
	case "windows":
		asset = "yt-dlp.exe"
	default:
		asset = "yt-dlp_linux"
		if runtime.GOARCH == "arm64" {
			asset += "_aarch64"
		}
	}
	url := "https://github.com/yt-dlp/yt-dlp/releases/latest/download/" + asset
	if err := download(ctx, downloadClient, url, target); err != nil {
		return "", fmt.Errorf("could not install yt-dlp: %w", err)
	}
	return target, nil
}

func download(ctx context.Context, client *http.Client, url, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}

	return atomicfile.Write(target, 0755, func(w io.Writer) error {
		size, err := io.Copy(w, resp.Body)
		if err != nil {
			return err
		}
		if size == 0 || (resp.ContentLength >= 0 && size != resp.ContentLength) {
			return fmt.Errorf("incomplete yt-dlp download")
		}
		return nil
	})
}
