package gui

import (
	"net/http"
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/render"
	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/search"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
)

type repoViewDTO struct {
	*state.Repo
	CommitAge   string `json:"commit_age"`
	SizeHuman   string `json:"size_human,omitempty"`
	IsDupe      bool   `json:"is_dupe,omitempty"`
	DupeCount   int    `json:"dupe_count,omitempty"`
	NestedCount int    `json:"nested_count,omitempty"`
}

type tagCountDTO struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type workspaceDTO struct {
	Repos        []repoViewDTO        `json:"repos"`
	Groups       []string             `json:"groups"`
	Tags         []tagCountDTO        `json:"tags"`
	HiddenDirs   []state.DirRule      `json:"hidden_dirs"`
	FoldedDirs   []state.DirRule      `json:"folded_dirs"`
	Roots        []string             `json:"roots"`
	LastScan     *state.ScanRecord    `json:"last_scan,omitempty"`
	ScanProgress service.ScanProgress `json:"scan_progress"`
}

func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.svc.SyncFromDiskIfChanged()

	var resp workspaceDTO
	s.svc.Read(func(cfg *config.Config, st *state.State) {
		vis := scope.Visible(st)
		dupeMap := search.ComputeDupeMap(vis)

		// 计算嵌套子仓数
		normPaths := make([]string, len(vis))
		for i, repo := range vis {
			normPaths[i] = util.NormalizePath(repo.Path)
		}
		nestedCounts := map[string]int{}
		for i, base := range normPaths {
			for j, cand := range normPaths {
				if i != j && util.HasPrefixPath(cand, base) {
					nestedCounts[vis[i].ID]++
				}
			}
		}

		tagCounts := map[string]int{}
		tagCanon := map[string]string{}
		repos := make([]repoViewDTO, 0, len(vis))
		for _, repo := range vis {
			cp := *repo
			if repo.Tags != nil {
				cp.Tags = append([]string(nil), repo.Tags...)
			}
			for _, t := range repo.Tags {
				low := strings.ToLower(t)
				if _, ok := tagCanon[low]; !ok {
					tagCanon[low] = t
				}
				tagCounts[low]++
			}
			dupes := dupeMap[repo.ID]
			dto := repoViewDTO{
				Repo:        &cp,
				CommitAge:   render.CommitAge(repo),
				IsDupe:      len(dupes) > 0,
				DupeCount:   len(dupes),
				NestedCount: nestedCounts[repo.ID],
			}
			if repo.SizeBytes > 0 {
				dto.SizeHuman = util.HumanSize(repo.SizeBytes)
			}
			repos = append(repos, dto)
		}
		sort.Slice(repos, func(i, j int) bool {
			return strings.ToLower(repos[i].Name) < strings.ToLower(repos[j].Name)
		})

		tags := make([]tagCountDTO, 0, len(tagCounts))
		for low, cnt := range tagCounts {
			tags = append(tags, tagCountDTO{Name: tagCanon[low], Count: cnt})
		}
		sort.Slice(tags, func(i, j int) bool {
			if tags[i].Count != tags[j].Count {
				return tags[i].Count > tags[j].Count
			}
			return strings.ToLower(tags[i].Name) < strings.ToLower(tags[j].Name)
		})

		resp = workspaceDTO{
			Repos:        repos,
			Groups:       st.AllGroups(),
			Tags:         tags,
			HiddenDirs:   append([]state.DirRule(nil), st.Hidden...),
			FoldedDirs:   append([]state.DirRule(nil), st.Folded...),
			Roots:        append([]string(nil), cfg.Roots...),
			ScanProgress: s.svc.ScanStatusSnapshot(),
		}
		if len(st.Scans) > 0 {
			last := st.Scans[len(st.Scans)-1]
			resp.LastScan = &last
		}
	})
	if resp.Groups == nil {
		resp.Groups = []string{}
	}
	if resp.HiddenDirs == nil {
		resp.HiddenDirs = []state.DirRule{}
	}
	if resp.FoldedDirs == nil {
		resp.FoldedDirs = []state.DirRule{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	scopeExpr := strings.TrimSpace(q.Get("scope"))
	rawQuery := strings.TrimSpace(q.Get("q"))
	regex := q.Get("regex") == "1" || strings.EqualFold(q.Get("regex"), "true")
	invert := q.Get("invert") == "1" || strings.EqualFold(q.Get("invert"), "true")
	var fields []string
	if f := strings.TrimSpace(q.Get("fields")); f != "" {
		fields = []string{f}
	}

	hits, res, err := s.svc.SearchInScope(scopeExpr, rawQuery, search.Options{
		Regex:  regex,
		Invert: invert,
		Fields: fields,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	type hitItem struct {
		RepoID  string              `json:"repo_id"`
		Matches []search.FieldMatch `json:"matches,omitempty"`
	}
	items := make([]hitItem, 0, len(hits))
	for _, h := range hits {
		items = append(items, hitItem{RepoID: h.Repo.ID, Matches: h.Matches})
	}
	trail := "/"
	if res != nil {
		trail = res.Scope.TrailString()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scope": trail,
		"total": len(items),
		"hits":  items,
	})
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		added, err := s.svc.CreateGroup(body.Name)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"added": added, "name": strings.TrimSpace(body.Name)})

	case http.MethodPatch:
		var body struct {
			OldName string `json:"old_name"`
			NewName string `json:"new_name"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		updated, err := s.svc.RenameGroup(body.OldName, body.NewName)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated": updated})

	case http.MethodDelete:
		var body struct {
			Name string `json:"name"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		affected, err := s.svc.DeleteGroup(body.Name)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"affected": affected})

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleGroupsMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoIDs     []string `json:"repo_ids"`
		TargetGroup string   `json:"target_group"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.MoveReposToGroup(body.RepoIDs, body.TargetGroup)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGroupsUndo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Changes []service.GroupChange `json:"changes"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	restored, err := s.svc.UndoGroupChanges(body.Changes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": restored})
}

func (s *Server) handleGlobalTags(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPatch:
		var body struct {
			OldTag string `json:"old_tag"`
			NewTag string `json:"new_tag"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		n, err := s.svc.RenameGlobalTag(body.OldTag, body.NewTag)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated": n})

	case http.MethodDelete:
		var body struct {
			Tag string `json:"tag"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		n, err := s.svc.DeleteGlobalTag(body.Tag)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated": n})

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleDirRule(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var body struct {
			Path string `json:"path"`
			Note string `json:"note"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求体无效")
			return
		}
		if strings.TrimSpace(body.Path) == "" {
			writeJSONError(w, http.StatusBadRequest, "路径不能为空")
			return
		}
		var (
			clean   string
			changed bool
			err     error
		)
		switch kind {
		case "hide":
			clean, changed, err = s.svc.HideDir(body.Path, body.Note)
		case "unhide":
			clean, changed, err = s.svc.UnhideDir(body.Path)
		case "fold":
			clean, changed, err = s.svc.FoldDir(body.Path, body.Note)
		case "unfold":
			clean, changed, err = s.svc.UnfoldDir(body.Path)
		}
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": clean, "changed": changed})
	}
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Roots []string `json:"roots"`
		Fast  bool     `json:"fast"`
		Deep  bool     `json:"deep"`
		Size  bool     `json:"size"`
	}
	_ = decodeJSONBody(r, &body)
	if err := s.svc.StartScanAsync(body.Roots, body.Fast, body.Deep, body.Size); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, s.svc.ScanStatusSnapshot())
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.ScanStatusSnapshot())
}
