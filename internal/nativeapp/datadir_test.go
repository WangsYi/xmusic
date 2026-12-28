package nativeapp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveStartupDataDir(t *testing.T) {
	t.Run("flag wins", func(t *testing.T) {
		boot := t.TempDir()
		dir, prompt := ResolveStartupDataDir(boot, `D:\CustomFlag`, `E:\Env`)
		if prompt || dir != filepath.Clean(`D:\CustomFlag`) {
			t.Fatalf("got (%q, %v)", dir, prompt)
		}
	})

	t.Run("env wins over pointer", func(t *testing.T) {
		boot := t.TempDir()
		target := t.TempDir()
		if err := SaveDataDirConfig(boot, target); err != nil {
			t.Fatal(err)
		}
		dir, prompt := ResolveStartupDataDir(boot, "", `E:\Env`)
		if prompt || dir != filepath.Clean(`E:\Env`) {
			t.Fatalf("got (%q, %v)", dir, prompt)
		}
	})

	t.Run("fresh install prompts user", func(t *testing.T) {
		boot := t.TempDir()
		dir, prompt := ResolveStartupDataDir(boot, "", "")
		if !prompt {
			t.Fatalf("expected prompt=true on fresh install, got (%q, %v)", dir, prompt)
		}
		if dir != filepath.Clean(boot) {
			t.Fatalf("expected default suggestion %q, got %q", boot, dir)
		}
	})

	t.Run("saved pointer skips prompt", func(t *testing.T) {
		boot := t.TempDir()
		chosen := filepath.Join(t.TempDir(), "XMusicData")
		if err := SaveDataDirConfig(boot, chosen); err != nil {
			t.Fatal(err)
		}
		dir, prompt := ResolveStartupDataDir(boot, "", "")
		if prompt || dir != filepath.Clean(chosen) {
			t.Fatalf("got (%q, %v), want (%q, false)", dir, prompt, chosen)
		}
	})

	t.Run("existing legacy db auto-migrates pointer without prompting", func(t *testing.T) {
		boot := t.TempDir()
		dbDir := filepath.Join(boot, "data")
		if err := os.MkdirAll(dbDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dbDir, "xmusic.db"), []byte("sqlite"), 0o600); err != nil {
			t.Fatal(err)
		}
		dir, prompt := ResolveStartupDataDir(boot, "", "")
		if prompt || dir != filepath.Clean(boot) {
			t.Fatalf("got (%q, %v), want (%q, false)", dir, prompt, boot)
		}
		cfg, err := LoadDataDirConfig(boot)
		if err != nil || cfg.DataDir != filepath.Clean(boot) {
			t.Fatalf("expected pointer file written, got cfg=%+v err=%v", cfg, err)
		}
	})
}
