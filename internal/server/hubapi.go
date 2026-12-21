package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/hub"
	"github.com/mostlygeek/llama-swap/internal/process"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

const hubSearchLimit = 30

// hubEnabled gates every /api/hub endpoint: both a manager and a configured
// modelsDir are required.
func (s *Server) hubEnabled(w http.ResponseWriter, r *http.Request) bool {
	if s.hub == nil || s.cfg.ModelsDir == "" {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable,
			"hub downloads are disabled: set modelsDir in the configuration file")
		return false
	}
	return true
}

func sendJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHubPopular(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	repos, err := s.hub.Search(r.Context(), s.cfg.HubToken, "", hubSearchLimit)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, err.Error())
		return
	}
	sendJSON(w, repos)
}

func (s *Server) handleHubSearch(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "missing query parameter q")
		return
	}
	repos, err := s.hub.Search(r.Context(), s.cfg.HubToken, q, hubSearchLimit)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, err.Error())
		return
	}
	sendJSON(w, repos)
}

func (s *Server) handleHubRepo(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	repo := r.PathValue("repo")
	if !hub.ValidRepoName(repo) {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "invalid repo name, expected org/name")
		return
	}
	files, err := s.hub.ListFiles(r.Context(), s.cfg.HubToken, repo, s.cfg.ModelsDir)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, err.Error())
		return
	}
	if files == nil {
		files = []hub.RepoFile{}
	}
	sendJSON(w, files)
}

// handleHubDetail serves repo metadata plus its README model card for the
// UI's detail modal.
func (s *Server) handleHubDetail(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	repo := r.PathValue("repo")
	if !hub.ValidRepoName(repo) {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "invalid repo name, expected org/name")
		return
	}
	detail, err := s.hub.RepoDetail(r.Context(), s.cfg.HubToken, repo)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, err.Error())
		return
	}
	sendJSON(w, detail)
}

func (s *Server) handleHubDownloads(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable, "hub downloads are disabled")
		return
	}
	sendJSON(w, s.hub.Snapshot())
}

func (s *Server) handleHubDownload(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	var req struct {
		Repo string `json:"repo"`
		File string `json:"file"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Repo == "" || req.File == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "expected JSON body with repo and file")
		return
	}
	if !hub.ValidRepoName(req.Repo) {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "invalid repo name, expected org/name")
		return
	}

	files, err := s.hub.ListFiles(r.Context(), s.cfg.HubToken, req.Repo, s.cfg.ModelsDir)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, err.Error())
		return
	}
	parts := hub.PartSet(files, req.File)
	if len(parts) == 0 {
		swaputil.SendResponse(w, r, http.StatusNotFound, "file not found in repo")
		return
	}

	modelID := hub.DeriveModelID(req.File)
	if _, exists := s.cfg.Models[modelID]; exists {
		for i := 2; ; i++ {
			candidate := fmt.Sprintf("%s-%d", modelID, i)
			if _, exists := s.cfg.Models[candidate]; !exists {
				modelID = candidate
				break
			}
		}
	}

	mainPath := filepath.Join(s.cfg.ModelsDir, parts[0].Name)
	cmd := strings.ReplaceAll(s.cfg.HubCmdTemplate, "${MODEL_PATH}", mainPath)

	id, err := s.hub.StartDownload(hub.DownloadOpts{
		ModelsDir: s.cfg.ModelsDir,
		Token:     s.cfg.HubToken,
		Repo:      req.Repo,
		Files:     parts,
		ModelID:   modelID,
		Name:      strings.TrimSuffix(req.File, ".gguf"),
		Cmd:       cmd,
	})
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusConflict, err.Error())
		return
	}
	sendJSON(w, map[string]string{"id": id})
}

func (s *Server) handleHubDownloadCancel(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable, "hub downloads are disabled")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "expected JSON body with id")
		return
	}
	if !s.hub.Cancel(req.ID) {
		swaputil.SendResponse(w, r, http.StatusNotFound, "no active download with that id")
		return
	}
	sendJSON(w, map[string]string{"msg": "ok"})
}

// handleHubDownloadsClear removes completed/cancelled/errored download jobs
// from the list so the UI can dismiss them. Active downloads are untouched.
func (s *Server) handleHubDownloadsClear(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable, "hub downloads are disabled")
		return
	}
	s.hub.ClearFinished()
	sendJSON(w, map[string]string{"msg": "ok"})
}

// handleHubDelete unloads a model, deletes its GGUF files (only those inside
// modelsDir), removes its config entry, and triggers a config reload.
func (s *Server) handleHubDelete(w http.ResponseWriter, r *http.Request) {
	if !s.hubEnabled(w, r) {
		return
	}
	var req struct {
		ModelID string `json:"modelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ModelID == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "expected JSON body with modelId")
		return
	}

	realName, found := s.cfg.RealModelName(req.ModelID)
	if !found {
		swaputil.SendResponse(w, r, http.StatusNotFound, "model not found")
		return
	}
	mc := s.cfg.Models[realName]

	if state, running := s.local.RunningModels()[realName]; running && state == process.StateStarting {
		swaputil.SendResponse(w, r, http.StatusConflict, "model is starting, try again when it is ready")
		return
	}
	s.local.Unload(0, realName)

	deleted, skipped := deleteModelFiles(mc.Cmd, s.cfg.ModelsDir)

	if _, err := s.hub.RemoveModel(realName); err != nil {
		swaputil.SendResponse(w, r, http.StatusInternalServerError,
			fmt.Sprintf("failed to update config: %v", err))
		return
	}

	sendJSON(w, map[string]any{"deleted": deleted, "skipped": skipped})
}

