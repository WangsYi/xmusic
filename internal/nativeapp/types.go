package nativeapp

import (
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/source"
)

// NavTab identifies the active top-level view in the native main window.
type NavTab string

const (
	TabDiscover  NavTab = "discover"
	TabCharts    NavTab = "charts"
	TabLibrary   NavTab = "library"
	TabPlaylists NavTab = "playlists"
	TabSearch    NavTab = "search"
	TabSettings  NavTab = "settings"
)

// PlayMode controls queue advancement semantics.
type PlayMode string

const (
	PlayModeSequence PlayMode = "sequence"
	PlayModeShuffle  PlayMode = "shuffle"
	PlayModeRepeat   PlayMode = "repeat"
)

// RoamMode controls recommendation radio mode.
type RoamMode string

const (
	RoamDefault  RoamMode = "default"
	RoamFamiliar RoamMode = "familiar"
	RoamExplore  RoamMode = "explore"
	RoamScene    RoamMode = "scene"
	RoamHeart    RoamMode = "heart"
)

// LibraryScope controls the KTV-style library tab.
type LibraryScope string

const (
	ScopeAll     LibraryScope = "all"
	ScopeStarred LibraryScope = "starred"
	ScopeCached  LibraryScope = "cached"
)

// PlaylistFilter filters the playlist list by category.
type PlaylistFilter string

const (
	PlaylistAll      PlaylistFilter = "all"
	PlaylistMine     PlaylistFilter = "mine"
	PlaylistImported PlaylistFilter = "imported"
	PlaylistSmart    PlaylistFilter = "smart"
	PlaylistPublic   PlaylistFilter = "public"
)

// AmbientPalette holds a dominant + secondary RGB color pair extracted from album art.
type AmbientPalette [2][3]uint8

// DefaultAmbientPalette is a refined deep-indigo/rose fallback palette.
var DefaultAmbientPalette = AmbientPalette{
	{225, 29, 72},
	{124, 58, 237},
}

// AudioLevels mirrors audioplayer.Levels without forcing UI packages to import audioplayer.
type AudioLevels struct {
	RMS  float32
	Peak float32
	Bass float32
	Mid  float32
	High float32
}

// LyricLine is a single timestamped lyric line with optional translation and romaji.
type LyricLine struct {
	TimeMS int64  `json:"time_ms"`
	Text   string `json:"text"`
	Trans  string `json:"trans,omitempty"`
	Romaji string `json:"romaji,omitempty"`
}

// LyricsPrefs controls typography, theme, and layout of the Desktop Lyrics window.
type LyricsPrefs struct {
	FontSize        int     `json:"font_size"`
	DualLine        bool    `json:"dual_line"`
	ShowTranslation bool    `json:"show_translation"`
	Theme           string  `json:"theme"` // rose | amber | cyan | snow | emerald
	Opacity         float64 `json:"opacity"`
	Align           string  `json:"align"` // center | left
	Backdrop        bool    `json:"backdrop"`
}

// DefaultLyricsPrefs returns polished default desktop lyrics settings.
func DefaultLyricsPrefs() LyricsPrefs {
	return LyricsPrefs{
		FontSize:        28,
		DualLine:        true,
		ShowTranslation: true,
		Theme:           "rose",
		Opacity:         0.96,
		Align:           "center",
		Backdrop:        false,
	}
}

// NormalizeLyricsPrefs clamps values and enforces valid enum choices.
func NormalizeLyricsPrefs(p LyricsPrefs) LyricsPrefs {
	if p.FontSize == 0 {
		p.FontSize = 28
	}
	if p.FontSize < 18 {
		p.FontSize = 18
	}
	if p.FontSize > 48 {
		p.FontSize = 48
	}
	switch strings.ToLower(strings.TrimSpace(p.Theme)) {
	case "rose", "amber", "cyan", "snow", "emerald":
		p.Theme = strings.ToLower(strings.TrimSpace(p.Theme))
	default:
		p.Theme = "rose"
	}
	if p.Opacity <= 0 {
		p.Opacity = 0.96
	}
	if p.Opacity < 0.3 {
		p.Opacity = 0.3
	}
	if p.Opacity > 1.0 {
		p.Opacity = 1.0
	}
	switch strings.ToLower(strings.TrimSpace(p.Align)) {
	case "center", "left":
		p.Align = strings.ToLower(strings.TrimSpace(p.Align))
	default:
		p.Align = "center"
	}
	return p
}

