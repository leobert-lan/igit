package gui

import (
	"net/http"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func (s *Server) registerExtendedGitOpsRoutes(mux *http.ServeMux) {
	// Branch lifecycle
	mux.HandleFunc("/api/gitops/branch/create", s.auth.protectAPI(s.handleGitOpsBranchCreate))
	mux.HandleFunc("/api/gitops/branch/rename", s.auth.protectAPI(s.handleGitOpsBranchRename))
	mux.HandleFunc("/api/gitops/branch/delete", s.auth.protectAPI(s.handleGitOpsBranchDelete))

	// Merge, cherry-pick, and lightweight conflict closure
	mux.HandleFunc("/api/gitops/merge", s.auth.protectAPI(s.handleGitOpsMerge))
	mux.HandleFunc("/api/gitops/cherry-pick", s.auth.protectAPI(s.handleGitOpsCherryPick))
	mux.HandleFunc("/api/gitops/conflict/resolve", s.auth.protectAPI(s.handleGitOpsConflictResolve))
	mux.HandleFunc("/api/gitops/op/continue", s.auth.protectAPI(s.handleGitOpsOpContinue))
	mux.HandleFunc("/api/gitops/op/abort", s.auth.protectAPI(s.handleGitOpsOpAbort))

	// Remote edit & rename
	mux.HandleFunc("/api/gitops/remote/set-url", s.auth.protectAPI(s.handleGitOpsRemoteSetURL))
	mux.HandleFunc("/api/gitops/remote/rename", s.auth.protectAPI(s.handleGitOpsRemoteRename))

	// Stash
	mux.HandleFunc("/api/repo/stash/diff", s.auth.protectAPI(s.handleRepoStashDiff))
	mux.HandleFunc("/api/gitops/stash/push", s.auth.protectAPI(s.handleGitOpsStashPush))
	mux.HandleFunc("/api/gitops/stash/apply", s.auth.protectAPI(s.handleGitOpsStashApply))
	mux.HandleFunc("/api/gitops/stash/drop", s.auth.protectAPI(s.handleGitOpsStashDrop))

	// Git Tags
	mux.HandleFunc("/api/gitops/tag/create", s.auth.protectAPI(s.handleGitOpsTagCreate))
	mux.HandleFunc("/api/gitops/tag/delete", s.auth.protectAPI(s.handleGitOpsTagDelete))
	mux.HandleFunc("/api/gitops/tag/push", s.auth.protectAPI(s.handleGitOpsTagPush))
}

func (s *Server) handleGitOpsBranchCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID     string `json:"repo_id"`
		Name       string `json:"name"`
		StartPoint string `json:"start_point"`
		Checkout   bool   `json:"checkout"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.CreateBranch(body.RepoID, body.Name, body.StartPoint, body.Checkout)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsBranchRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID  string `json:"repo_id"`
		OldName string `json:"old_name"`
		NewName string `json:"new_name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.RenameBranch(body.RepoID, body.OldName, body.NewName)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsBranchDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Name   string `json:"name"`
		Force  bool   `json:"force"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.DeleteBranch(body.RepoID, body.Name, body.Force)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsMerge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Ref    string `json:"ref"`
		Mode   string `json:"mode"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.MergeRef(body.RepoID, body.Ref, body.Mode)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsCherryPick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		SHA    string `json:"sha"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.CherryPickCommit(body.RepoID, body.SHA)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitOpsConflictResolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID   string `json:"repo_id"`
		Path     string `json:"path"`
		Strategy string `json:"strategy"` // "ours" | "theirs" | "mark"
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.ResolveConflict(body.RepoID, body.Path, body.Strategy); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsOpContinue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID  string `json:"repo_id"`
		Message string `json:"message"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.ContinueRepoOp(body.RepoID, body.Message)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsOpAbort(w http.ResponseWriter, r *http.Request) {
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
	out, err := s.svc.AbortRepoOp(body.RepoID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsRemoteSetURL(w http.ResponseWriter, r *http.Request) {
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
	if err := s.svc.SetRemoteURL(body.RepoID, body.Name, body.URL); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsRemoteRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID  string `json:"repo_id"`
		OldName string `json:"old_name"`
		NewName string `json:"new_name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.RenameRemote(body.RepoID, body.OldName, body.NewName); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRepoStashDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	var gitExe string
	s.svc.Read(func(cfg *config.Config, _ *state.State) { gitExe = cfg.GitExe })
	diff, truncated, err := gitinfo.GetStashDiff(repo.Path, gitExe, ref)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "truncated": truncated})
}

func (s *Server) handleGitOpsStashPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID           string `json:"repo_id"`
		Message          string `json:"message"`
		IncludeUntracked bool   `json:"include_untracked"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.StashPush(body.RepoID, body.Message, body.IncludeUntracked)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsStashApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Ref    string `json:"ref"`
		Pop    bool   `json:"pop"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.StashApply(body.RepoID, body.Ref, body.Pop)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsStashDrop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Ref    string `json:"ref"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.StashDrop(body.RepoID, body.Ref)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleGitOpsTagCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID    string `json:"repo_id"`
		Name      string `json:"name"`
		TargetRef string `json:"target_ref"`
		Message   string `json:"message"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.CreateTag(body.RepoID, body.Name, body.TargetRef, body.Message); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsTagDelete(w http.ResponseWriter, r *http.Request) {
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
	if err := s.svc.DeleteTag(body.RepoID, body.Name); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGitOpsTagPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string                      `json:"repo_id"`
		Remote string                      `json:"remote"`
		Name   string                      `json:"name"`
		Auth   *service.RemoteAuthOverride `json:"auth,omitempty"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	out, err := s.svc.PushTagWithAuth(body.RepoID, body.Remote, body.Name, body.Auth)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}
