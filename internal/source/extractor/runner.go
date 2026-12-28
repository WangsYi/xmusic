package extractor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"xmusic/internal/source"
)

const (
	defaultRunnerTimeout = 30 * time.Second
	maxOutputBytes       = 8 << 20 // 8 MiB
)

// searchPrefixRe matches standard yt-dlp search prefixes like "ytsearch:", "scsearch10:", etc.
// No platform names are hardcoded in the core repo.
var searchPrefixRe = regexp.MustCompile(`^[a-z0-9]{2,20}search\d*:$`)

// Status reports host availability of the generic media extractor binary.
type Status struct {
	Available  bool   `json:"available"`
	BinaryPath string `json:"binary_path,omitempty"`
	JSRuntime  string `json:"js_runtime,omitempty"`
}

// CallOptions supplies bounded, allowlisted runtime parameters to a single extractor call.
type CallOptions struct {
	ProxyURL   string
	Referer    string
	CookiesTxt string
	Quality    string
	MaxItems   int
}

// ProbeEntry represents one media item returned by the extractor (single track or playlist item).
type ProbeEntry struct {
	ID          string
	Title       string
	Artist      string
	Description string
	DurationMS  int64
	CoverURL    string
	WebURL     string
	StreamURL  string
	Format     string
	Codec      string
	BitrateKbp int
	Headers    map[string]string
	Chapters   []source.ViewPoint
}

// ProbeResult represents normalized metadata from a yt-dlp --dump-single-json call.
type ProbeResult struct {
	IsPlaylist bool
	ID         string
	Title      string
	Artist     string
	CoverURL   string
	WebURL     string
	Entries    []ProbeEntry
}

// CommandFunc runs the extractor executable directly (never via a shell).
type CommandFunc func(ctx context.Context, bin string, args []string) ([]byte, error)

// Runner executes yt-dlp safely with strict argument allowlisting, no shell invocation,
// bounded output size, timeouts, and a concurrency semaphore.
type Runner struct {
	mu         sync.RWMutex
	binaryPath string
	jsRuntime  string
	sem        chan struct{}
	timeout    time.Duration
	execFn     CommandFunc
}

func NewRunner(binaryPath string, maxConcurrent int) *Runner {
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		if found, err := exec.LookPath("yt-dlp"); err == nil {
			bin = found
		}
	}
	jsRT := detectJSRuntime()
	return &Runner{
		binaryPath: bin,
		jsRuntime:  jsRT,
		sem:        make(chan struct{}, maxConcurrent),
		timeout:    defaultRunnerTimeout,
		execFn:     defaultExec,
	}
}

func detectJSRuntime() string {
	for _, name := range []string{"deno", "node", "bun", "qjs"} {
		if p, err := exec.LookPath(name); err == nil {
			return name + ":" + p
		}
	}
	return ""
}

func (r *Runner) SetCommandFunc(fn CommandFunc) {
	r.mu.Lock()
	if fn != nil {
		r.execFn = fn
	} else {
		r.execFn = defaultExec
	}
	r.mu.Unlock()
}

func (r *Runner) Status() Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return Status{
		Available:  r.binaryPath != "",
		BinaryPath: r.binaryPath,
		JSRuntime:  r.jsRuntime,
	}
}

// ValidateSearchPrefix checks that prefix follows the safe "<extractor>search[N]:" shape.
func ValidateSearchPrefix(prefix string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(prefix))
	if p == "" {
		return "", nil
	}
	if !strings.HasSuffix(p, ":") {
		p += ":"
	}
	if !searchPrefixRe.MatchString(p) {
		return "", fmt.Errorf("无效的搜索前缀 %q（示例格式：<name>search:）", prefix)
	}
	return p, nil
}

// ValidateTargetURL ensures only http/https targets are ever passed to yt-dlp.
func ValidateTargetURL(rawURL string) (string, error) {
	s := strings.TrimSpace(rawURL)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("仅支持 http/https URL")
	}
	return s, nil
}

// ValidateProxyURL restricts proxy configuration to safe schemes.
func ValidateProxyURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("代理地址无效")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return nil
	default:
		return fmt.Errorf("代理仅支持 http/https/socks5/socks5h")
	}
}

