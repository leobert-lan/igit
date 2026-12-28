package gui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/render"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/tig"
	"github.com/leobert-lan/igit/internal/util"
)

type remoteStatusDTO struct {
	Name     string `json:"name"`
	FetchURL string `json:"fetch_url"`
	PushURL  string `json:"push_url"`
	User     string `json:"user,omitempty"`
	Host     string `json:"host,omitempty"`
	IsHTTPS  bool   `json:"is_https"`
	service.RemoteAuthSummary
}

type repoDetailDTO struct {
	Repo        repoViewDTO             `json:"repo"`
	SmartTab    string                  `json:"smart_tab"` // "changes" | "overview"
	OpState     *gitinfo.RepoOpState    `json:"op_state"`
	Changes     *gitinfo.WorkingChanges `json:"changes"`
	Branches    *gitinfo.BranchOverview `json:"branches"`
	Remotes     []remoteStatusDTO       `json:"remotes"`
	Stashes     []gitinfo.StashItem     `json:"stashes"`
	Tags        []gitinfo.TagItem       `json:"tags"`
	History     []gitinfo.CommitItem    `json:"history"`
	Files       []gitinfo.FileNode      `json:"files"`
	DefaultFile string                  `json:"default_file,omitempty"`
	FilesTrunc  bool                    `json:"files_truncated,omitempty"`
	Dupes       []repoViewDTO           `json:"dupes"`
	Nested      []repoViewDTO           `json:"nested"`
	Groups      []string                `json:"groups"`
	GlobalTags  []tagCountDTO           `json:"global_tags"`
}

func stripURLPasswordOnly(raw string) string {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, hasPwd := u.User.Password(); !hasPwd {
		return raw
	}
	if uname := u.User.Username(); uname != "" {
		u.User = url.User(uname)
	} else {
		u.User = nil
	}
	return u.String()
}

func (s *Server) registerRepoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/repo/detail", s.auth.protectAPI(s.handleRepoDetail))
	mux.HandleFunc("/api/repo/file", s.auth.protectAPI(s.handleRepoFile))
	mux.HandleFunc("/api/repo/diff", s.auth.protectAPI(s.handleRepoDiff))
	mux.HandleFunc("/api/repo/log", s.auth.protectAPI(s.handleRepoLog))
	mux.HandleFunc("/api/repo/commit", s.auth.protectAPI(s.handleRepoCommit))
	mux.HandleFunc("/api/repo/commit/diff", s.auth.protectAPI(s.handleRepoCommitDiff))
	mux.HandleFunc("/api/repo/head-message", s.auth.protectAPI(s.handleRepoHeadMessage))
	mux.HandleFunc("/api/repo/tag", s.auth.protectAPI(s.handleRepoTag))
	mux.HandleFunc("/api/repo/note", s.auth.protectAPI(s.handleRepoNote))
	mux.HandleFunc("/api/repo/open", s.auth.protectAPI(s.handleRepoOpen))
	mux.HandleFunc("/api/repo/tig", s.auth.protectAPI(s.handleRepoTig))
	mux.HandleFunc("/api/repo/refresh", s.auth.protectAPI(s.handleRepoRefresh))
}

