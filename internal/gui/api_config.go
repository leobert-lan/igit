package gui

import (
	"net/http"

	"github.com/leobert-lan/igit/internal/service"
)

func (s *Server) registerConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/config", s.auth.protectAPI(s.handleConfig))
	mux.HandleFunc("/api/config/roots/add", s.auth.protectAPI(s.handleConfigRootAdd))
	mux.HandleFunc("/api/config/roots/remove", s.auth.protectAPI(s.handleConfigRootRemove))
	mux.HandleFunc("/api/config/excludes", s.auth.protectAPI(s.handleConfigExcludes))
	mux.HandleFunc("/api/config/settings", s.auth.protectAPI(s.handleConfigSettings))
	mux.HandleFunc("/api/config/discover", s.auth.protectAPI(s.handleConfigDiscover))
	mux.HandleFunc("/api/state/prune", s.auth.protectAPI(s.handleStatePrune))
	mux.HandleFunc("/api/state/prune-outside", s.auth.protectAPI(s.handleStatePruneOutside))
	mux.HandleFunc("/api/repo/remove", s.auth.protectAPI(s.handleRepoRemove))
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.GetConfigSnapshot())
}

func (s *Server) handleConfigRootAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	clean, added, err := s.svc.AddScanRoot(body.Path)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": clean, "added": added})
}

func (s *Server) handleConfigRootRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	clean, removed, err := s.svc.RemoveScanRoot(body.Path)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": clean, "removed": removed})
}

func (s *Server) handleConfigExcludes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Action string `json:"action"`
		Value  string `json:"value"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	changed, err := s.svc.MutateExclude(body.Action, body.Value)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changed": changed})
}

func (s *Server) handleConfigSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch && r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var patch service.SettingsPatch
	if err := decodeJSONBody(r, &patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.UpdateSettings(patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.GetConfigSnapshot())
}

func (s *Server) handleConfigDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	cands, err := s.svc.DiscoverRoots()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands})
}

func (s *Server) handleStatePrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	n, err := s.svc.PruneMissingRepos()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": n})
}

func (s *Server) handleStatePruneOutside(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	n, err := s.svc.PruneOutsideRootsRepos()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": n})
}

func (s *Server) handleRepoRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	ok, err := s.svc.RemoveRepoRecord(body.RepoID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": ok})
}
