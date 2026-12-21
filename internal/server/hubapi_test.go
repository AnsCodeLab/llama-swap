package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/hub"
	hwsnap "github.com/mostlygeek/llama-swap/internal/hw"
)

func newHubTestServer(t *testing.T, yamlCfg string) *Server {
	t.Helper()
	return newHubTestServerWithManager(t, yamlCfg, true)
}

func newHubTestServerWithManager(t *testing.T, yamlCfg string, withManager bool) *Server {
	t.Helper()
	cfg, err := config.LoadConfigFromReader(strings.NewReader(yamlCfg))
	require.NoError(t, err)
	srv := newTestServerWithConfig(cfg, newStubRouter(nil, ""), newStubRouter(nil, ""))
	if withManager {
		srv.SetHubManager(hub.NewManager(hub.Options{}))
	}
	t.Cleanup(func() { srv.Shutdown(time.Second) })
	return srv
}

func TestHubAPI_DisabledWithoutModelsDir(t *testing.T) {
	srv := newHubTestServer(t, "models: {}\n")
	srv.SetHubManager(hub.NewManager(hub.Options{}))

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/hub/popular", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "modelsDir")
}

func TestHubAPI_DisabledWithoutManager(t *testing.T) {
	srv := newHubTestServerWithManager(t, "modelsDir: /tmp\nmodels: {}\n", false)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/hub/downloads", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestHubAPI_Hardware(t *testing.T) {
	srv := newHubTestServer(t, "models: {}\n")
	vram := uint64(8 * 1024 * 1024 * 1024)
	model := "Test GPU"
	srv.hardware = &hwsnap.HardwareSnapshot{
		Memory: hwsnap.SystemMemory{CapacityBytes: 16 * 1024 * 1024 * 1024},
		Accelerators: []hwsnap.Accelerator{
			{Memory: hwsnap.AcceleratorMemory{CapacityBytes: &vram}, Model: &model},
		},
	}

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/hub/hardware", nil))
	assert.Equal(t, http.StatusOK, w.Code)

	var hw struct {
		RamMB   int    `json:"ramMB"`
		VramMB  int    `json:"vramMB"`
		GpuName string `json:"gpuName"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &hw))
	assert.Equal(t, 16*1024, hw.RamMB)
	assert.Equal(t, 8*1024, hw.VramMB)
	assert.Equal(t, "Test GPU", hw.GpuName)
}

func TestHubAPI_SuggestDisabled(t *testing.T) {
	srv := newHubTestServer(t, "modelsDir: /tmp\nmodels: {}\n")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/hub/suggest",
		strings.NewReader(`{"repo":"o/m","file":"m.gguf"}`)))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestHubAPI_SuggestValidation(t *testing.T) {
	srv := newHubTestServer(t, "modelsDir: /tmp\nmodels: {}\nhubSuggest:\n  backend: cli\n  command: \"printf 'VERDICT: fit\\\\nREASON: Test says yes.\\\\n'\"\n")
	for _, body := range []string{
		`{}`,
		`{"repo":"o/m"}`,
		`{"repo":"../evil","file":"m.gguf"}`,
		`{"repo":"o/m","file":"sub/m.gguf"}`,
		`not json`,
	} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/hub/suggest", strings.NewReader(body)))
		assert.Equal(t, http.StatusBadRequest, w.Code, body)
	}
}

func TestHubAPI_SuggestSuccess(t *testing.T) {
	srv := newHubTestServer(t, "modelsDir: /tmp\nmodels: {}\nhubSuggest:\n  backend: cli\n  command: \"printf 'VERDICT: fit\\\\nREASON: Test says yes.\\\\n'\"\n")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/hub/suggest",
		strings.NewReader(`{"repo":"org/model","file":"model-Q4_K_M.gguf","sizeBytes":5000000000,"quant":"Q4_K_M"}`)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out struct {
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Equal(t, "fit", out.Verdict)
	assert.Contains(t, out.Reason, "Test says yes")
}

func TestHubAPI_RejectsInvalidRepoName(t *testing.T) {
	srv := newHubTestServer(t, "modelsDir: /tmp\nmodels: {}\n")
	srv.SetHubManager(hub.NewManager(hub.Options{}))

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/hub/repo/..%2Fadmin/x", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/hub/download",
		strings.NewReader(`{"repo":"org/name?x=1","file":"a.gguf"}`))
	srv.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHubAPI_DownloadsSnapshot(t *testing.T) {
	srv := newHubTestServer(t, "modelsDir: /tmp\nmodels: {}\n")
	srv.SetHubManager(hub.NewManager(hub.Options{}))

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/hub/downloads", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "[]", strings.TrimSpace(w.Body.String()))
}
