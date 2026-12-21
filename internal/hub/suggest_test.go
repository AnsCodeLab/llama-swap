package hub

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mostlygeek/llama-swap/internal/config"
)

func TestNewSuggester_Off(t *testing.T) {
	assert.Nil(t, NewSuggester(config.HubSuggestConfig{Backend: "off"}))
	assert.Nil(t, NewSuggester(config.HubSuggestConfig{}))
	assert.NotNil(t, NewSuggester(config.HubSuggestConfig{Backend: "api", Model: "m", APIKey: "k"}))
	assert.NotNil(t, NewSuggester(config.HubSuggestConfig{Backend: "cli", Command: "omp -p \"$PROMPT\""}))
}

func TestSuggestPrompt(t *testing.T) {
	p := suggestPrompt(SuggestRequest{
		Repo: "org/model", File: "model-Q4_K_M.gguf", SizeBytes: 5 * 1024 * 1024 * 1024,
		Quant: "Q4_K_M", PipelineTag: "text-generation", RamMB: 32768, VramMB: 12288, GpuName: "RTX 4070",
	})
	for _, want := range []string{"org/model", "Q4_K_M", "RTX 4070", "VERDICT", "32768"} {
		assert.Contains(t, p, want)
	}
}

func TestParseSuggestVerdict(t *testing.T) {
	for _, tc := range []struct {
		name, text, verdict, reason string
	}{
		{"exact", "VERDICT: fit\nREASON: Plenty of room for weights and KV cache.", "fit", "Plenty of room"},
		{"case", "verdict: Too-Large\nreason: Exceeds memory.", "too-large", "Exceeds memory"},
		{"missing", "Looks fine to me.", "tight", "Looks fine"},
		{"unknown", "VERDICT: maybe\nREASON: Unsure.", "tight", "Unsure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := parseSuggestVerdict(tc.text)
			assert.Equal(t, tc.verdict, v.Verdict)
			assert.Contains(t, v.Reason, tc.reason)
		})
	}
}

func TestCliSuggester_Echo(t *testing.T) {
	s := NewSuggester(config.HubSuggestConfig{Backend: "cli", Command: "printf 'VERDICT: fit\\nREASON: Echo says yes.\\n'"})
	v, err := s.Suggest(context.Background(), SuggestRequest{Repo: "r", File: "f.gguf"})
	require.NoError(t, err)
	assert.Equal(t, "fit", v.Verdict)
	assert.Contains(t, v.Reason, "Echo says yes")
}

func TestCliSuggester_Failure(t *testing.T) {
	s := NewSuggester(config.HubSuggestConfig{Backend: "cli", Command: "exit 3"})
	_, err := s.Suggest(context.Background(), SuggestRequest{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "suggest command")
}

func TestCliSuggester_ReceivesPrompt(t *testing.T) {
	s := NewSuggester(config.HubSuggestConfig{Backend: "cli", Command: "printf '%s' \"$PROMPT\" | grep -q 'VERDICT' && printf 'VERDICT: tight\\nREASON: Prompt arrived.\\n'"})
	v, err := s.Suggest(context.Background(), SuggestRequest{Repo: "org/model", File: "m.gguf", RamMB: 8192})
	require.NoError(t, err)
	assert.Equal(t, "tight", v.Verdict)
}

func TestSuggestCache(t *testing.T) {
	c := &suggestCache{}
	req := SuggestRequest{Repo: "r", File: "f.gguf", SizeBytes: 1, RamMB: 8192}
	_, ok := c.get(req)
	assert.False(t, ok)
	c.set(req, SuggestVerdict{Verdict: "fit", Reason: "cached"})
	v, ok := c.get(req)
	require.True(t, ok)
	assert.Equal(t, "fit", v.Verdict)
	other := req
	other.RamMB = 16384
	_, ok = c.get(other)
	assert.False(t, ok, "different hardware must not hit")
}

func TestHubSuggestConfig_Validation(t *testing.T) {
	base := "models:\n  test:\n    cmd: server\n    proxy: http://localhost:8080\n"
	for _, tc := range []struct {
		name, yaml, wantErr string
	}{
		{"off ok", "hubSuggest:\n  backend: off\n" + base, ""},
		{"bad backend", "hubSuggest:\n  backend: smoke\n" + base, "hubSuggest.backend must be"},
		{"api needs model", "hubSuggest:\n  backend: api\n  apiKey: k\n" + base, "hubSuggest.model is required"},
		{"api needs key", "hubSuggest:\n  backend: api\n  model: m\n" + base, "hubSuggest.apiKey is required"},
		{"api ok", "hubSuggest:\n  backend: api\n  model: m\n  apiKey: k\n" + base, ""},
		{"cli needs command", "hubSuggest:\n  backend: cli\n" + base, "hubSuggest.command is required"},
		{"cli ok", "hubSuggest:\n  backend: cli\n  command: omp -p \"$PROMPT\"\n" + base, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadConfigFromReader(strings.NewReader(tc.yaml))
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.True(t, strings.Contains(err.Error(), tc.wantErr), err.Error())
			}
		})
	}
}
