package service

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/scan"
	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/search"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
)

// Event 是广播给 SSE 客户端或其他监听者的实时事件。
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

// StateChangeEvent 描述状态变更的来源、影响范围与单调递增序列号，供 GUI 精确局部刷新。
type StateChangeEvent struct {
	Source string `json:"source"`            // "local" | "external"
	Scope  string `json:"scope"`             // "repo" | "workspace"
	RepoID string `json:"repo_id,omitempty"` // 仅当 Scope == "repo" 时存在
	Kind   string `json:"kind,omitempty"`    // "note" | "tag" | "gitops" | "group" | "dir_rule" | "scan" | "external"
	Seq    uint64 `json:"seq"`
}

// ScanProgress 描述后台扫描任务状态。
type ScanProgress struct {
	Running       bool     `json:"running"`
	Roots         []string `json:"roots,omitempty"`
	DirsVisited   int      `json:"dirs_visited"`
	ReposFound    int      `json:"repos_found"`
	Added         int      `json:"added,omitempty"`
	Missing       int      `json:"missing,omitempty"`
	DurationMS    int64    `json:"duration_ms,omitempty"`
	Error         string   `json:"error,omitempty"`
	FinishedAt    string   `json:"finished_at,omitempty"`
	LastStartedAt string   `json:"last_started_at,omitempty"`
}

// Service 是 REPL 与内嵌 Web GUI 共享的核心业务服务层。
// 通过进程内读写锁 + 磁盘 ModTime 校验，保证双端同时读写 state.json / config.json 时安全一致。
type Service struct {
	mu         sync.RWMutex
	home       string
	cfgPath    string
	stPath     string
	cfg        *config.Config
	st         *state.State
	stModTime  time.Time
	cfgModTime time.Time

	subMu  sync.Mutex
	nextID int
	subs   map[int]func(Event)

	scanMu   sync.Mutex
	scanStat ScanProgress
	stateSeq atomic.Uint64
	vault    *security.VaultSession
	sshCache *security.SSHPassphraseCache
}

// VaultSession 返回当前进程共享的保险库会话。
func (s *Service) VaultSession() *security.VaultSession {
	return s.vault
}

// SSHCache 返回当前进程共享的 SSH 口令内存缓存。
func (s *Service) SSHCache() *security.SSHPassphraseCache {
	return s.sshCache
}

// StateSeq 返回当前进程内状态变更的单调递增序列号。
func (s *Service) StateSeq() uint64 {
	return s.stateSeq.Load()
}

// New 创建共享服务实例，复用调用方已经载入的 cfg 和 st 指针，保证 REPL 同进程内嵌 GUI 共享内存视图。
func New(home, cfgPath, stPath string, cfg *config.Config, st *state.State) *Service {
	s := &Service{
		home:     home,
		cfgPath:  cfgPath,
		stPath:   stPath,
		cfg:      cfg,
		st:       st,
		subs:     map[int]func(Event){},
		vault:    security.NewVaultSession(),
		sshCache: security.NewSSHPassphraseCache(),
	}
	s.stModTime = fileModTime(stPath)
	s.cfgModTime = fileModTime(cfgPath)
	return s
}

func fileModTime(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// Subscribe 注册实时事件监听器，返回取消订阅函数。
func (s *Service) Subscribe(fn func(Event)) func() {
	s.subMu.Lock()
	s.nextID++
	id := s.nextID
	s.subs[id] = fn
	s.subMu.Unlock()
	return func() {
		s.subMu.Lock()
		delete(s.subs, id)
		s.subMu.Unlock()
	}
}

func (s *Service) broadcast(ev Event) {
	s.subMu.Lock()
	fns := make([]func(Event), 0, len(s.subs))
	for _, fn := range s.subs {
		fns = append(fns, fn)
	}
	s.subMu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// StartWatcher 周期性检测外部进程（如另一个终端里的 REPL）对 state.json/config.json 的修改，
// 变更时重新加载并广播 state_changed 事件。
func (s *Service) StartWatcher(ctx context.Context) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.SyncFromDiskIfChanged()
			}
		}
	}()
}