// Search executes a flat-playlist search using an allowlisted "<name>search[N]:" prefix.
func (r *Runner) Search(ctx context.Context, prefix, query string, count int, opts CallOptions) (*ProbeResult, error) {
	cleanPrefix, err := ValidateSearchPrefix(prefix)
	if err != nil || cleanPrefix == "" {
		return nil, fmt.Errorf("搜索前缀无效或未配置")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("搜索关键词为空")
	}
	if count <= 0 || count > 50 {
		count = 20
	}
	// Replace trailing ":" with "<count>:" when caller didn't embed a number.
	base := strings.TrimSuffix(cleanPrefix, ":")
	target := fmt.Sprintf("%s%d:%s", base, count, q)
	opts.MaxItems = count
	return r.runJSON(ctx, target, true, opts)
}

// Probe extracts metadata and playable audio stream info (or playlist entries) for a URL.
func (r *Runner) Probe(ctx context.Context, targetURL string, flatPlaylist bool, opts CallOptions) (*ProbeResult, error) {
	cleanURL, err := ValidateTargetURL(targetURL)
	if err != nil {
		return nil, err
	}
	return r.runJSON(ctx, cleanURL, flatPlaylist, opts)
}

func (r *Runner) runJSON(ctx context.Context, target string, flat bool, opts CallOptions) (*ProbeResult, error) {
	r.mu.RLock()
	bin := r.binaryPath
	jsRT := r.jsRuntime
	execFn := r.execFn
	timeout := r.timeout
	r.mu.RUnlock()

	if bin == "" {
		return nil, errors.New("宿主机未检测到 yt-dlp 可执行文件")
	}
	if err := ValidateProxyURL(opts.ProxyURL); err != nil {
		return nil, err
	}

	// Acquire bounded concurrency slot.
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Strict allowlist of flags — NEVER pass user strings as raw flags, NEVER invoke a shell.
	args := []string{
		"--ignore-config",
		"--no-warnings",
		"--no-progress",
		"--dump-single-json",
		"--no-cache-dir",
	}
	if flat {
		args = append(args, "--flat-playlist")
	} else {
		args = append(args, "--no-playlist", "-f", selectFormat(opts.Quality))
	}
	if opts.MaxItems > 0 && flat {
		args = append(args, "--playlist-end", fmt.Sprintf("%d", opts.MaxItems))
	}
	if jsRT != "" {
		args = append(args, "--js-runtimes", jsRT)
	}
	if proxy := strings.TrimSpace(opts.ProxyURL); proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	if ref := strings.TrimSpace(opts.Referer); ref != "" && (strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://")) {
		args = append(args, "--add-header", "Referer:"+ref)
	}

	var cookiePath string
	if strings.TrimSpace(opts.CookiesTxt) != "" {
		tmp, err := os.CreateTemp("", "xmusic-ext-ck-*.txt")
		if err != nil {
			return nil, err
		}
		cookiePath = tmp.Name()
		defer func() { _ = os.Remove(cookiePath) }()
		if _, err := tmp.WriteString(opts.CookiesTxt); err != nil {
			_ = tmp.Close()
			return nil, err
		}
		_ = tmp.Close()
		_ = os.Chmod(cookiePath, 0o600)
		args = append(args, "--cookies", cookiePath)
	}

	// "--" terminates flag parsing so target can never be interpreted as an option.
	args = append(args, "--", target)

	out, err := execFn(runCtx, bin, args)
	if err != nil {
		return nil, err
	}
	return parseProbeJSON(out)
}

func selectFormat(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "low":
		return "bestaudio[ext=m4a][abr<=96]/bestaudio[acodec^=mp4a][abr<=96]/bestaudio[abr<=96]/bestaudio/best"
	case "standard":
		return "bestaudio[ext=m4a][abr<=160]/bestaudio[acodec^=mp4a][abr<=160]/bestaudio[abr<=160]/bestaudio/best"
	default:
		return "bestaudio[ext=m4a]/bestaudio[acodec^=mp4a]/bestaudio/best"
	}
}

