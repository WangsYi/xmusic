package jsplugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const settingsKeyExtractorPerms = "jsplugin_extractor_perms"

type Manager struct {
	pluginsDir   string
	timeout      time.Duration
	allowPrivate bool
	store        repo.Store
	registry     *source.Registry

	mu        sync.RWMutex
	bridge    ExtractorBridge
	extPerms  map[string]bool
}

func NewManager(pluginsDir string, timeoutSec int, allowPrivate bool, store repo.Store, registry *source.Registry) *Manager {
	if timeoutSec <= 0 {
		timeoutSec = 10
	}
	return &Manager{
		pluginsDir:   pluginsDir,
		timeout:      time.Duration(timeoutSec) * time.Second,
		allowPrivate: allowPrivate,
		store:        store,
		registry:     registry,
		extPerms:     make(map[string]bool),
	}
}

func (m *Manager) PluginsDir() string { return m.pluginsDir }

func (m *Manager) SetExtractorBridge(bridge ExtractorBridge) {
	m.mu.Lock()
	m.bridge = bridge
	m.mu.Unlock()
}

func (m *Manager) syncRefererRules() {
	if m.registry == nil {
		return
	}
	var rules []ext.RefererRule
	for _, prov := range m.registry.List() {
		if rp, ok := prov.(source.RefererRulesProvider); ok {
			for _, r := range rp.RefererRules() {
				rules = append(rules, ext.RefererRule{
					HostSuffix: r.HostSuffix,
					Referer:    r.Referer,
				})
			}
		}
	}
	ext.SetDynamicRefererRules(rules)
}

func (m *Manager) loadPermsLocked(ctx context.Context) {
	if m.store == nil {
		return
	}
	raw, err := m.store.GetAppSetting(ctx, settingsKeyExtractorPerms)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var perms map[string]bool
	if err := json.Unmarshal([]byte(raw), &perms); err == nil && perms != nil {
		m.extPerms = perms
	}
}

func (m *Manager) ExtractorAllowed(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.extPerms[id]
}

