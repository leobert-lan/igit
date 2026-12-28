package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/scan"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
	"github.com/leobert-lan/igit/pkg/gittransport"
)

// RootStatus 描述单个扫描根目录的实时概览。
type RootStatus struct {
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	RepoCount int    `json:"repo_count"`
}

// ConfigSnapshot 是返回给 GUI 配置面板的只读快照。
type ConfigSnapshot struct {
	ConfigPath        string       `json:"config_path"`
	StatePath         string       `json:"state_path"`
	Roots             []RootStatus `json:"roots"`
	ExcludeNames      []string     `json:"exclude_names"`
	ExcludePaths      []string     `json:"exclude_paths"`
	MaxDepth          int          `json:"max_depth"`
	Jobs              int          `json:"jobs"`
	Fast              bool         `json:"fast"`
	Deep              bool         `json:"deep"`
	GitExe            string       `json:"git_exe"`
	TigExe            string       `json:"tig_exe"`
	TermCmd           string       `json:"term_cmd"`
	ExportDir         string       `json:"export_dir"`
	AutoOpenExport    bool         `json:"auto_open_export"`
	MissingCount      int          `json:"missing_count"`
	OutsideRootRepos  []string     `json:"outside_root_repos"`
}

// SettingsPatch 表示可更新的标量扫描/工具参数。
type SettingsPatch struct {
	MaxDepth       *int    `json:"max_depth"`
	Jobs           *int    `json:"jobs"`
	Fast           *bool   `json:"fast"`
	Deep           *bool   `json:"deep"`
	GitExe         *string `json:"git_exe"`
	TigExe         *string `json:"tig_exe"`
	TermCmd        *string `json:"term_cmd"`
	ExportDir      *string `json:"export_dir"`
	AutoOpenExport *bool   `json:"auto_open_export"`
}

// DiscoverCandidate 表示探测出的高频代码目录候选。
type DiscoverCandidate struct {
	Path    string `json:"path"`
	Count   int    `json:"count"`
	InRoots bool   `json:"in_roots"`
}