func (s *Server) handleRepoDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}

	var gitExe string
	var cfgCopy config.Config
	var allGroups []string
	var globalTags []tagCountDTO
	s.svc.Read(func(cfg *config.Config, st *state.State) {
		gitExe = cfg.GitExe
		cfgCopy = *cfg
		allGroups = st.AllGroups()
		counts := map[string]int{}
		canon := map[string]string{}
		for _, item := range st.Repos {
			if st.IsHidden(item.Path) {
				continue
			}
			for _, t := range item.Tags {
				low := strings.ToLower(t)
				if _, ok := canon[low]; !ok {
					canon[low] = t
				}
				counts[low]++
			}
		}
		for low, c := range counts {
			globalTags = append(globalTags, tagCountDTO{Name: canon[low], Count: c})
		}
	})

	changes, _ := gitinfo.GetWorkingChanges(repo.Path, gitExe)
	if changes == nil {
		changes = &gitinfo.WorkingChanges{
			Conflicts: []gitinfo.ChangeItem{},
			Staged:    []gitinfo.ChangeItem{},
			Unstaged:  []gitinfo.ChangeItem{},
			Untracked: []gitinfo.ChangeItem{},
		}
	}
	branches, _ := gitinfo.GetBranches(repo.Path, gitExe)
	if branches == nil {
		branches = &gitinfo.BranchOverview{
			Locals:       []gitinfo.LocalBranch{},
			RemoteGroups: []gitinfo.RemoteBranchGroup{},
		}
	}
	rawRemotes, _ := gitinfo.GetRemotesDetailed(repo.Path, gitExe)
	remotes := make([]remoteStatusDTO, 0, len(rawRemotes))
	for _, rm := range rawRemotes {
		authSum := s.svc.InspectRemoteAuthStatus(repo.ID, rm, &cfgCopy)
		user := rm.User
		if !rm.IsHTTPS {
			user = ""
		}
		if user == "" && rm.Host != "" && cfgCopy.HostUsers != nil {
			user = cfgCopy.HostUsers[rm.Host]
			if user == "" {
				user = cfgCopy.HostUsers[strings.ToLower(rm.Host)]
			}
		}
		remotes = append(remotes, remoteStatusDTO{
			Name:              rm.Name,
			FetchURL:          stripURLPasswordOnly(rm.FetchURL),
			PushURL:           stripURLPasswordOnly(rm.PushURL),
			User:              user,
			Host:              rm.Host,
			IsHTTPS:           rm.IsHTTPS,
			RemoteAuthSummary: authSum,
		})
	}
	opState := gitinfo.GetRepoOpState(repo.Path, gitExe, changes)
	stashes, _ := gitinfo.GetStashes(repo.Path, gitExe)
	if stashes == nil {
		stashes = []gitinfo.StashItem{}
	}
	tags, _ := gitinfo.GetTags(repo.Path, gitExe)
	if tags == nil {
		tags = []gitinfo.TagItem{}
	}
	history := []gitinfo.CommitItem{}
	files, readmePath, filesTrunc, _ := gitinfo.ReadRepoTree(repo.Path, 3, 300)
	if files == nil {
		files = []gitinfo.FileNode{}
	}
	defaultFile := readmePath
	if defaultFile == "" {
		for _, fn := range files {
			if !fn.IsDir {
				defaultFile = fn.Path
				break
			}
		}
	}

	rawDupes := s.svc.FindDupesForRepo(repo.ID)
	dupes := make([]repoViewDTO, 0, len(rawDupes))
	for _, d := range rawDupes {
		dupes = append(dupes, repoViewDTO{Repo: d, CommitAge: render.CommitAge(d)})
	}
	rawNested := s.svc.FindNestedRepos(repo.ID)
	nested := make([]repoViewDTO, 0, len(rawNested))
	for _, n := range rawNested {
		nested = append(nested, repoViewDTO{Repo: n, CommitAge: render.CommitAge(n)})
	}

	view := repoViewDTO{
		Repo:        repo,
		CommitAge:   render.CommitAge(repo),
		IsDupe:      len(dupes) > 0,
		DupeCount:   len(dupes),
		NestedCount: len(nested),
	}
	if repo.SizeBytes > 0 {
		view.SizeHuman = util.HumanSize(repo.SizeBytes)
	}

	totalDirty := len(changes.Conflicts) + len(changes.Staged) + len(changes.Unstaged) + len(changes.Untracked)
	smartTab := "overview"
	if repo.Dirty || totalDirty > 0 || (opState != nil && opState.Kind != "") {
		smartTab = "changes"
	}

	if allGroups == nil {
		allGroups = []string{}
	}
	if globalTags == nil {
		globalTags = []tagCountDTO{}
	}

	writeJSON(w, http.StatusOK, repoDetailDTO{
		Repo:        view,
		SmartTab:    smartTab,
		OpState:     opState,
		Changes:     changes,
		Branches:    branches,
		Remotes:     remotes,
		Stashes:     stashes,
		Tags:        tags,
		History:     history,
		Files:       files,
		DefaultFile: defaultFile,
		FilesTrunc:  filesTrunc,
		Dupes:       dupes,
		Nested:      nested,
		Groups:      allGroups,
		GlobalTags:  globalTags,
	})
}