// SyncFromDiskIfChanged 若磁盘上的 state.json 或 config.json 被外部进程更新，则原地同步内存对象。
func (s *Service) SyncFromDiskIfChanged() bool {
	s.mu.Lock()
	changed := s.syncLocked()
	var seq uint64
	if changed {
		seq = s.stateSeq.Add(1)
	}
	s.mu.Unlock()
	if changed {
		s.broadcast(Event{
			Type: "state_changed",
			Data: StateChangeEvent{
				Source: "external",
				Scope:  "workspace",
				Kind:   "external",
				Seq:    seq,
			},
		})
	}
	return changed
}

func (s *Service) syncLocked() bool {
	changed := false
	if mt := fileModTime(s.stPath); !mt.IsZero() && mt.After(s.stModTime) {
		if fresh, err := state.Load(s.stPath); err == nil {
			// 原地拷贝字段，保持外部持有的 *state.State 指针有效
			s.st.Version = fresh.Version
			s.st.UpdatedAt = fresh.UpdatedAt
			s.st.Repos = fresh.Repos
			s.st.Scans = fresh.Scans
			s.st.Hidden = fresh.Hidden
			s.st.Folded = fresh.Folded
			s.st.Groups = fresh.Groups
			s.stModTime = mt
			changed = true
		}
	}
	if mt := fileModTime(s.cfgPath); !mt.IsZero() && mt.After(s.cfgModTime) {
		if fresh, err := config.Load(s.cfgPath); err == nil {
			*s.cfg = *fresh
			s.cfgModTime = mt
			changed = true
		}
	}
	return changed
}

// Read 在读锁下访问当前状态与配置（不触发外部磁盘 IO）。
func (s *Service) Read(fn func(cfg *config.Config, st *state.State)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.cfg, s.st)
}

// MutateState 在写锁下先同步外部变更，再执行修改、原子写盘并广播事件。
func (s *Service) MutateState(fn func(st *state.State) error) error {
	return s.MutateStateWithMeta(StateChangeEvent{
		Source: "local",
		Scope:  "workspace",
	}, fn)
}

// MutateStateWithMeta 在写锁下修改并保存状态，同时携带细粒度变更元信息广播 SSE 事件。
func (s *Service) MutateStateWithMeta(meta StateChangeEvent, fn func(st *state.State) error) error {
	s.mu.Lock()
	s.syncLocked()
	if err := fn(s.st); err != nil {
		s.mu.Unlock()
		return err
	}
	if err := s.st.Save(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.stModTime = fileModTime(s.stPath)
	seq := s.stateSeq.Add(1)
	s.mu.Unlock()

	if meta.Source == "" {
		meta.Source = "local"
	}
	if meta.Scope == "" {
		meta.Scope = "workspace"
	}
	meta.Seq = seq
	s.broadcast(Event{Type: "state_changed", Data: meta})
	return nil
}

// MutateConfig 在写锁下修改并保存 config.json。
func (s *Service) MutateConfig(fn func(cfg *config.Config) error) error {
	s.mu.Lock()
	s.syncLocked()
	if err := fn(s.cfg); err != nil {
		s.mu.Unlock()
		return err
	}
	if err := config.Save(s.cfgPath, s.cfg); err != nil {
		s.mu.Unlock()
		return err
	}
	s.cfgModTime = fileModTime(s.cfgPath)
	s.mu.Unlock()
	s.broadcast(Event{Type: "config_changed"})
	return nil
}

// Home 返回当前数据目录。
func (s *Service) Home() string { return s.home }

// ConfigPath 返回配置文件路径。
func (s *Service) ConfigPath() string { return s.cfgPath }

// StatePath 返回状态文件路径。
func (s *Service) StatePath() string { return s.stPath }

// GetRepoClone 按 ID 安全读取单个仓库的浅拷贝（字段副本）。
func (s *Service) GetRepoClone(repoID string) (*state.Repo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.st.Repos {
		if r.ID == repoID {
			cp := cloneRepo(r)
			return cp, true
		}
	}
	return nil, false
}

func cloneRepo(r *state.Repo) *state.Repo {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Tags != nil {
		cp.Tags = append([]string(nil), r.Tags...)
	}
	if r.Remotes != nil {
		cp.Remotes = make(map[string]string, len(r.Remotes))
		for k, v := range r.Remotes {
			cp.Remotes[k] = v
		}
	}
	return &cp
}

// SearchInScope 在指定作用域（空串代表全盘可见集）内执行元数据 grep 检索。
func (s *Service) SearchInScope(scopeExpr, rawQuery string, opts search.Options) ([]search.Hit, *scope.Resolved, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var pool []*state.Repo
	var res *scope.Resolved
	if strings.TrimSpace(scopeExpr) == "" || strings.TrimSpace(scopeExpr) == "/" {
		sc := scope.Scope{Source: scope.SourceRoot}
		r, err := scope.Resolve(sc, s.st)
		if err != nil {
			return nil, nil, err
		}
		res = r
		pool = r.Repos
	} else {
		sc, err := scope.Parse(scopeExpr)
		if err != nil {
			return nil, nil, err
		}
		r, err := scope.Resolve(sc, s.st)
		if err != nil {
			return nil, nil, err
		}
		res = r
		pool = r.Repos
	}

	if opts.DupeIDs == nil {
		opts.DupeIDs = search.ComputeDupeIDSet(scope.Visible(s.st))
	}
	hits, err := search.Execute(pool, rawQuery, opts)
	if err != nil {
		return nil, res, err
	}
	cloned := make([]search.Hit, len(hits))
	for i, h := range hits {
		cloned[i] = search.Hit{Repo: cloneRepo(h.Repo), Matches: h.Matches}
	}
	return cloned, res, nil
}

// FindDupesForRepo 查找全盘与指定仓库同源的其它重复克隆。
func (s *Service) FindDupesForRepo(repoID string) []*state.Repo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	vis := scope.Visible(s.st)
	dm := search.ComputeDupeMap(vis)
	list := dm[repoID]
	out := make([]*state.Repo, 0, len(list))
	for _, r := range list {
		out = append(out, cloneRepo(r))
	}
	return out
}

