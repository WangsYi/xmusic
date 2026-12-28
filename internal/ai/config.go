package ai

import (
	"context"
	"encoding/json"
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

const AccountSourceID = "ai_litellm"

const (
	DefaultBaseURL        = ""
	DefaultChatModel      = ""
	DefaultEmbeddingModel = ""
	DefaultEmbeddingDim   = 768
)

// Config holds the OpenAI-compatible AI provider configuration.
type Config struct {
	Enabled          bool   `json:"enabled"`
	BaseURL          string `json:"base_url"`
	APIKey           string `json:"api_key,omitempty"`
	ChatModel        string `json:"chat_model"`
	EmbeddingModel   string `json:"embedding_model"`
	EmbeddingDim     int    `json:"embedding_dim"`
	AutoCleanOnIndex bool   `json:"auto_clean_on_index"`
	AutoTagOnIndex   bool   `json:"auto_tag_on_index"`
	AutoEmbedOnIndex bool   `json:"auto_embed_on_index"`
}

// PublicConfig is safe for HTTP responses (never exposes raw APIKey).
type PublicConfig struct {
	Enabled          bool   `json:"enabled"`
	BaseURL          string `json:"base_url"`
	HasAPIKey        bool   `json:"has_api_key"`
	ChatModel        string `json:"chat_model"`
	EmbeddingModel   string `json:"embedding_model"`
	EmbeddingDim     int    `json:"embedding_dim"`
	AutoCleanOnIndex bool   `json:"auto_clean_on_index"`
	AutoTagOnIndex   bool   `json:"auto_tag_on_index"`
	AutoEmbedOnIndex bool   `json:"auto_embed_on_index"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:          false,
		BaseURL:          DefaultBaseURL,
		ChatModel:        DefaultChatModel,
		EmbeddingModel:   DefaultEmbeddingModel,
		EmbeddingDim:     DefaultEmbeddingDim,
		AutoCleanOnIndex: true,
		AutoTagOnIndex:   true,
		AutoEmbedOnIndex: true,
	}
}

func NormalizeConfig(cfg Config) Config {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.ChatModel = strings.TrimSpace(cfg.ChatModel)
	if cfg.ChatModel == "" {
		cfg.ChatModel = DefaultChatModel
	}
	cfg.EmbeddingModel = strings.TrimSpace(cfg.EmbeddingModel)
	if cfg.EmbeddingDim <= 0 || cfg.EmbeddingDim > 3072 {
		cfg.EmbeddingDim = DefaultEmbeddingDim
	}
	return cfg
}

func (c Config) ToPublic() PublicConfig {
	return PublicConfig{
		Enabled:          c.Enabled,
		BaseURL:          c.BaseURL,
		HasAPIKey:        c.APIKey != "",
		ChatModel:        c.ChatModel,
		EmbeddingModel:   c.EmbeddingModel,
		EmbeddingDim:     c.EmbeddingDim,
		AutoCleanOnIndex: c.AutoCleanOnIndex,
		AutoTagOnIndex:   c.AutoTagOnIndex,
		AutoEmbedOnIndex: c.AutoEmbedOnIndex,
	}
}

func LoadConfig(ctx context.Context, store repo.Store, secretKey []byte) (Config, error) {
	def := DefaultConfig()
	if store == nil {
		return def, nil
	}
	acc, err := store.GetDefaultSourceAccount(ctx, AccountSourceID)
	if err != nil {
		return def, nil
	}
	if acc.CredentialsEnc == "" {
		return def, nil
	}
	plain, err := pkg.DecryptAESGCM(secretKey, acc.CredentialsEnc)
	if err != nil {
		return def, err
	}
	var cfg Config
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return def, err
	}
	return NormalizeConfig(cfg), nil
}

func SaveConfig(ctx context.Context, store repo.Store, secretKey []byte, cfg Config) error {
	cfg = NormalizeConfig(cfg)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	enc, err := pkg.EncryptAESGCM(secretKey, raw)
	if err != nil {
		return err
	}
	acc := &domain.SourceAccount{
		ID:             AccountSourceID + "_default",
		UserID:         repo.DefaultUserID,
		SourceID:       AccountSourceID,
		Label:          "OpenAI-Compatible AI Gateway",
		CredentialsEnc: enc,
		IsDefault:      true,
		Status:         "active",
	}
	return store.SaveSourceAccount(ctx, acc)
}
