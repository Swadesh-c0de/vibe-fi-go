package lyrics

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"vibe-fi/internal/config"
	"vibe-fi/internal/utils/atomicfile"
	"vibe-fi/internal/utils/stringutil"
)

// LyricLine represents a single line of time-synced lyrics.
type LyricLine struct {
	Timestamp float64 `json:"timestamp"` // in seconds
	Text      string  `json:"text"`
}

// LyricsData holds lyrics and parsed synced lines.
type LyricsData struct {
	PlainLyrics  string      `json:"plain_lyrics"`
	SyncedLyrics []LyricLine `json:"synced_lyrics"`
	HasSynced    bool        `json:"has_synced"`
}

type lrclibResponse struct {
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

// LyricsManager handles lyrics retrieval, parsing, and caching.
type LyricsManager struct {
	client   *http.Client
	cacheDir string
}

// NewLyricsManager creates a new LyricsManager instance.
func NewLyricsManager() *LyricsManager {
	return &LyricsManager{
		client:   &http.Client{Timeout: 8 * time.Second},
		cacheDir: config.GetLyricsCacheDir(),
	}
}

var timestampRegex = regexp.MustCompile(`^\[(\d+):(\d{2}(?:[.:]\d+)?)\]`)

func (m *LyricsManager) cacheKey(artist, title string) string {
	parts := [2]string{strings.ToLower(strings.TrimSpace(artist)), strings.ToLower(strings.TrimSpace(title))}
	key, _ := json.Marshal(parts)
	return filepath.Join(m.cacheDir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
}

// GetCachedLyrics looks up lyrics in the local disk cache.
func (m *LyricsManager) GetCachedLyrics(artist, title string) (LyricsData, bool) {
	var data LyricsData
	cacheFile := m.cacheKey(artist, title)
	f, err := os.Open(cacheFile)
	if os.IsNotExist(err) {
		if legacy := m.legacyCachePath(artist, title); legacy != "" {
			f, err = os.Open(legacy)
		}
	}
	if err != nil {
		return data, false
	}
	defer f.Close()

	if err := json.NewDecoder(f).Decode(&data); err == nil {
		return data, true
	}
	return data, false
}

// Legacy filenames are safe to reuse when neither field could have been
// collapsed by the old sanitizer or confused with the field separator.
func (m *LyricsManager) legacyCachePath(artist, title string) string {
	artist, title = strings.ToLower(artist), strings.ToLower(title)
	unsafe := func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}
	if strings.ContainsFunc(artist, unsafe) || strings.ContainsFunc(title, unsafe) {
		return ""
	}
	return filepath.Join(m.cacheDir, artist+"_"+title+".json")
}

func (m *LyricsManager) saveToCache(artist, title string, data LyricsData) {
	_ = atomicfile.Write(m.cacheKey(artist, title), 0600, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(data)
	})
}

// ParseSyncedLyrics parses raw LRC formatted string into LyricLine slice.
func ParseSyncedLyrics(lrc string) []LyricLine {
	var lines []LyricLine
	for _, rawLine := range strings.Split(strings.TrimPrefix(lrc, "\uFEFF"), "\n") {
		text := strings.TrimSpace(rawLine)
		var stamps []float64
		for {
			match := timestampRegex.FindStringSubmatch(text)
			if match == nil {
				break
			}
			minutes, minuteErr := strconv.Atoi(match[1])
			seconds, secondErr := strconv.ParseFloat(strings.Replace(match[2], ":", ".", 1), 64)
			if minuteErr == nil && secondErr == nil && seconds < 60 {
				stamps = append(stamps, float64(minutes)*60+seconds)
			}
			text = text[len(match[0]):]
		}
		for _, timestamp := range stamps {
			lines = append(lines, LyricLine{Timestamp: timestamp, Text: strings.TrimSpace(text)})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Timestamp < lines[j].Timestamp })

	return lines
}

// LoadLocalLRC looks for companion .lrc files in the same directory as the audio file.
func (m *LyricsManager) LoadLocalLRC(filePath, title string) (LyricsData, bool) {

	if filePath == "" || stringutil.IsURL(filePath) {
		return LyricsData{}, false
	}

	dir := filepath.Dir(filePath)
	ext := filepath.Ext(filePath)
	baseNoExt := strings.TrimSuffix(filePath, ext)

	candidates := []string{
		baseNoExt + ".lrc",
		baseNoExt + ".LRC",
	}
	if title != "" {
		candidates = append(candidates,
			filepath.Join(dir, title+".lrc"),
			filepath.Join(dir, title+".LRC"),
		)
	}

	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err == nil && !info.IsDir() {
			content, err := os.ReadFile(cand)
			if err == nil && len(content) > 0 {
				raw := string(content)
				synced := ParseSyncedLyrics(raw)
				return LyricsData{
					PlainLyrics:  raw,
					SyncedLyrics: synced,
					HasSynced:    len(synced) > 0,
				}, true
			}
		}
	}

	return LyricsData{}, false
}