// FindNestedRepos 查找位于指定仓库路径之下的嵌套子仓库/子模块。
func (s *Service) FindNestedRepos(repoID string) []*state.Repo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var base string
	for _, r := range s.st.Repos {
		if r.ID == repoID {
			base = util.NormalizePath(r.Path)
			break
		}
	}
	if base == "" {
		return nil
	}
	var out []*state.Repo
	for _, r := range scope.Visible(s.st) {
		rp := util.NormalizePath(r.Path)
		if rp != base && util.HasPrefixPath(rp, base) {
			out = append(out, cloneRepo(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// RefreshRepo 原位重新检测单个仓库的 Git 客观状态并保存。
func (s *Service) RefreshRepo(repoID string) (*state.Repo, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	s.mu.RLock()
	gitExe := s.cfg.GitExe
	s.mu.RUnlock()

	updated := gitinfo.Inspect(r.Path, r.Kind, gitExe, true)
	if updated == nil {
		return nil, fmt.Errorf("检测仓库失败: %s", r.Path)
	}
	var out *state.Repo
	err := s.MutateStateWithMeta(StateChangeEvent{
		Source: "local",
		Scope:  "repo",
		RepoID: repoID,
		Kind:   "gitops",
	}, func(st *state.State) error {
		for _, cur := range st.Repos {
			if cur.ID == repoID {
				cur.Branch = updated.Branch
				cur.Detached = updated.Detached
				cur.Commit = updated.Commit
				cur.CommitAt = updated.CommitAt
				cur.Author = updated.Author
				cur.Subject = updated.Subject
				cur.Dirty = updated.Dirty
				cur.Staged = updated.Staged
				cur.Unstaged = updated.Unstaged
				cur.Untracked = updated.Untracked
				cur.Ahead = updated.Ahead
				cur.Behind = updated.Behind
				cur.HasUpstream = updated.HasUpstream
				cur.Remotes = updated.Remotes
				cur.PrimaryURL = updated.PrimaryURL
				cur.ScanIssue = updated.ScanIssue
				cur.LastSeen = time.Now().Format(time.RFC3339)
				cur.Missing = false
				out = cloneRepo(cur)
				return nil
			}
		}
		return fmt.Errorf("仓库已不存在于状态清单: %s", repoID)
	})
	return out, err
}

// ScanStatusSnapshot 返回当前后台扫描任务状态快照。
func (s *Service) ScanStatusSnapshot() ScanProgress {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	cp := s.scanStat
	if cp.Roots != nil {
		cp.Roots = append([]string(nil), cp.Roots...)
	}
	return cp
}

// StartScanAsync 启动异步扫描任务（若已有扫描在运行则返回错误），并通过事件总线广播进度与结果。
func (s *Service) StartScanAsync(roots []string, fast, deep, withSize bool) error {
	s.mu.RLock()
	if len(roots) == 0 {
		roots = append([]string(nil), s.cfg.Roots...)
	}
	excludeNames := append([]string(nil), s.cfg.ExcludeNames...)
	excludePaths := append([]string(nil), s.cfg.ExcludePaths...)
	skipPrefixes := s.st.HiddenPaths()
	maxDepth := s.cfg.MaxDepth
	jobs := s.cfg.Jobs
	gitExe := s.cfg.GitExe
	cfgFast := s.cfg.Fast
	cfgDeep := s.cfg.Deep
	ignoredMap := map[string]bool{}
	ignoredIDs := []string{}
	for _, r := range s.st.Repos {
		if r.Ignored {
			ignoredMap[r.ID] = true
			ignoredIDs = append(ignoredIDs, r.ID)
		}
	}
	s.mu.RUnlock()

	if len(roots) == 0 {
		return fmt.Errorf("未配置扫描根目录")
	}

	s.scanMu.Lock()
	if s.scanStat.Running {
		s.scanMu.Unlock()
		return fmt.Errorf("已有扫描任务正在运行")
	}
	s.scanStat = ScanProgress{
		Running:       true,
		Roots:         append([]string(nil), roots...),
		LastStartedAt: time.Now().Format(time.RFC3339),
	}
	snap := s.scanStat
	s.scanMu.Unlock()
	s.broadcast(Event{Type: "scan_progress", Data: snap})

	go func() {
		res, err := scan.Run(scan.Options{
			Roots:        roots,
			ExcludeNames: excludeNames,
			ExcludePaths: excludePaths,
			SkipPrefixes: skipPrefixes,
			IgnoredIDs:   ignoredMap,
			MaxDepth:     maxDepth,
			Jobs:         jobs,
			Fast:         cfgFast || fast,
			Deep:         cfgDeep || deep,
			Size:         withSize,
			GitExe:       gitExe,
			Progress: func(visited, found int) {
				s.scanMu.Lock()
				s.scanStat.DirsVisited = visited
				s.scanStat.ReposFound = found
				p := s.scanStat
				s.scanMu.Unlock()
				s.broadcast(Event{Type: "scan_progress", Data: p})
			},
		})
		if err != nil {
			s.scanMu.Lock()
			s.scanStat.Running = false
			s.scanStat.Error = err.Error()
			s.scanStat.FinishedAt = time.Now().Format(time.RFC3339)
			p := s.scanStat
			s.scanMu.Unlock()
			s.broadcast(Event{Type: "scan_error", Data: p})
			return
		}

		seen := map[string]bool{}
		for _, r := range res.Repos {
			seen[r.ID] = true
		}
		var added, missing int
		saveErr := s.MutateStateWithMeta(StateChangeEvent{
			Source: "local",
			Scope:  "workspace",
			Kind:   "scan",
		}, func(st *state.State) error {
			noMissing := append([]string{}, ignoredIDs...)
			noMissing = append(noMissing, st.HiddenPaths()...)
			noMissing = append(noMissing, excludePaths...)
			added = st.Upsert(res.Repos, seen, roots, noMissing)
			for _, r := range st.Repos {
				if r.Missing {
					missing++
				}
			}
			st.Scans = append(st.Scans, state.ScanRecord{
				At:         time.Now().Format(time.RFC3339),
				Roots:      roots,
				Found:      len(res.Repos),
				New:        added,
				Missing:    missing,
				SkippedIgn: res.SkippedIgnore,
				DurationMS: res.Duration.Milliseconds(),
				Dirs:       res.Dirs,
				Fast:       cfgFast || fast,
			})
			if len(st.Scans) > 50 {
				st.Scans = st.Scans[len(st.Scans)-50:]
			}
			return nil
		})

		s.scanMu.Lock()
		s.scanStat.Running = false
		s.scanStat.DirsVisited = res.Dirs
		s.scanStat.ReposFound = len(res.Repos)
		s.scanStat.Added = added
		s.scanStat.Missing = missing
		s.scanStat.DurationMS = res.Duration.Milliseconds()
		s.scanStat.FinishedAt = time.Now().Format(time.RFC3339)
		if saveErr != nil {
			s.scanStat.Error = saveErr.Error()
		}
		p := s.scanStat
		s.scanMu.Unlock()
		if saveErr != nil {
			s.broadcast(Event{Type: "scan_error", Data: p})
		} else {
			s.broadcast(Event{Type: "scan_done", Data: p})
		}
	}()
	return nil
}