func (m *Manager) SetExtractorAllowed(ctx context.Context, id string, allow bool) error {
	rec, err := m.store.GetSourcePlugin(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.extPerms == nil {
		m.extPerms = make(map[string]bool)
	}
	if allow {
		m.extPerms[id] = true
	} else {
		delete(m.extPerms, id)
	}
	raw, _ := json.Marshal(m.extPerms)
	bridge := m.bridge
	m.mu.Unlock()

	if err := m.store.SetAppSetting(ctx, settingsKeyExtractorPerms, string(raw)); err != nil {
		return err
	}
	if rec.Enabled && rec.FilePath != "" {
		code, err := os.ReadFile(rec.FilePath)
		if err != nil {
			return err
		}
		plug, err := NewPlugin(string(code), m.timeout, m.allowPrivate)
		if err != nil {
			return err
		}
		plug.SetExtractorBridge(bridge, allow)
		m.registry.Register(plug)
		m.syncRefererRules()
	}
	return nil
}

func (m *Manager) ReloadAll(ctx context.Context) (int, error) {
	if err := m.LoadAll(ctx); err != nil {
		return 0, err
	}
	count := 0
	for _, prov := range m.registry.List() {
		if _, ok := prov.(*Plugin); ok {
			count++
		}
	}
	return count, nil
}

func (m *Manager) LoadAll(ctx context.Context) error {
	m.mu.Lock()
	m.loadPermsLocked(ctx)
	bridge := m.bridge
	m.mu.Unlock()

	list, err := m.store.ListSourcePlugins(ctx)
	if err != nil {
		return err
	}
	knownByPath := make(map[string]domain.SourcePlugin, len(list))
	knownByID := make(map[string]domain.SourcePlugin, len(list))
	for _, rec := range list {
		knownByID[rec.ID] = rec
		if rec.FilePath != "" {
			knownByPath[filepath.Clean(rec.FilePath)] = rec
		}
		if !rec.Enabled || rec.Kind != "js" || rec.FilePath == "" {
			continue
		}
		code, err := os.ReadFile(rec.FilePath)
		if err != nil {
			slog.Warn("jsplugin file missing", "id", rec.ID, "path", rec.FilePath, "err", err)
			continue
		}
		plug, err := NewPlugin(string(code), m.timeout, m.allowPrivate)
		if err != nil {
			slog.Warn("jsplugin load failed", "id", rec.ID, "err", err)
			continue
		}
		sum := sha256.Sum256(code)
		sha := hex.EncodeToString(sum[:])
		if sha != rec.SHA256 || uint64(plug.Capabilities()) != rec.Capabilities || plug.Version() != rec.Version {
			rec.Version = plug.Version()
			rec.Author = plug.Author()
			rec.SHA256 = sha
			rec.Capabilities = uint64(plug.Capabilities())
			_ = m.store.UpsertSourcePlugin(ctx, &rec)
		}
		plug.SetExtractorBridge(bridge, m.ExtractorAllowed(rec.ID))
		m.registry.Register(plug)
		slog.Info("jsplugin loaded", "id", plug.ID(), "name", plug.Name(), "version", plug.Version())
	}

	// Auto-discover any *.js plugins dropped directly into pluginsDir.
	if m.pluginsDir != "" {
		entries, derr := os.ReadDir(m.pluginsDir)
		if derr == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".js") {
					continue
				}
				fullPath := filepath.Clean(filepath.Join(m.pluginsDir, ent.Name()))
				if _, seen := knownByPath[fullPath]; seen {
					continue
				}
				code, rerr := os.ReadFile(fullPath)
				if rerr != nil || len(code) == 0 || len(code) > 512*1024 {
					continue
				}
				plug, perr := NewPlugin(string(code), m.timeout, m.allowPrivate)
				if perr != nil {
					slog.Warn("jsplugin autodiscover skipped", "path", fullPath, "err", perr)
					continue
				}
				sum := sha256.Sum256(code)
				sha := hex.EncodeToString(sum[:])
				if prev, exists := knownByID[plug.ID()]; exists {
					// File moved/replaced for an existing plugin ID; preserve enabled choice.
					prev.FilePath = fullPath
					prev.Version = plug.Version()
					prev.Author = plug.Author()
					prev.SHA256 = sha
					prev.Capabilities = uint64(plug.Capabilities())
					_ = m.store.UpsertSourcePlugin(ctx, &prev)
					if prev.Enabled {
						plug.SetExtractorBridge(bridge, m.ExtractorAllowed(prev.ID))
						m.registry.Register(plug)
					}
					continue
				}
				rec := &domain.SourcePlugin{
					ID:           plug.ID(),
					Name:         plug.Name(),
					Kind:         "js",
					Version:      plug.Version(),
					Author:       plug.Author(),
					Enabled:      true,
					FilePath:     fullPath,
					SHA256:       sha,
					Capabilities: uint64(plug.Capabilities()),
				}
				if uerr := m.store.UpsertSourcePlugin(ctx, rec); uerr != nil {
					slog.Warn("jsplugin autodiscover save failed", "id", rec.ID, "err", uerr)
					continue
				}
				plug.SetExtractorBridge(bridge, m.ExtractorAllowed(rec.ID))
				m.registry.Register(plug)
				slog.Info("jsplugin autodiscovered", "id", plug.ID(), "name", plug.Name(), "path", fullPath)
			}
		}
	}
	m.syncRefererRules()
	return nil
}

func (m *Manager) InstallFromCode(ctx context.Context, code string) (*domain.SourcePlugin, error) {
	if len(code) == 0 {
		return nil, fmt.Errorf("插件代码不能为空")
	}
	if len(code) > 512*1024 {
		return nil, fmt.Errorf("插件代码超出大小限制 (512KB)")
	}

	plug, err := NewPlugin(code, m.timeout, m.allowPrivate)
	if err != nil {
		return nil, fmt.Errorf("插件校验失败: %w", err)
	}

	if err := os.MkdirAll(m.pluginsDir, 0o755); err != nil {
		return nil, err
	}
	filePath := filepath.Join(m.pluginsDir, plug.ID()+".js")
	if err := os.WriteFile(filePath, []byte(code), 0o644); err != nil {
		return nil, err
	}

	sum := sha256.Sum256([]byte(code))
	rec := &domain.SourcePlugin{
		ID:           plug.ID(),
		Name:         plug.Name(),
		Kind:         "js",
		Version:      plug.Version(),
		Author:       plug.Author(),
		Enabled:      true,
		FilePath:     filePath,
		SHA256:       hex.EncodeToString(sum[:]),
		Capabilities: uint64(plug.Capabilities()),
	}
	if err := m.store.UpsertSourcePlugin(ctx, rec); err != nil {
		return nil, err
	}
	m.mu.RLock()
	bridge := m.bridge
	allow := m.extPerms[rec.ID]
	m.mu.RUnlock()
	plug.SetExtractorBridge(bridge, allow)
	m.registry.Register(plug)
	m.syncRefererRules()
	return rec, nil
}

