package nativeapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const dataDirPointerFile = "data-dir.json"

// DataDirConfig records the user-selected root directory for XMusic local data,
// cache, archives, plugins, and config.yaml.
type DataDirConfig struct {
	DataDir  string `json:"data_dir"`
	ChosenAt string `json:"chosen_at"`
}

// DataDirPointerPath returns the path to the tiny bootstrap pointer file stored
// inside the OS default user config directory (e.g. %APPDATA%/XMusic/data-dir.json).
func DataDirPointerPath(bootstrapDir string) string {
	return filepath.Join(strings.TrimSpace(bootstrapDir), dataDirPointerFile)
}

// ResolveStartupDataDir determines which data directory to use on launch.
// Priority:
//  1. Explicit CLI flag (--data-dir)
//  2. Environment variable (XMUSIC_DESKTOP_DATA_DIR)
//  3. Saved pointer file (<bootstrapDir>/data-dir.json)
//  4. Existing legacy database (<bootstrapDir>/data/xmusic.db) — auto-records pointer
//     so upgrading users are never interrupted.
//
// When none of the above exist (fresh install / first run), needsPrompt is true.
func ResolveStartupDataDir(bootstrapDir, flagDir, envDir string) (dir string, needsPrompt bool) {
	if d := strings.TrimSpace(flagDir); d != "" {
		return filepath.Clean(d), false
	}
	if d := strings.TrimSpace(envDir); d != "" {
		return filepath.Clean(d), false
	}
	bootstrapDir = strings.TrimSpace(bootstrapDir)
	if bootstrapDir == "" {
		return "", true
	}

	// Check saved pointer file.
	if saved, err := LoadDataDirConfig(bootstrapDir); err == nil && strings.TrimSpace(saved.DataDir) != "" {
		return filepath.Clean(saved.DataDir), false
	}

	// Seamless upgrade: if <bootstrapDir>/data/xmusic.db already exists, keep using it.
	legacyDB := filepath.Join(bootstrapDir, "data", "xmusic.db")
	if info, err := os.Stat(legacyDB); err == nil && !info.IsDir() {
		_ = SaveDataDirConfig(bootstrapDir, bootstrapDir)
		return filepath.Clean(bootstrapDir), false
	}

	return filepath.Clean(bootstrapDir), true
}

// LoadDataDirConfig reads <bootstrapDir>/data-dir.json.
func LoadDataDirConfig(bootstrapDir string) (DataDirConfig, error) {
	var cfg DataDirConfig
	data, err := os.ReadFile(DataDirPointerPath(bootstrapDir))
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	return cfg, nil
}

// ValidateWritableDir ensures dir exists and can be written to.
func ValidateWritableDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("数据目录不能为空")
	}
	cleaned := filepath.Clean(dir)
	if err := os.MkdirAll(cleaned, 0o755); err != nil {
		return fmt.Errorf("无法创建目录：%w", err)
	}
	probe, err := os.CreateTemp(cleaned, ".xmusic-write-test-*")
	if err != nil {
		return fmt.Errorf("目录不可写：%w", err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// SaveDataDirConfig validates dataDir is writable and atomically writes data-dir.json
// inside bootstrapDir.
func SaveDataDirConfig(bootstrapDir, dataDir string) error {
	bootstrapDir = strings.TrimSpace(bootstrapDir)
	if bootstrapDir == "" {
		return errors.New("bootstrap directory is empty")
	}
	cleaned := filepath.Clean(strings.TrimSpace(dataDir))
	if err := ValidateWritableDir(cleaned); err != nil {
		return err
	}
	if err := os.MkdirAll(bootstrapDir, 0o755); err != nil {
		return fmt.Errorf("无法创建配置目录：%w", err)
	}
	payload := DataDirConfig{
		DataDir:  cleaned,
		ChosenAt: time.Now().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	dst := DataDirPointerPath(bootstrapDir)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		if err := os.Rename(tmp, dst); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return os.WriteFile(dst, data, 0o600)
}