func defaultExec(ctx context.Context, bin string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &stdout, max: maxOutputBytes}
	cmd.Stderr = &limitedBuffer{buf: &stderr, max: 64 << 10}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 240 {
			msg = msg[:240]
		}
		if msg != "" {
			return nil, fmt.Errorf("yt-dlp 执行失败: %s", msg)
		}
		return nil, fmt.Errorf("yt-dlp 执行失败: %w", err)
	}
	return stdout.Bytes(), nil
}

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.max {
		rem := l.max - l.buf.Len()
		if rem > 0 {
			_, _ = l.buf.Write(p[:rem])
		}
		return 0, errors.New("yt-dlp output exceeded size limit")
	}
	return l.buf.Write(p)
}

type rawProbeDoc struct {
	Type        string            `json:"_type"`
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Uploader    string            `json:"uploader"`
	Channel     string            `json:"channel"`
	Artist      string            `json:"artist"`
	Description string            `json:"description"`
	Duration    float64           `json:"duration"`
	Thumbnail   string            `json:"thumbnail"`
	WebpageURL  string            `json:"webpage_url"`
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	ACodec      string            `json:"acodec"`
	ABR         float64           `json:"abr"`
	HTTPHeaders map[string]string `json:"http_headers"`
	Chapters    []struct {
		Title     string  `json:"title"`
		StartTime float64 `json:"start_time"`
		EndTime   float64 `json:"end_time"`
	} `json:"chapters"`
	Entries []rawProbeDoc `json:"entries"`
}

func parseProbeJSON(data []byte) (*ProbeResult, error) {
	var doc rawProbeDoc
	if err := json.Unmarshal(bytes.TrimSpace(data), &doc); err != nil {
		return nil, fmt.Errorf("解析 yt-dlp JSON 失败: %w", err)
	}
	toEntry := func(d rawProbeDoc) ProbeEntry {
		artist := firstStr(d.Artist, d.Uploader, d.Channel)
		webURL := firstStr(d.WebpageURL)
		streamURL := ""
		if d.Type != "playlist" {
			streamURL = strings.TrimSpace(d.URL)
		}
		chapters := make([]source.ViewPoint, 0, len(d.Chapters))
		for _, ch := range d.Chapters {
			chapters = append(chapters, source.ViewPoint{
				Title:   strings.TrimSpace(ch.Title),
				StartMS: int64(ch.StartTime * 1000),
				EndMS:   int64(ch.EndTime * 1000),
			})
		}
		return ProbeEntry{
			ID:          strings.TrimSpace(d.ID),
			Title:       strings.TrimSpace(d.Title),
			Artist:      strings.TrimSpace(artist),
			Description: strings.TrimSpace(d.Description),
			DurationMS:  int64(d.Duration * 1000),
			CoverURL:   strings.TrimSpace(d.Thumbnail),
			WebURL:     webURL,
			StreamURL:  streamURL,
			Format:     strings.TrimSpace(d.Ext),
			Codec:      strings.TrimSpace(d.ACodec),
			BitrateKbp: int(d.ABR),
			Headers:    d.HTTPHeaders,
			Chapters:   chapters,
		}
	}

	if doc.Type == "playlist" || len(doc.Entries) > 0 {
		entries := make([]ProbeEntry, 0, len(doc.Entries))
		for _, e := range doc.Entries {
			if e.Title == "" && e.ID == "" && e.URL == "" {
				continue
			}
			ent := toEntry(e)
			if ent.WebURL == "" && strings.HasPrefix(e.URL, "http") {
				ent.WebURL = e.URL
			}
			entries = append(entries, ent)
		}
		return &ProbeResult{
			IsPlaylist: true,
			ID:         strings.TrimSpace(doc.ID),
			Title:      strings.TrimSpace(doc.Title),
			Artist:     firstStr(doc.Artist, doc.Uploader, doc.Channel),
			CoverURL:   strings.TrimSpace(doc.Thumbnail),
			WebURL:     strings.TrimSpace(doc.WebpageURL),
			Entries:    entries,
		}, nil
	}

	ent := toEntry(doc)
	return &ProbeResult{
		IsPlaylist: false,
		ID:         ent.ID,
		Title:      ent.Title,
		Artist:     ent.Artist,
		CoverURL:   ent.CoverURL,
		WebURL:     ent.WebURL,
		Entries:    []ProbeEntry{ent},
	}, nil
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// NormalizeSourceID guarantees safe, lowercase IDs for user-configured extractor sources.
func NormalizeSourceID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return ""
	}
	if !strings.HasPrefix(out, "ext-") {
		out = filepath.Base(out)
	}
	return out
}