// WindowPos records an optional saved screen coordinate for overlay windows.
type WindowPos struct {
	X   int  `json:"x"`
	Y   int  `json:"y"`
	Set bool `json:"set,omitempty"`
}

// NativePrefs is persisted atomically to <UserDataDir>/native-prefs.json.
// WindowMode selects the mutually exclusive primary window presentation.
type WindowMode string

const (
	WindowModeMain  WindowMode = "main"
	WindowModeMini  WindowMode = "mini"
	WindowModeStrip WindowMode = "strip" // Minimal floating bar showing only song title & live lyric
)

type NativePrefs struct {
	LyricsPrefs       LyricsPrefs `json:"lyrics_prefs"`
	LyricsLocked      bool        `json:"lyrics_locked"`
	Volume            float64     `json:"volume"`
	Muted             bool        `json:"muted"`
	PlayMode          PlayMode    `json:"play_mode"`
	Autoplay          bool        `json:"autoplay"`
	ReplayGainEnabled bool        `json:"replay_gain_enabled"`
	LastTab           NavTab      `json:"last_tab"`
	MiniAlwaysOnTop   bool        `json:"mini_always_on_top"`
	MiniExpanded      bool        `json:"mini_expanded"`
	LyricsPos         WindowPos   `json:"lyrics_pos"`
	MiniPos           WindowPos   `json:"mini_pos"`
	StripPos          WindowPos   `json:"strip_pos"`
	CachePolicy       string      `json:"cache_policy,omitempty"`
	CacheMaxL2MB      int64       `json:"cache_max_l2_mb,omitempty"`
}

// DefaultNativePrefs returns baseline preferences for a fresh install.
func DefaultNativePrefs() NativePrefs {
	return NativePrefs{
		LyricsPrefs:       DefaultLyricsPrefs(),
		LyricsLocked:      false,
		Volume:            0.85,
		Muted:             false,
		PlayMode:          PlayModeSequence,
		Autoplay:          true,
		ReplayGainEnabled: true,
		LastTab:           TabDiscover,
		MiniAlwaysOnTop:   true,
		MiniExpanded:      false,
	}
}

// TrackRef is the UI-facing unified track snapshot (local track or cat_ catalog entry).
type TrackRef struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Artist          string `json:"artist"`
	Album           string `json:"album"`
	CoverURL        string `json:"cover_url"`
	DurationMS      int64  `json:"duration_ms"`
	PrimarySourceID string `json:"primary_source_id"`
	ExternalID      string `json:"external_id"`
	IsStarred       bool   `json:"is_starred"`
	IsDisliked      bool   `json:"is_disliked"`
	IsPinned        bool   `json:"is_pinned"`
	Cached          bool   `json:"cached"`
	IsCatalog       bool   `json:"is_catalog"`
	Reason          string `json:"reason,omitempty"`
}

// TrackRefFromView converts a domain.TrackView to a lightweight TrackRef.
func TrackRefFromView(tv domain.TrackView) TrackRef {
	return TrackRef{
		ID:              tv.ID,
		Title:           tv.Title,
		Artist:          tv.Artist,
		Album:           tv.Album,
		CoverURL:        tv.CoverURL,
		DurationMS:      tv.DurationMS,
		PrimarySourceID: tv.PrimarySourceID,
		ExternalID:      tv.ExternalID,
		IsStarred:       tv.IsStarred,
		IsDisliked:      tv.IsDisliked,
		IsPinned:        tv.IsPinned,
		Cached:          tv.Cached || tv.AssetCached,
		IsCatalog:       strings.HasPrefix(tv.ID, "cat_"),
	}
}

