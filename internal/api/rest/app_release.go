package rest

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const androidAPKFileName = "xmusic-latest.apk"
const androidManifestFileName = "latest.json"

// AndroidReleaseInfo describes the latest self-hosted Android thin-shell APK.
type AndroidReleaseInfo struct {
	Available    bool   `json:"available"`
	VersionName  string `json:"version_name,omitempty"`
	VersionCode  int    `json:"version_code,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
	DownloadURL  string `json:"download_url,omitempty"`
	ReleaseNotes string `json:"release_notes,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

func (s *Server) androidReleaseDir() string {
	if s.androidReleasesDir != "" {
		return s.androidReleasesDir
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = strings.TrimSpace(s.cfg.Storage.DataDir)
	}
	if dataDir == "" {
		return filepath.Join("releases", "android")
	}
	return filepath.Clean(filepath.Join(dataDir, "..", "releases", "android"))
}

func (s *Server) handleAppVersion(w http.ResponseWriter, r *http.Request) {
	dir := s.androidReleaseDir()
	apkPath := filepath.Join(dir, androidAPKFileName)
	st, err := os.Stat(apkPath)
	if err != nil || st.IsDir() {
		writeJSON(w, http.StatusOK, map[string]any{
			"android": AndroidReleaseInfo{Available: false},
		})
		return
	}

	info := AndroidReleaseInfo{
		Available:   true,
		SizeBytes:   st.Size(),
		DownloadURL: "/app/" + androidAPKFileName,
		UpdatedAt:   st.ModTime().Unix(),
	}

	metaPath := filepath.Join(dir, androidManifestFileName)
	if raw, readErr := os.ReadFile(metaPath); readErr == nil && len(raw) > 0 {
		var meta struct {
			VersionName  string `json:"version_name"`
			VersionCode  int    `json:"version_code"`
			SizeBytes    int64  `json:"size_bytes"`
			SHA256       string `json:"sha256"`
			ReleaseNotes string `json:"release_notes"`
			UpdatedAt    int64  `json:"updated_at"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			info.VersionName = strings.TrimSpace(meta.VersionName)
			info.VersionCode = meta.VersionCode
			if meta.SHA256 != "" {
				info.SHA256 = strings.TrimSpace(meta.SHA256)
			}
			info.ReleaseNotes = strings.TrimSpace(meta.ReleaseNotes)
			if meta.UpdatedAt > 0 {
				info.UpdatedAt = meta.UpdatedAt
			}
			if info.SizeBytes == 0 && meta.SizeBytes > 0 {
				info.SizeBytes = meta.SizeBytes
			}
		}
	}

	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{
		"android": info,
	})
}

func (s *Server) handleDownloadAndroidAPK(w http.ResponseWriter, r *http.Request) {
	apkPath := filepath.Join(s.androidReleaseDir(), androidAPKFileName)
	f, err := os.Open(apkPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "android apk not available")
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, "android apk not available")
		return
	}

	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="XMusic-android.apk"`)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "XMusic-android.apk", st.ModTime(), f)
}
