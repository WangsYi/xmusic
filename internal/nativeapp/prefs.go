package nativeapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const prefsFileName = "native-prefs.json"

// LoadNativePrefs reads <dir>/native-prefs.json, falling back gracefully to defaults.
func LoadNativePrefs(dir string) NativePrefs {
	def := DefaultNativePrefs()
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return def
	}
	data, err := os.ReadFile(filepath.Join(dir, prefsFileName))
	if err != nil {
		return def
	}
	p := def
	if err := json.Unmarshal(data, &p); err != nil {
		return def
	}
	return normalizeNativePrefs(p)
}

// SaveNativePrefs atomically writes <dir>/native-prefs.json.
func SaveNativePrefs(dir string, prefs NativePrefs) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	prefs = normalizeNativePrefs(prefs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, prefsFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return os.WriteFile(path, data, 0o600)
}

func normalizeNativePrefs(p NativePrefs) NativePrefs {
	p.LyricsPrefs = NormalizeLyricsPrefs(p.LyricsPrefs)
	if p.Volume < 0 {
		p.Volume = 0
	} else if p.Volume > 1 {
		p.Volume = 1
	}
	switch p.PlayMode {
	case PlayModeSequence, PlayModeShuffle, PlayModeRepeat:
	default:
		p.PlayMode = PlayModeSequence
	}
	switch p.LastTab {
	case TabDiscover, TabCharts, TabLibrary, TabPlaylists, TabSearch, TabSettings:
	default:
		p.LastTab = TabDiscover
	}
	return p
}