// suggestEnabled gates the LLM suggest endpoint: a backend must be
// configured. Unlike downloads it needs no modelsDir, but it spends money
// (API) or machine time (CLI), so it stays behind auth like the mutations.
func (s *Server) suggestEnabled(w http.ResponseWriter, r *http.Request) bool {
	if s.suggester == nil {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable,
			"fit suggestions are disabled: configure hubSuggest in the configuration file")
		return false
	}
	return true
}

// handleHubSuggest asks the configured LLM whether one download fits this
// hardware. The UI passes the file facts it already has; hardware comes from
// the server so clients cannot fake it into a wrong verdict.
func (s *Server) handleHubSuggest(w http.ResponseWriter, r *http.Request) {
	if !s.suggestEnabled(w, r) {
		return
	}
	var req struct {
		Repo        string `json:"repo"`
		File        string `json:"file"`
		SizeBytes   int64  `json:"sizeBytes"`
		Quant       string `json:"quant"`
		PipelineTag string `json:"pipelineTag"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "expected JSON body with repo and file")
		return
	}
	if req.Repo == "" || req.File == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "repo and file are required")
		return
	}
	if strings.Contains(req.Repo, "..") || strings.Contains(req.File, "..") ||
		strings.ContainsAny(req.File, "/\\") {
		swaputil.SendResponse(w, r, http.StatusBadRequest, "invalid repo or file")
		return
	}
	suggestReq := hub.SuggestRequest{
		Repo: req.Repo, File: req.File, SizeBytes: req.SizeBytes,
		Quant: req.Quant, PipelineTag: req.PipelineTag,
	}
	if s.hardware != nil {
		suggestReq.RamMB = int(s.hardware.Memory.CapacityBytes / (1024 * 1024))
		for _, a := range s.hardware.Accelerators {
			if a.Memory.CapacityBytes == nil {
				continue
			}
			if mb := int(*a.Memory.CapacityBytes / (1024 * 1024)); mb > suggestReq.VramMB {
				suggestReq.VramMB = mb
				if a.Model != nil {
					suggestReq.GpuName = *a.Model
				}
			}
		}
	}
	verdict, err := s.suggester.Suggest(r.Context(), suggestReq)
	if err != nil {
		swaputil.SendResponse(w, r, http.StatusBadGateway, fmt.Sprintf("suggestion failed: %v", err))
		return
	}
	sendJSON(w, map[string]any{"verdict": verdict.Verdict, "reason": verdict.Reason})
}

// handleHubHardware reports the machine's memory so the UI can rate model
// fit. Not gated on modelsDir: it is plain hardware info.
func (s *Server) handleHubHardware(w http.ResponseWriter, r *http.Request) {
	ramMB := 0
	vramMB := 0
	gpuName := ""
	if s.hardware != nil {
		ramMB = int(s.hardware.Memory.CapacityBytes / (1024 * 1024))
		for _, a := range s.hardware.Accelerators {
			if a.Memory.CapacityBytes == nil {
				continue
			}
			mb := int(*a.Memory.CapacityBytes / (1024 * 1024))
			if mb > vramMB {
				vramMB = mb
				if a.Model != nil {
					gpuName = *a.Model
				}
			}
		}
	}
	sendJSON(w, map[string]any{
		"ramMB":   ramMB,
		"vramMB":  vramMB,
		"gpuName": gpuName,
	})
}

// deleteModelFiles parses a macro-expanded cmd, collects -m/--model/--mmproj
// file arguments, and removes those inside modelsDir (plus stale .part
// files). Paths outside modelsDir are reported as skipped.
func deleteModelFiles(cmd, modelsDir string) (deleted, skipped []string) {
	deleted, skipped = []string{}, []string{}
	args, err := config.SanitizeCommand(cmd)
	if err != nil {
		return deleted, skipped
	}
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-m", "--model", "--mmproj":
			path := args[i+1]
			abs, err := filepath.Abs(path)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(modelsDir, abs)
			if err != nil || strings.HasPrefix(rel, "..") {
				skipped = append(skipped, path)
				continue
			}
			if err := os.Remove(abs); err == nil {
				deleted = append(deleted, path)
			}
			os.Remove(abs + ".part")
		}
	}
	return deleted, skipped
}