// FetchLyrics searches local companion files, lrclib.net, and cache for lyrics matching artist and title.
func (m *LyricsManager) FetchLyrics(artist, title string, duration float64) (LyricsData, error) {
	return m.FetchLyricsWithFile("", artist, title, duration)
}

// FetchLyricsWithFile searches local companion .lrc files first, then offline disk cache, then lrclib.net.
func (m *LyricsManager) FetchLyricsWithFile(filePath, artist, title string, duration float64) (LyricsData, error) {
	if artist == "" && title != "" {
		artist, title = stringutil.CleanTrackTitle(title)
	}

	// 1. Try local companion .lrc file first if this is a local audio file
	if filePath != "" && !stringutil.IsURL(filePath) {
		if localData, ok := m.LoadLocalLRC(filePath, title); ok {
			return localData, nil
		}
	}

	// 2. Check offline cache: if cached lyrics are already synced, return immediately
	cached, hasCached := m.GetCachedLyrics(artist, title)
	if hasCached && cached.HasSynced {
		return cached, nil
	}

	// 3. Try exact match /api/get
	data, err := m.fetchExact(artist, title, duration)
	if err == nil && data.HasSynced {
		m.saveToCache(artist, title, data)
		return data, nil
	}

	// 4. Try search fallback /api/search?q= to prioritize finding synchronized lyrics
	query := title
	if artist != "" {
		query = artist + " " + title
	}
	searchData, searchErr := m.fetchSearch(query)
	if searchErr == nil && searchData.HasSynced {
		m.saveToCache(artist, title, searchData)
		return searchData, nil
	}

	// 5. If neither source had synced lyrics, fall back to plain lyrics (exact first, then search)
	if err == nil && data.PlainLyrics != "" {
		m.saveToCache(artist, title, data)
		return data, nil
	}
	if searchErr == nil && searchData.PlainLyrics != "" {
		m.saveToCache(artist, title, searchData)
		return searchData, nil
	}

	// 6. If online fetch failed but we had cached plain lyrics, use them
	if hasCached && (cached.PlainLyrics != "" || cached.HasSynced) {
		return cached, nil
	}

	if err != nil && searchErr != nil {
		return LyricsData{}, errors.Join(err, searchErr)
	}
	return LyricsData{}, nil
}

func (m *LyricsManager) fetchExact(artist, title string, duration float64) (LyricsData, error) {
	var data LyricsData
	params := url.Values{}
	params.Set("track_name", title)
	if artist != "" {
		params.Set("artist_name", artist)
	}
	if duration > 0 {
		params.Set("duration", strconv.Itoa(int(duration)))
	}

	reqURL := "https://lrclib.net/api/get?" + params.Encode()
	resp, err := m.client.Get(reqURL)
	if err != nil {
		return data, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return data, fmt.Errorf("status %d", resp.StatusCode)
	}

	var res lrclibResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return data, err
	}

	if res.SyncedLyrics != "" {
		data.SyncedLyrics = ParseSyncedLyrics(res.SyncedLyrics)
		data.HasSynced = len(data.SyncedLyrics) > 0
	}
	data.PlainLyrics = res.PlainLyrics
	if data.PlainLyrics == "" && len(data.SyncedLyrics) > 0 {
		var sb strings.Builder
		for idx, line := range data.SyncedLyrics {
			if idx > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(line.Text)
		}
		data.PlainLyrics = sb.String()
	}
	return data, nil
}

func (m *LyricsManager) fetchSearch(query string) (LyricsData, error) {
	var data LyricsData
	reqURL := "https://lrclib.net/api/search?q=" + url.QueryEscape(query)
	resp, err := m.client.Get(reqURL)
	if err != nil {
		return data, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return data, fmt.Errorf("status %d", resp.StatusCode)
	}

	var candidates []lrclibResponse
	if err := json.NewDecoder(resp.Body).Decode(&candidates); err != nil || len(candidates) == 0 {
		return data, fmt.Errorf("no results")
	}

	// Pick first candidate with synced lyrics or first candidate with plain lyrics
	var chosen lrclibResponse
	for _, c := range candidates {
		if c.SyncedLyrics != "" {
			chosen = c
			break
		}
	}
	if chosen.SyncedLyrics == "" && len(candidates) > 0 {
		chosen = candidates[0]
	}

	if chosen.SyncedLyrics != "" {
		data.SyncedLyrics = ParseSyncedLyrics(chosen.SyncedLyrics)
		data.HasSynced = len(data.SyncedLyrics) > 0
	}
	data.PlainLyrics = chosen.PlainLyrics
	if data.PlainLyrics == "" && len(data.SyncedLyrics) > 0 {
		var sb strings.Builder
		for idx, line := range data.SyncedLyrics {
			if idx > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(line.Text)
		}
		data.PlainLyrics = sb.String()
	}
	return data, nil
}
