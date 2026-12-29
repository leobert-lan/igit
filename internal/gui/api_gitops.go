package gui

import (
	"errors"
	"net/http"
	"strings"

	"github.com/leobert-lan/igit/internal/service"
)

func writeGitOpsError(w http.ResponseWriter, defaultStatus int, err error) {
	var vaultErr *service.VaultRequiredError
	if errors.As(err, &vaultErr) {
		payload := map[string]any{
			"error":        vaultErr.Error(),
			"code":         vaultErr.Code,
			"vault_status": vaultErr.Status,
		}
		if vaultErr.Committed {
			payload["committed"] = true
		}
		writeJSON(w, http.StatusLocked, payload)
		return
	}
	var authErr *service.AuthRequiredError
	if errors.As(err, &authErr) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":          authErr.Error(),
			"code":           "auth_required",
			"auth_challenge": authErr.Challenge,
		})
		return
	}
	writeJSONError(w, defaultStatus, err.Error())
}

func (s *Server) registerGitOpsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/gitops/stage", s.auth.protectAPI(s.handleGitOpsStage))
	mux.HandleFunc("/api/gitops/unstage", s.auth.protectAPI(s.handleGitOpsUnstage))
	mux.HandleFunc("/api/gitops/discard", s.auth.protectAPI(s.handleGitOpsDiscard))
	mux.HandleFunc("/api/gitops/ignore", s.auth.protectAPI(s.handleGitOpsIgnore))
	mux.HandleFunc("/api/gitops/ignore/read", s.auth.protectAPI(s.handleGitOpsIgnoreRead))
	mux.HandleFunc("/api/gitops/ignore/save", s.auth.protectAPI(s.handleGitOpsIgnoreSave))
	mux.HandleFunc("/api/gitops/ignore/check", s.auth.protectAPI(s.handleGitOpsIgnoreCheck))
	mux.HandleFunc("/api/gitops/commit", s.auth.protectAPI(s.handleGitOpsCommit))
	mux.HandleFunc("/api/gitops/fetch", s.auth.protectAPI(s.handleGitOpsFetch))
	mux.HandleFunc("/api/gitops/pull", s.auth.protectAPI(s.handleGitOpsPull))
	mux.HandleFunc("/api/gitops/update", s.auth.protectAPI(s.handleGitOpsUpdate))
	mux.HandleFunc("/api/gitops/push", s.auth.protectAPI(s.handleGitOpsPush))
	mux.HandleFunc("/api/gitops/checkout", s.auth.protectAPI(s.handleGitOpsCheckout))
	mux.HandleFunc("/api/gitops/remote/add", s.auth.protectAPI(s.handleGitOpsRemoteAdd))
	mux.HandleFunc("/api/gitops/remote/remove", s.auth.protectAPI(s.handleGitOpsRemoteRemove))
	mux.HandleFunc("/api/gitops/remote/config", s.auth.protectAPI(s.handleGitOpsRemoteConfig))
	mux.HandleFunc("/api/gitops/remote/auth-mode", s.auth.protectAPI(s.handleGitOpsRemoteAuthMode))
	mux.HandleFunc("/api/gitops/remote/switch-protocol", s.auth.protectAPI(s.handleGitOpsRemoteSwitchProtocol))
}

func (s *Server) handleGitOpsStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string   `json:"repo_id"`
		Paths  []string `json:"paths"`
		All    bool     `json:"all"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.StageFiles(body.RepoID, body.Paths, body.All); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsUnstage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string   `json:"repo_id"`
		Paths  []string `json:"paths"`
		All    bool     `json:"all"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.UnstageFiles(body.RepoID, body.Paths, body.All); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsDiscard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID         string   `json:"repo_id"`
		Paths          []string `json:"paths"`
		UntrackedPaths []string `json:"untracked_paths"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.DiscardFiles(body.RepoID, body.Paths, body.UntrackedPaths); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsIgnore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID       string   `json:"repo_id"`
		Target       string   `json:"target"`
		Patterns     []string `json:"patterns"`
		UntrackPaths []string `json:"untrack_paths"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	added, err := s.svc.IgnoreAddAdvanced(body.RepoID, body.Target, body.Patterns, body.UntrackPaths)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

func (s *Server) handleGitOpsIgnoreRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	res, err := s.svc.ReadIgnoreFile(repoID, target)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsIgnoreSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID  string `json:"repo_id"`
		Target  string `json:"target"`
		Content string `json:"content"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.SaveIgnoreFile(body.RepoID, body.Target, body.Content); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsIgnoreCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	res, err := s.svc.CheckIgnorePath(repoID, relPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID      string                      `json:"repo_id"`
		Message     string                      `json:"message"`
		Amend       bool                        `json:"amend"`
		StageAll    bool                        `json:"stage_all"`
		StagedOnly  bool                        `json:"staged_only"`
		PushRemotes []string                    `json:"push_remotes"`
		Auth        *service.RemoteAuthOverride `json:"auth,omitempty"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.CommitFlexible(body.RepoID, service.CommitRequest{
		Message:     body.Message,
		Amend:       body.Amend,
		StageAll:    body.StageAll,
		StagedOnly:  body.StagedOnly,
		PushRemotes: body.PushRemotes,
		Auth:        body.Auth,
	})
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string                      `json:"repo_id"`
		Remote string                      `json:"remote"`
		Prune  bool                        `json:"prune"`
		Auth   *service.RemoteAuthOverride `json:"auth,omitempty"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.FetchRepoWithAuth(body.RepoID, body.Remote, body.Prune, body.Auth)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsPull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string                      `json:"repo_id"`
		Remote string                      `json:"remote"`
		Auth   *service.RemoteAuthOverride `json:"auth,omitempty"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.PullRepoFFOnlyWithAuth(body.RepoID, body.Remote, body.Auth)
	if err != nil {
		writeGitOpsError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		service.UpdateRequest
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.UpdateRepoWithAuth(body.RepoID, body.UpdateRequest)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID   string                      `json:"repo_id"`
		Remotes  []string                    `json:"remotes"`
		WithTags bool                        `json:"with_tags"`
		Auth     *service.RemoteAuthOverride `json:"auth,omitempty"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.PushRepoWithAuth(body.RepoID, body.Remotes, body.WithTags, body.Auth)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsCheckout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID         string `json:"repo_id"`
		Branch         string `json:"branch"`
		RemoteRef      string `json:"remote_ref"`
		Confirmed      bool   `json:"confirmed"`
		ConfirmedTwice bool   `json:"confirmed_twice"`
		StashFirst     bool   `json:"stash_first"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.CheckoutBranchOpts(body.RepoID, body.Branch, body.RemoteRef, body.Confirmed || body.ConfirmedTwice, body.StashFirst)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsRemoteAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Name   string `json:"name"`
		URL    string `json:"url"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.AddRemote(body.RepoID, body.Name, body.URL); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsRemoteRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Name   string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.RemoveRemote(body.RepoID, body.Name); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsRemoteConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		service.RemoteConfigInput
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.ConfigureRemote(body.RepoID, body.RemoteConfigInput); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsRemoteAuthMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Remote string `json:"remote"`
		Mode   string `json:"mode"` // "" | "auto" | "pat" | "ssh"
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.SetRemoteAuthMode(body.RepoID, body.Remote, body.Mode); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsRemoteSwitchProtocol(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID   string `json:"repo_id"`
		Remote   string `json:"remote"`
		Protocol string `json:"protocol"` // "https" | "ssh"
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	oldURL, newURL, err := s.svc.SwitchRemoteProtocol(body.RepoID, body.Remote, body.Protocol)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"old_url": oldURL,
		"new_url": newURL,
	})
}
