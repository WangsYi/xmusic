package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Client is a pure-Go OpenAI-compatible HTTP client.
// It intentionally omits deprecated sampling parameters (temperature, top_p, top_k)
// for broader model compatibility.
type Client struct {
	baseURL        string
	apiKey         string
	chatModel      string
	embeddingModel string
	httpClient     *http.Client
}

func NewClient(cfg Config) *Client {
	return &Client{
		baseURL:        strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:         strings.TrimSpace(cfg.APIKey),
		chatModel:      strings.TrimSpace(cfg.ChatModel),
		embeddingModel: strings.TrimSpace(cfg.EmbeddingModel),
		httpClient:     &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	if c.baseURL == "" {
		return nil, errors.New("ai base_url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("list models HTTP %d: %s", resp.StatusCode, truncateErr(body))
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode models: %w", err)
	}
	out := make([]string, 0, len(parsed.Data))
	seen := make(map[string]bool, len(parsed.Data))
	for _, m := range parsed.Data {
		id := strings.TrimSpace(m.ID)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (c *Client) ChatJSON(ctx context.Context, systemPrompt, userPrompt string, out any) error {
	if c.baseURL == "" || c.chatModel == "" {
		return errors.New("ai chat model or base_url not configured")
	}
	raw, err := c.chatRaw(ctx, systemPrompt, userPrompt)
	if err != nil {
		return err
	}
	clean := stripCodeFences(raw)
	if err := json.Unmarshal([]byte(clean), out); err == nil {
		return nil
	}
	// One strict retry asking for pure JSON only.
	retryRaw, err := c.chatRaw(ctx, systemPrompt+"\n严格规则：只输出合法 JSON 对象，不要输出 Markdown 代码块或任何解释文字。", userPrompt)
	if err != nil {
		return err
	}
	retryClean := stripCodeFences(retryRaw)
	if err := json.Unmarshal([]byte(retryClean), out); err != nil {
		return fmt.Errorf("invalid json from chat model: %w (snippet: %s)", err, truncateErr([]byte(retryClean)))
	}
	return nil
}

func (c *Client) chatRaw(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	msgs := make([]map[string]string, 0, 2)
	if strings.TrimSpace(systemPrompt) != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": systemPrompt})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": userPrompt})

	// Deliberately omit temperature, top_p, and top_k (unsupported by Gemini 3.5/3.6).
	payload := map[string]any{
		"model":    c.chatModel,
		"messages": msgs,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("chat completions HTTP %d: %s", resp.StatusCode, truncateErr(respBody))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("decode chat response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("chat response contained no choices")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func (c *Client) Embed(ctx context.Context, inputs []string, dim int) ([][]float32, error) {
	if c.baseURL == "" || c.embeddingModel == "" {
		return nil, errors.New("ai embedding model or base_url not configured")
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	payload := map[string]any{
		"model": c.embeddingModel,
		"input": inputs,
	}
	if dim > 0 {
		payload["dimensions"] = dim
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/embeddings", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embeddings HTTP %d: %s", resp.StatusCode, truncateErr(respBody))
	}

	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("decode embeddings response: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, fmt.Errorf("embeddings count mismatch: want %d got %d", len(inputs), len(parsed.Data))
	}
	vecs := make([][]float32, len(inputs))
	for i, d := range parsed.Data {
		idx := d.Index
		if idx < 0 || idx >= len(inputs) {
			idx = i
		}
		vecs[idx] = NormalizeL2(d.Embedding)
	}
	return vecs, nil
}

func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		s = strings.TrimSpace(s)
	}
	// Trim any preamble/trailing commentary outside outermost JSON object/array.
	startObj := strings.IndexByte(s, '{')
	endObj := strings.LastIndexByte(s, '}')
	if startObj >= 0 && endObj > startObj {
		return s[startObj : endObj+1]
	}
	return s
}

func truncateErr(b []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(b), "\n", " "))
	if len(s) > 220 {
		return s[:220] + "..."
	}
	return s
}
