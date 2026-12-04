package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vibe-fi/internal/utils/atomicfile"
	"vibe-fi/internal/utils/filelock"
)

const stateFormat = "2"

// SessionState stores persistent session settings from state.ini.
type SessionState struct {
	Path                   string
	Title                  string
	Position               float64
	Volume                 int
	Playlist               string
	Index                  int
	Theme                  string
	Visualizer             int
	Autoplay               bool
	AvailableUpdate        string
	LastUpdateCheck        int64
	UpdateDismissedVersion string
}

// DefaultState returns the default session configuration.
func DefaultState() SessionState {
	return SessionState{
		Volume:     100,
		Index:      -1,
		Theme:      DefaultTheme,
		Visualizer: DefaultVisualizer,
		Autoplay:   true,
	}
}

// LoadState reads ~/.vibe-fi/state.ini (or fallback ~/.vibe-fi-state.ini).
func LoadState() (SessionState, error) {
	return loadState()
}

func loadState() (SessionState, error) {
	state := DefaultState()

	stateFile := filepath.Join(GetVibeDir(), "state.ini")
	f, err := os.Open(stateFile)
	if os.IsNotExist(err) {
		home, _ := os.UserHomeDir()
		if home != "" {
			f, err = os.Open(filepath.Join(home, ".vibe-fi-state.ini"))
		}
	}
	if err != nil {
		return state, err
	}
	defer f.Close()

	quoted := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.Index(line, "=")
		if eq == -1 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])

		switch key {
		case "format":
			if val != stateFormat {
				return state, fmt.Errorf("unsupported session format %q", val)
			}
			quoted = true
		case "path", "title", "playlist", "theme", "available_update", "update_dismissed":
			if quoted {
				decoded, err := strconv.Unquote(val)
				if err != nil {
					return state, fmt.Errorf("invalid %s in saved session: %w", key, err)
				}
				val = decoded
			}
			switch key {
			case "path":
				state.Path = val
			case "title":
				state.Title = val
			case "playlist":
				state.Playlist = val
			case "theme":
				state.Theme = val
			case "available_update":
				state.AvailableUpdate = val
			case "update_dismissed":
				state.UpdateDismissedVersion = val
			}
		case "position":
			if p, err := strconv.ParseFloat(val, 64); err == nil {
				state.Position = p
			}
		case "volume":
			if v, err := strconv.Atoi(val); err == nil && v >= 0 {
				state.Volume = v
			}
		case "index":
			if idx, err := strconv.Atoi(val); err == nil {
				state.Index = idx
			}
		case "visualizer":
			if viz, err := strconv.Atoi(val); err == nil {
				state.Visualizer = viz
			}
		case "autoplay":
			state.Autoplay = (val == "1" || strings.ToLower(val) == "true")
		case "last_update_check":
			if t, err := strconv.ParseInt(val, 10, 64); err == nil {
				state.LastUpdateCheck = t
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return state, err
	}

	return state, nil
}

// SaveState writes ~/.vibe-fi/state.ini in human-readable format.
func SaveState(state SessionState) error {
	return filelock.Exclusive(stateLockPath(), func() error { return saveState(state) })
}

// UpdateState changes selected fields without overwriting concurrent session updates.
func UpdateState(update func(*SessionState)) error {
	return filelock.Exclusive(stateLockPath(), func() error {
		state, err := loadState()
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		update(&state)
		return saveState(state)
	})
}

func stateLockPath() string {
	return filepath.Join(GetVibeDir(), ".state.lock")
}

func saveState(state SessionState) error {
	stateFile := filepath.Join(GetVibeDir(), "state.ini")
	var sb strings.Builder
	sb.Grow(512)
	fmt.Fprintf(&sb, "format=%s\n", stateFormat)
	fmt.Fprintf(&sb, "path=%q\n", state.Path)
	fmt.Fprintf(&sb, "title=%q\n", state.Title)
	fmt.Fprintf(&sb, "position=%.2f\n", state.Position)
	fmt.Fprintf(&sb, "volume=%d\n", state.Volume)
	fmt.Fprintf(&sb, "playlist=%q\n", state.Playlist)
	fmt.Fprintf(&sb, "index=%d\n", state.Index)
	fmt.Fprintf(&sb, "theme=%q\n", state.Theme)
	fmt.Fprintf(&sb, "visualizer=%d\n", state.Visualizer)

	autoplayVal := "0"
	if state.Autoplay {
		autoplayVal = "1"
	}
	fmt.Fprintf(&sb, "autoplay=%s\n", autoplayVal)

	if state.AvailableUpdate != "" {
		fmt.Fprintf(&sb, "available_update=%q\n", state.AvailableUpdate)
	}
	if state.LastUpdateCheck > 0 {
		fmt.Fprintf(&sb, "last_update_check=%d\n", state.LastUpdateCheck)
	}
	if state.UpdateDismissedVersion != "" {
		fmt.Fprintf(&sb, "update_dismissed=%q\n", state.UpdateDismissedVersion)
	}

	return atomicfile.Write(stateFile, 0600, func(w io.Writer) error {
		_, err := io.WriteString(w, sb.String())
		return err
	})
}