// SearchSourceOption describes a selectable search source (local, bilibili, youtube, plugins).
type SearchSourceOption struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Local bool   `json:"local,omitempty"`
}

// SearchResultItem wraps either a local TrackView or an upstream source.SearchItem.
type SearchResultItem struct {
	Key          string            `json:"key"`
	SourceID     string            `json:"source_id"`
	IsLocal      bool              `json:"is_local"`
	Track        *TrackRef         `json:"track,omitempty"`
	Remote       source.SearchItem `json:"remote,omitempty"`
	Title        string            `json:"title"`
	Artist       string            `json:"artist"`
	CoverURL     string            `json:"cover_url"`
	DurationMS   int64             `json:"duration_ms"`
	IsCollection bool              `json:"is_collection"`
	PlayCount    int64             `json:"play_count"`
}

// LibraryFilterState defines active library KTV-style filters.
type LibraryFilterState struct {
	Scope    LibraryScope `json:"scope"`
	Query    string       `json:"query"`
	Artist   string       `json:"artist"`
	Language string       `json:"language"`
	Genre    string       `json:"genre"`
	Mood     string       `json:"mood"`
	Scene    string       `json:"scene"`
	Era      string       `json:"era"`
	Tag      string       `json:"tag"`
	Sort     string       `json:"sort"` // recent | title | artist | play_count | affinity
}

// CatalogSyncSummary summarizes catalog auto-sync and L2 cache policy for Settings UI.
type CatalogSyncSummary struct {
	SyncEnabled       bool   `json:"sync_enabled"`
	IntervalHours     int    `json:"interval_hours"`
	Running           bool   `json:"running"`
	TotalSongs        int    `json:"total_songs"`
	MaterializedSongs int    `json:"materialized_songs"`
	LastSyncAt        int64  `json:"last_sync_at"`
	LastAdded         int    `json:"last_added"`
	LastError         string `json:"last_error,omitempty"`
	CachePolicy       string `json:"cache_policy"`
	CacheMaxL2MB      int64  `json:"cache_max_l2_mb"`
}

// BiliStatusSummary summarizes Bilibili login & traffic guard state for Settings UI.
type BiliStatusSummary struct {
	LoggedIn         bool   `json:"logged_in"`
	Username         string `json:"username"`
	MID              int64  `json:"mid"`
	VIPLabel         string `json:"vip_label"`
	CircuitOpen      bool   `json:"circuit_open"`
	RemainingSec     int    `json:"remaining_sec"`
	LastRiskCode     int    `json:"last_risk_code"`
	LastRiskMsg      string `json:"last_risk_msg"`
	RequestsLastHour int    `json:"requests_last_hour"`
}

// ToastMessage is a transient notification rendered by the UI shell.
type ToastMessage struct {
	ID      int64  `json:"id"`
	Text    string `json:"text"`
	IsError bool   `json:"is_error"`
}

// OverlayHooks lets native-ui-overlays implement lazy-create / destroy for
// Desktop Lyrics and Mini Player windows without circular imports.
type OverlayHooks struct {
	ShowMain          func()
	HideMain          func()
	IsMainVisible     func() bool
	ShowLyrics        func()
	HideLyrics        func()
	SetLyricsLocked   func(locked bool)
	ApplyLyricsPrefs  func(prefs LyricsPrefs)
	ShowMini           func()
	HideMini           func()
	ShowStrip          func()
	HideStrip          func()
	SetMiniExpanded    func(expanded bool)
	SetMiniAlwaysOnTop func(on bool)
	SetThumbBar       func(isPlaying bool)
	Quit              func()
}

// TrackListEqual compares TrackRef slices cheaply for Signal equality.
func TrackListEqual(a, b []TrackRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SearchResultsEqual compares SearchResultItem slices for Signal equality.
func SearchResultsEqual(a, b []SearchResultItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key || a[i].Title != b[i].Title || a[i].CoverURL != b[i].CoverURL {
			return false
		}
	}
	return true
}

// LyricLinesEqual compares LyricLine slices for Signal equality.
func LyricLinesEqual(a, b []LyricLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