func (m *Manager) InstallFromURL(ctx context.Context, rawURL string) (*domain.SourcePlugin, error) {
	client := pkg.NewSafeHTTPClient(15*time.Second, m.allowPrivate)
	req, err := newGetRequest(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载插件失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载插件失败: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 512*1024 {
		return nil, fmt.Errorf("插件文件超过 512KB 上限")
	}
	return m.InstallFromCode(ctx, string(b))
}

func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) error {
	rec, err := m.store.GetSourcePlugin(ctx, id)
	if err != nil {
		return err
	}
	if err := m.store.SetSourcePluginEnabled(ctx, id, enabled); err != nil {
		return err
	}
	if enabled {
		code, err := os.ReadFile(rec.FilePath)
		if err != nil {
			return err
		}
		plug, err := NewPlugin(string(code), m.timeout, m.allowPrivate)
		if err != nil {
			return err
		}
		m.mu.RLock()
		bridge := m.bridge
		allow := m.extPerms[id]
		m.mu.RUnlock()
		plug.SetExtractorBridge(bridge, allow)
		m.registry.Register(plug)
	} else {
		m.registry.Unregister(id)
	}
	m.syncRefererRules()
	return nil
}

func (m *Manager) GetCode(ctx context.Context, id string) (*domain.SourcePlugin, string, error) {
	rec, err := m.store.GetSourcePlugin(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if rec.FilePath == "" {
		return nil, "", fmt.Errorf("插件文件路径为空")
	}
	b, err := os.ReadFile(rec.FilePath)
	if err != nil {
		return nil, "", fmt.Errorf("读取插件文件失败: %w", err)
	}
	if len(b) > 512*1024 {
		return nil, "", fmt.Errorf("插件代码超出大小限制 (512KB)")
	}
	return rec, string(b), nil
}

func (m *Manager) UpdateCode(ctx context.Context, id, code string) (*domain.SourcePlugin, error) {
	rec, err := m.store.GetSourcePlugin(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(code) == 0 {
		return nil, fmt.Errorf("插件代码不能为空")
	}
	if len(code) > 512*1024 {
		return nil, fmt.Errorf("插件代码超出大小限制 (512KB)")
	}
	plug, err := NewPlugin(code, m.timeout, m.allowPrivate)
	if err != nil {
		return nil, fmt.Errorf("插件校验失败: %w", err)
	}
	if plug.ID() != rec.ID {
		return nil, fmt.Errorf("修改后的 platform 对应插件 ID 为 %s，与当前 %s 不一致（请保留原 platform 名或重新安装为新插件）", plug.ID(), rec.ID)
	}
	filePath := rec.FilePath
	if filePath == "" {
		if err := os.MkdirAll(m.pluginsDir, 0o755); err != nil {
			return nil, err
		}
		filePath = filepath.Join(m.pluginsDir, rec.ID+".js")
	}
	if err := os.WriteFile(filePath, []byte(code), 0o644); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(code))
	rec.Name = plug.Name()
	rec.Version = plug.Version()
	rec.Author = plug.Author()
	rec.FilePath = filePath
	rec.SHA256 = hex.EncodeToString(sum[:])
	rec.Capabilities = uint64(plug.Capabilities())
	if err := m.store.UpsertSourcePlugin(ctx, rec); err != nil {
		return nil, err
	}
	if rec.Enabled {
		m.mu.RLock()
		bridge := m.bridge
		allow := m.extPerms[rec.ID]
		m.mu.RUnlock()
		plug.SetExtractorBridge(bridge, allow)
		m.registry.Register(plug)
	}
	m.syncRefererRules()
	return rec, nil
}

func (m *Manager) Uninstall(ctx context.Context, id string) error {
	rec, err := m.store.GetSourcePlugin(ctx, id)
	if err == nil && rec.FilePath != "" {
		_ = os.Remove(rec.FilePath)
	}
	m.mu.Lock()
	delete(m.extPerms, id)
	raw, _ := json.Marshal(m.extPerms)
	m.mu.Unlock()
	if m.store != nil {
		_ = m.store.SetAppSetting(ctx, settingsKeyExtractorPerms, string(raw))
	}
	m.registry.Unregister(id)
	m.syncRefererRules()
	return m.store.DeleteSourcePlugin(ctx, id)
}