func expandHomePath(raw string) string {
	p := strings.TrimSpace(strings.Trim(raw, `"'`))
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// GetConfigSnapshot 获取配置与扫描根状态快照。
func (s *Service) GetConfigSnapshot() ConfigSnapshot {
	s.SyncFromDiskIfChanged()
	var snap ConfigSnapshot
	s.Read(func(cfg *config.Config, st *state.State) {
		roots := make([]RootStatus, 0, len(cfg.Roots))
		for _, root := range cfg.Roots {
			fi, err := os.Stat(root)
			exists := err == nil && fi.IsDir()
			cnt := 0
			for _, r := range st.Repos {
				if !st.IsHidden(r.Path) && util.HasPrefixPath(r.Path, root) {
					cnt++
				}
			}
			roots = append(roots, RootStatus{
				Path:      root,
				Exists:    exists,
				RepoCount: cnt,
			})
		}

		outside := []string{}
		missing := 0
		for _, r := range st.Repos {
			if r.Missing && !r.Ignored {
				missing++
			}
			if len(cfg.Roots) > 0 && !underAnyConfigRoot(r.Path, cfg.Roots) {
				outside = append(outside, r.Path)
			}
		}
		sort.Strings(outside)

		snap = ConfigSnapshot{
			ConfigPath:       s.cfgPath,
			StatePath:        s.stPath,
			Roots:            roots,
			ExcludeNames:     append([]string{}, cfg.ExcludeNames...),
			ExcludePaths:     append([]string{}, cfg.ExcludePaths...),
			MaxDepth:         cfg.MaxDepth,
			Jobs:             cfg.Jobs,
			Fast:             cfg.Fast,
			Deep:             cfg.Deep,
			GitExe:           cfg.GitExe,
			TigExe:           cfg.TigExe,
			TermCmd:          cfg.TermCmd,
			ExportDir:        cfg.ExportDir,
			AutoOpenExport:   cfg.ShouldAutoOpenExport(),
			MissingCount:     missing,
			OutsideRootRepos: outside,
		}
	})
	return snap
}

func underAnyConfigRoot(p string, roots []string) bool {
	for _, root := range roots {
		if util.HasPrefixPath(p, root) {
			return true
		}
	}
	return false
}

// AddScanRoot 添加扫描根目录（支持 ~ 展开，校验目标目录存在且拒绝 UNC / 控制字符）。
func (s *Service) AddScanRoot(raw string) (string, bool, error) {
	p := expandHomePath(raw)
	abs, err := gittransport.ValidateLocalDirPath(p)
	if err != nil {
		return "", false, err
	}
	var added bool
	var clean string
	err = s.MutateConfig(func(cfg *config.Config) error {
		added, clean = config.AddRoot(cfg, abs)
		return nil
	})
	return clean, added, err
}

// RemoveScanRoot 移除扫描根目录。
func (s *Service) RemoveScanRoot(raw string) (string, bool, error) {
	p := expandHomePath(raw)
	if p == "" {
		return "", false, fmt.Errorf("目录路径不能为空")
	}
	var removed bool
	var clean string
	err := s.MutateConfig(func(cfg *config.Config) error {
		removed, clean = config.RemoveRoot(cfg, p)
		return nil
	})
	return clean, removed, err
}

// MutateExclude 增删排除目录名或排除路径。
func (s *Service) MutateExclude(action, raw string) (bool, error) {
	val := strings.TrimSpace(raw)
	if val == "" {
		return false, fmt.Errorf("值不能为空")
	}
	var changed bool
	err := s.MutateConfig(func(cfg *config.Config) error {
		switch action {
		case "add_name":
			for _, n := range cfg.ExcludeNames {
				if strings.EqualFold(n, val) {
					return nil
				}
			}
			cfg.ExcludeNames = append(cfg.ExcludeNames, val)
			changed = true
		case "rm_name":
			kept := cfg.ExcludeNames[:0]
			for _, n := range cfg.ExcludeNames {
				if strings.EqualFold(n, val) {
					changed = true
					continue
				}
				kept = append(kept, n)
			}
			cfg.ExcludeNames = kept
		case "add_path":
			p := expandHomePath(val)
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			for _, existing := range cfg.ExcludePaths {
				if strings.EqualFold(filepath.Clean(existing), filepath.Clean(p)) {
					return nil
				}
			}
			cfg.ExcludePaths = append(cfg.ExcludePaths, p)
			changed = true
		case "rm_path":
			p := expandHomePath(val)
			kept := cfg.ExcludePaths[:0]
			for _, existing := range cfg.ExcludePaths {
				if strings.EqualFold(filepath.Clean(existing), filepath.Clean(p)) {
					changed = true
					continue
				}
				kept = append(kept, existing)
			}
			cfg.ExcludePaths = kept
		default:
			return fmt.Errorf("不支持的操作: %s", action)
		}
		return nil
	})
	return changed, err
}

// UpdateSettings 更新并发、深度、工具路径等配置项。
func (s *Service) UpdateSettings(patch SettingsPatch) error {
	return s.MutateConfig(func(cfg *config.Config) error {
		if patch.MaxDepth != nil {
			if *patch.MaxDepth < 1 || *patch.MaxDepth > 50 {
				return fmt.Errorf("深度范围应为 1-50")
			}
			cfg.MaxDepth = *patch.MaxDepth
		}
		if patch.Jobs != nil {
			if *patch.Jobs < 1 || *patch.Jobs > 64 {
				return fmt.Errorf("并发范围应为 1-64")
			}
			cfg.Jobs = *patch.Jobs
		}
		if patch.Fast != nil {
			cfg.Fast = *patch.Fast
		}
		if patch.Deep != nil {
			cfg.Deep = *patch.Deep
		}
		if patch.GitExe != nil {
			cleanGit, err := gittransport.ValidateGitExe(*patch.GitExe)
			if err != nil {
				return fmt.Errorf("git_exe 校验失败: %w", err)
			}
			cfg.GitExe = cleanGit
		}
		if patch.TigExe != nil {
			cleanTig, err := gittransport.ValidateTigExe(*patch.TigExe)
			if err != nil {
				return fmt.Errorf("tig_exe 校验失败: %w", err)
			}
			cfg.TigExe = cleanTig
		}
		if patch.TermCmd != nil {
			trimmed := strings.TrimSpace(*patch.TermCmd)
			if err := gittransport.ValidateTermCmdTemplate(trimmed); err != nil {
				return fmt.Errorf("term_cmd 校验失败: %w", err)
			}
			cfg.TermCmd = trimmed
		}
		if patch.ExportDir != nil {
			exp := expandHomePath(*patch.ExportDir)
			if exp != "" {
				if gittransport.HasControlChars(exp) || gittransport.IsUNCPath(exp) {
					return fmt.Errorf("export_dir 不能包含控制字符或 UNC 网络路径")
				}
			}
			cfg.ExportDir = exp
		}
		if patch.AutoOpenExport != nil {
			v := *patch.AutoOpenExport
			cfg.AutoOpenExport = &v
		}
		return nil
	})
}

// PruneMissingRepos 清理磁盘上已丢失且未忽略的记录。
func (s *Service) PruneMissingRepos() (int, error) {
	var dropped int
	err := s.MutateState(func(st *state.State) error {
		dropped = len(st.PruneMissing())
		return nil
	})
	return dropped, err
}

// PruneOutsideRootsRepos 从状态清单中移除不在任何已配置扫描根下的历史残留记录（绝不删磁盘文件）。
func (s *Service) PruneOutsideRootsRepos() (int, error) {
	var roots []string
	s.Read(func(cfg *config.Config, _ *state.State) {
		roots = append([]string(nil), cfg.Roots...)
	})
	if len(roots) == 0 {
		return 0, fmt.Errorf("尚未配置扫描根目录")
	}
	var removed int
	err := s.MutateState(func(st *state.State) error {
		kept := make([]*state.Repo, 0, len(st.Repos))
		for _, r := range st.Repos {
			if !underAnyConfigRoot(r.Path, roots) {
				removed++
				continue
			}
			kept = append(kept, r)
		}
		st.Repos = kept
		return nil
	})
	return removed, err
}

// RemoveRepoRecord 仅从状态清单移除单条仓库记录（不删除磁盘文件）。
func (s *Service) RemoveRepoRecord(repoID string) (bool, error) {
	var ok bool
	err := s.MutateState(func(st *state.State) error {
		ok = st.Remove(repoID)
		return nil
	})
	return ok, err
}

// DiscoverRoots 轻量粗扫用户目录（或 Windows 固定盘符）以推荐常见代码目录，排除隐藏/点目录噪音。
func (s *Service) DiscoverRoots() ([]DiscoverCandidate, error) {
	var probeRoots []string
	if runtime.GOOS == "windows" {
		for c := 'C'; c <= 'Z'; c++ {
			p := string(c) + `:\`
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				probeRoots = append(probeRoots, p)
			}
		}
	} else {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			probeRoots = append(probeRoots, home)
		}
	}
	if len(probeRoots) == 0 {
		return []DiscoverCandidate{}, nil
	}

	var excludeNames, excludePaths, currentRoots []string
	var jobs int
	var gitExe string
	s.Read(func(cfg *config.Config, _ *state.State) {
		excludeNames = append([]string{}, cfg.ExcludeNames...)
		excludePaths = append([]string{}, cfg.ExcludePaths...)
		currentRoots = append([]string{}, cfg.Roots...)
		jobs = cfg.Jobs
		gitExe = cfg.GitExe
	})
	// 探测阶段跳过常见点目录与 macOS Library，避免扫进应用内部快照仓（如 .gemini）
	excludeNames = append(excludeNames, "Library", ".gemini", ".Trash", ".npm", ".cargo", ".rustup", ".local", ".config")

	res, err := scan.Run(scan.Options{
		Roots:        probeRoots,
		ExcludeNames: excludeNames,
		ExcludePaths: excludePaths,
		MaxDepth:     4,
		Jobs:         jobs,
		Fast:         true,
		GitExe:       gitExe,
	})
	if err != nil {
		return nil, err
	}

	buckets := map[string]int{}
	for _, r := range res.Repos {
		key := discoverBucket(probeRoots, r.Path)
		if key != "" {
			buckets[key]++
		}
	}

	out := make([]DiscoverCandidate, 0, len(buckets))
	for dir, cnt := range buckets {
		inRoots := false
		for _, cr := range currentRoots {
			if strings.EqualFold(filepath.Clean(cr), filepath.Clean(dir)) || util.HasPrefixPath(dir, cr) {
				inRoots = true
				break
			}
		}
		out = append(out, DiscoverCandidate{
			Path:    dir,
			Count:   cnt,
			InRoots: inRoots,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Path < out[j].Path
	})
	if len(out) > 15 {
		out = out[:15]
	}
	return out, nil
}

func discoverBucket(roots []string, repoPath string) string {
	for _, root := range roots {
		rel, err := filepath.Rel(root, repoPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		// 取根下第 1~2 层作为推荐根目录（如 ~/work 或 D:\work）
		take := 1
		if len(parts) >= 3 && runtime.GOOS == "windows" {
			take = 2
		}
		if len(parts) <= take {
			return filepath.Dir(repoPath)
		}
		return filepath.Join(append([]string{root}, parts[:take]...)...)
	}
	return filepath.Dir(repoPath)
}
