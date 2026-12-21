package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
)

const suggestTimeout = 90 * time.Second
const suggestCacheTTL = time.Hour

// SuggestRequest describes one candidate download for the LLM to rate.
type SuggestRequest struct {
	Repo        string
	File        string
	SizeBytes   int64
	Quant       string
	PipelineTag string
	RamMB       int
	VramMB      int
	GpuName     string
}

// SuggestVerdict is the LLM's rating. Verdict is one of "fit", "tight" or
// "too-large", matching the heuristic levels in the UI.
type SuggestVerdict struct {
	Verdict string
	Reason  string
}

// Suggester rates whether a download fits the hardware.
type Suggester interface {
	Suggest(ctx context.Context, req SuggestRequest) (SuggestVerdict, error)
}

// NewSuggester builds the backend selected by hubSuggest, or nil when off.
func NewSuggester(cfg config.HubSuggestConfig) Suggester {
	switch cfg.Backend {
	case "api":
		return &apiSuggester{model: cfg.Model, apiKey: cfg.APIKey, client: &http.Client{Timeout: suggestTimeout}}
	case "cli":
		return &cliSuggester{command: cfg.Command}
	default:
		return nil
	}
}

func suggestPrompt(req SuggestRequest) string {
	var hw string
	if req.VramMB > 0 {
		hw = fmt.Sprintf("%d MB RAM and %d MB VRAM", req.RamMB, req.VramMB)
		if req.GpuName != "" {
			hw += " (" + req.GpuName + ")"
		}
	} else {
		hw = fmt.Sprintf("%d MB RAM and no dedicated GPU (CPU only)", req.RamMB)
	}
	use := req.PipelineTag
	if use == "" {
		use = "general chat"
	}
	return fmt.Sprintf(`A user with %s wants to download the GGUF model file %s/%s (%.1f GB, %s quantization, use case: %s) to run locally with llama-server.

Reply with exactly two lines:
VERDICT: fit|tight|too-large
REASON: one sentence, max 25 words.

fit means it runs well with room for the KV cache. tight means it loads but swaps or leaves almost no KV cache room. too-large means it will not fit in memory. Consider that roughly 70 percent of the reported RAM is usable after the OS, that the KV cache grows with context length, that K-quants beat old Q-quants at the same size, and that CPU-only inference runs about 2 to 4 GB over the file size.`,
		hw, req.Repo, req.File, float64(req.SizeBytes)/(1024*1024*1024), req.Quant, use)
}

// parseSuggestVerdict reads "VERDICT: <level>" plus a reason out of free
// text, defaulting to tight when the level is missing or unknown.
func parseSuggestVerdict(text string) SuggestVerdict {
	verdict := "tight"
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if rest, ok := strings.CutPrefix(upper, "VERDICT:"); ok {
			level := strings.ToLower(strings.TrimSpace(rest))
			level, _, _ = strings.Cut(level, " ")
			switch level {
			case "fit", "tight", "too-large", "toolarge", "too_large":
				if strings.HasPrefix(level, "too") {
					level = "too-large"
				}
				verdict = level
			}
			continue
		}
		if strings.HasPrefix(upper, "REASON:") {
			lines = append(lines, strings.TrimSpace(line[len("REASON:"):]))
		} else {
			lines = append(lines, line)
		}
	}
	reason := strings.Join(lines, " ")
	if len(reason) > 300 {
		reason = reason[:297] + "..."
	}
	return SuggestVerdict{Verdict: verdict, Reason: reason}
}

type apiSuggester struct {
	model  string
	apiKey string
	client *http.Client
}

func (s *apiSuggester) Suggest(ctx context.Context, req SuggestRequest) (SuggestVerdict, error) {
	body, err := json.Marshal(map[string]any{
		"model":      s.model,
		"max_tokens": 300,
		"messages": []map[string]string{
			{"role": "user", "content": suggestPrompt(req)},
		},
	})
	if err != nil {
		return SuggestVerdict{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(body))
	if err != nil {
		return SuggestVerdict{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", s.apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	resp, err := s.client.Do(httpReq)
	if err != nil {
		return SuggestVerdict{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SuggestVerdict{}, fmt.Errorf("decode suggest response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := resp.Status
		if out.Error != nil && out.Error.Message != "" {
			msg = out.Error.Message
		}
		return SuggestVerdict{}, fmt.Errorf("suggest API: %s", msg)
	}
	if len(out.Content) == 0 {
		return SuggestVerdict{}, fmt.Errorf("suggest API: empty response")
	}
	return parseSuggestVerdict(out.Content[0].Text), nil
}

type cliSuggester struct {
	command string
}

func (s *cliSuggester) Suggest(ctx context.Context, req SuggestRequest) (SuggestVerdict, error) {
	ctx, cancel := context.WithTimeout(ctx, suggestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", s.command)
	cmd.Env = append(cmd.Environ(), "PROMPT="+suggestPrompt(req))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return SuggestVerdict{}, fmt.Errorf("suggest command: %s", msg)
	}
	return parseSuggestVerdict(stdout.String()), nil
}

// CachedSuggester wraps a backend with a process-level verdict cache keyed
// by hardware and file, so expanding a repo or revisiting it does not spend
// another LLM call. Nil when suggestions are off.
type CachedSuggester struct {
	inner Suggester
	cache suggestCache
}

// NewCachedSuggester builds the backend selected by hubSuggest, or nil when
// off. The cache lives as long as the Server that owns it.
func NewCachedSuggester(cfg config.HubSuggestConfig) *CachedSuggester {
	inner := NewSuggester(cfg)
	if inner == nil {
		return nil
	}
	return &CachedSuggester{inner: inner}
}

// Suggest returns the cached verdict when fresh, else asks the backend.
func (s *CachedSuggester) Suggest(ctx context.Context, req SuggestRequest) (SuggestVerdict, error) {
	if v, ok := s.cache.get(req); ok {
		return v, nil
	}
	v, err := s.inner.Suggest(ctx, req)
	if err != nil {
		return SuggestVerdict{}, err
	}
	s.cache.set(req, v)
	return v, nil
}

// suggestCache memoizes verdicts by hardware and file so expanding a repo or
// revisiting it does not spend another LLM call.
type suggestCache struct {
	mu      sync.Mutex
	entries map[string]cachedVerdict
}

type cachedVerdict struct {
	verdict   SuggestVerdict
	expiresAt time.Time
}

func (c *suggestCache) key(req SuggestRequest) string {
	return fmt.Sprintf("%s|%s|%d|%d|%d", req.Repo, req.File, req.SizeBytes, req.RamMB, req.VramMB)
}

func (c *suggestCache) get(req SuggestRequest) (SuggestVerdict, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[c.key(req)]
	if !ok || time.Now().After(e.expiresAt) {
		return SuggestVerdict{}, false
	}
	return e.verdict, true
}

func (c *suggestCache) set(req SuggestRequest, v SuggestVerdict) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]cachedVerdict{}
	}
	if len(c.entries) > 500 {
		c.entries = map[string]cachedVerdict{}
	}
	c.entries[c.key(req)] = cachedVerdict{verdict: v, expiresAt: time.Now().Add(suggestCacheTTL)}
}