func (s *Server) handleRepoFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	prev, err := gitinfo.ReadFilePreview(repo.Path, relPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

func (s *Server) handleRepoDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	section := strings.TrimSpace(r.URL.Query().Get("section"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	var gitExe string
	s.svc.Read(func(cfg *config.Config, _ *state.State) { gitExe = cfg.GitExe })
	diff, truncated, err := gitinfo.GetFileDiff(repo.Path, gitExe, relPath, section)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "truncated": truncated})
}

func (s *Server) handleRepoLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	repoID := strings.TrimSpace(q.Get("id"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	skip, _ := strconv.Atoi(strings.TrimSpace(q.Get("skip")))
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	var gitExe string
	s.svc.Read(func(cfg *config.Config, _ *state.State) { gitExe = cfg.GitExe })
	res, err := gitinfo.GetCommitGraph(repo.Path, gitExe, gitinfo.CommitLogOptions{
		Scope:  strings.TrimSpace(q.Get("scope")),
		Query:  strings.TrimSpace(q.Get("q")),
		Author: strings.TrimSpace(q.Get("author")),
		Path:   strings.TrimSpace(q.Get("path")),
		Skip:   skip,
		Limit:  limit,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRepoCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	sha := strings.TrimSpace(r.URL.Query().Get("sha"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	var gitExe string
	s.svc.Read(func(cfg *config.Config, _ *state.State) { gitExe = cfg.GitExe })
	info, err := gitinfo.GetCommitInfo(repo.Path, gitExe, sha)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleRepoCommitDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	repoID := strings.TrimSpace(q.Get("id"))
	sha := strings.TrimSpace(q.Get("sha"))
	relPath := strings.TrimSpace(q.Get("path"))
	oldPath := strings.TrimSpace(q.Get("old_path"))
	repo, ok := s.svc.GetRepoClone(repoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	var gitExe string
	s.svc.Read(func(cfg *config.Config, _ *state.State) { gitExe = cfg.GitExe })
	diff, truncated, isBinary, err := gitinfo.GetCommitFileDiff(repo.Path, gitExe, sha, relPath, oldPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"diff":      diff,
		"truncated": truncated,
		"is_binary": isBinary,
	})
}

func (s *Server) handleRepoHeadMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	repoID := strings.TrimSpace(r.URL.Query().Get("id"))
	msg, err := s.svc.GetHeadCommitMessage(repoID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg})
}

func (s *Server) handleRepoTag(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Tag    string `json:"tag"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	tags, active, err := s.svc.ToggleRepoTag(body.RepoID, body.Tag)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags, "active": active})
}

func (s *Server) handleRepoNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		Note   string `json:"note"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.SetRepoNote(body.RepoID, body.Note); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRepoOpen(w http.ResponseWriter, r *http.Request) {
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
	repo, ok := s.svc.GetRepoClone(body.RepoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	if err := OpenDirInExplorer(repo.Path); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": repo.Path})
}

func (s *Server) handleRepoTig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID string `json:"repo_id"`
		View   string `json:"view"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	repo, ok := s.svc.GetRepoClone(body.RepoID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "仓库不存在")
		return
	}
	var cfgCopy config.Config
	s.svc.Read(func(cfg *config.Config, _ *state.State) { cfgCopy = *cfg })
	v, err := tig.Decide(repo, body.View)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	line, err := tig.Launch(&cfgCopy, repo, v)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"view": v.String(), "why": v.Why, "line": line})
}

func (s *Server) handleRepoRefresh(w http.ResponseWriter, r *http.Request) {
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
	updated, err := s.svc.RefreshRepo(body.RepoID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": updated})
}
