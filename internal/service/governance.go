package service

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/state"
)

// GroupChange 记录单个仓库的分组变更前后快照，供前端确认提示与 Undo 使用。
type GroupChange struct {
	RepoID    string `json:"repo_id"`
	Name      string `json:"name"`
	PrevGroup string `json:"prev_group"`
	NextGroup string `json:"next_group"`
}

// MoveGroupResult 返回批量迁移分组的结果。
type MoveGroupResult struct {
	TargetGroup string        `json:"target_group"`
	Changes     []GroupChange `json:"changes"`
}

// CreateGroup 新建空分组。
func (s *Service) CreateGroup(name string) (bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, fmt.Errorf("分组名不能为空")
	}
	var added bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "group"}, func(st *state.State) error {
		added = st.AddGroup(name)
		return nil
	})
	return added, err
}

// RenameGroup 重命名分组并更新所有成员仓库。
func (s *Service) RenameGroup(oldName, newName string) (int, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" {
		return 0, fmt.Errorf("分组名不能为空")
	}
	if strings.EqualFold(oldName, newName) && oldName == newName {
		return 0, nil
	}
	var updated int
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "group"}, func(st *state.State) error {
		if !st.HasGroup(oldName) {
			return fmt.Errorf("分组不存在: %s", oldName)
		}
		if !strings.EqualFold(oldName, newName) && st.HasGroup(newName) {
			return fmt.Errorf("目标分组已存在: %s", newName)
		}
		newGroups := make([]string, 0, len(st.Groups))
		foundExplicit := false
		for _, g := range st.Groups {
			if strings.EqualFold(g, oldName) {
				newGroups = append(newGroups, newName)
				foundExplicit = true
			} else {
				newGroups = append(newGroups, g)
			}
		}
		if !foundExplicit {
			newGroups = append(newGroups, newName)
		}
		sort.Strings(newGroups)
		st.Groups = newGroups

		for _, r := range st.Repos {
			if strings.EqualFold(r.Group, oldName) {
				r.Group = newName
				updated++
			}
		}
		return nil
	})
	return updated, err
}

// DeleteGroup 删除分组并解除成员关联。
func (s *Service) DeleteGroup(name string) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("分组名不能为空")
	}
	var affected int
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "group"}, func(st *state.State) error {
		for _, r := range st.Repos {
			if strings.EqualFold(r.Group, name) {
				affected++
			}
		}
		if !st.RemoveGroup(name) {
			return fmt.Errorf("分组不存在: %s", name)
		}
		return nil
	})
	return affected, err
}

// MoveReposToGroup 将一批仓库移入目标分组（targetGroup 为空串表示移出至未分组），返回精确变更快照。
func (s *Service) MoveReposToGroup(repoIDs []string, targetGroup string) (MoveGroupResult, error) {
	targetGroup = strings.TrimSpace(targetGroup)
	idSet := map[string]bool{}
	for _, id := range repoIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return MoveGroupResult{TargetGroup: targetGroup}, nil
	}

	res := MoveGroupResult{TargetGroup: targetGroup}
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "group"}, func(st *state.State) error {
		canonical := targetGroup
		if targetGroup != "" {
			// 复用已有大小写形式，避免分裂出大小写不同但同名的组
			matched := false
			for _, g := range st.AllGroups() {
				if strings.EqualFold(g, targetGroup) {
					canonical = g
					matched = true
					break
				}
			}
			if !matched {
				st.AddGroup(targetGroup)
			}
		}
		res.TargetGroup = canonical
		now := time.Now().Format(time.RFC3339)
		for _, r := range st.Repos {
			if !idSet[r.ID] {
				continue
			}
			if r.Group == canonical {
				continue
			}
			res.Changes = append(res.Changes, GroupChange{
				RepoID:    r.ID,
				Name:      r.Name,
				PrevGroup: r.Group,
				NextGroup: canonical,
			})
			r.Group = canonical
			r.ReviewedAt = now
		}
		return nil
	})
	return res, err
}

// UndoGroupChanges 按变更快照恢复各仓库先前的分组归属。
func (s *Service) UndoGroupChanges(changes []GroupChange) (int, error) {
	if len(changes) == 0 {
		return 0, nil
	}
	byID := make(map[string]string, len(changes))
	for _, c := range changes {
		byID[c.RepoID] = c.PrevGroup
	}
	var restored int
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "group"}, func(st *state.State) error {
		for _, r := range st.Repos {
			prev, ok := byID[r.ID]
			if !ok {
				continue
			}
			if prev != "" && !st.HasGroup(prev) {
				st.AddGroup(prev)
			}
			if r.Group != prev {
				r.Group = prev
				restored++
			}
		}
		return nil
	})
	return restored, err
}

// SetRepoTags 覆盖设置单个仓库的标签集合（自动去重清洗）。
func (s *Service) SetRepoTags(repoID string, tags []string) ([]string, error) {
	cleaned := cleanTags(tags)
	var out []string
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "repo", RepoID: repoID, Kind: "tag"}, func(st *state.State) error {
		for _, r := range st.Repos {
			if r.ID == repoID {
				r.Tags = cleaned
				r.ReviewedAt = time.Now().Format(time.RFC3339)
				out = append([]string(nil), r.Tags...)
				return nil
			}
		}
		return fmt.Errorf("未找到仓库: %s", repoID)
	})
	return out, err
}

// ToggleRepoTag 切换单个仓库的指定标签；返回更新后的标签列表及当前是否已选中。
func (s *Service) ToggleRepoTag(repoID, rawTag string) ([]string, bool, error) {
	tag := strings.TrimSpace(rawTag)
	if tag == "" {
		return nil, false, fmt.Errorf("标签名不能为空")
	}
	var out []string
	var active bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "repo", RepoID: repoID, Kind: "tag"}, func(st *state.State) error {
		for _, r := range st.Repos {
			if r.ID != repoID {
				continue
			}
			kept := make([]string, 0, len(r.Tags)+1)
			removed := false
			for _, t := range r.Tags {
				if strings.EqualFold(t, tag) {
					removed = true
					continue
				}
				kept = append(kept, t)
			}
			if !removed {
				// 尽量复用全局已有标签的大小写
				canon := canonicalTagName(st, tag)
				kept = append(kept, canon)
				active = true
			}
			r.Tags = cleanTags(kept)
			r.ReviewedAt = time.Now().Format(time.RFC3339)
			out = append([]string(nil), r.Tags...)
			return nil
		}
		return fmt.Errorf("未找到仓库: %s", repoID)
	})
	return out, active, err
}

// RenameGlobalTag 重命名全盘所有仓库上的指定标签。
func (s *Service) RenameGlobalTag(oldTag, newTag string) (int, error) {
	oldTag = strings.TrimSpace(oldTag)
	newTag = strings.TrimSpace(newTag)
	if oldTag == "" || newTag == "" {
		return 0, fmt.Errorf("标签名不能为空")
	}
	var count int
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "tag"}, func(st *state.State) error {
		for _, r := range st.Repos {
			changed := false
			next := make([]string, 0, len(r.Tags))
			for _, t := range r.Tags {
				if strings.EqualFold(t, oldTag) {
					next = append(next, newTag)
					changed = true
				} else {
					next = append(next, t)
				}
			}
			if changed {
				r.Tags = cleanTags(next)
				count++
			}
		}
		return nil
	})
	return count, err
}

// DeleteGlobalTag 从全盘所有仓库移除指定标签。
func (s *Service) DeleteGlobalTag(tag string) (int, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return 0, fmt.Errorf("标签名不能为空")
	}
	var count int
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "tag"}, func(st *state.State) error {
		for _, r := range st.Repos {
			kept := make([]string, 0, len(r.Tags))
			removed := false
			for _, t := range r.Tags {
				if strings.EqualFold(t, tag) {
					removed = true
					continue
				}
				kept = append(kept, t)
			}
			if removed {
				r.Tags = kept
				count++
			}
		}
		return nil
	})
	return count, err
}

// SetRepoNote 更新仓库备注。
func (s *Service) SetRepoNote(repoID, note string) error {
	note = strings.TrimSpace(note)
	return s.MutateStateWithMeta(StateChangeEvent{Scope: "repo", RepoID: repoID, Kind: "note"}, func(st *state.State) error {
		for _, r := range st.Repos {
			if r.ID == repoID {
				r.Note = note
				r.ReviewedAt = time.Now().Format(time.RFC3339)
				return nil
			}
		}
		return fmt.Errorf("未找到仓库: %s", repoID)
	})
}

// HideDir / UnhideDir / FoldDir / UnfoldDir 目录级治理规则。
func (s *Service) HideDir(dir, note string) (string, bool, error) {
	var clean string
	var added bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "dir_rule"}, func(st *state.State) error {
		clean, added = st.Hide(dir, note)
		return nil
	})
	return clean, added, err
}

func (s *Service) UnhideDir(dir string) (string, bool, error) {
	var clean string
	var removed bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "dir_rule"}, func(st *state.State) error {
		clean, removed = st.Unhide(dir)
		return nil
	})
	return clean, removed, err
}

func (s *Service) FoldDir(dir, note string) (string, bool, error) {
	var clean string
	var added bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "dir_rule"}, func(st *state.State) error {
		clean, added = st.Fold(dir, note)
		return nil
	})
	return clean, added, err
}

func (s *Service) UnfoldDir(dir string) (string, bool, error) {
	var clean string
	var removed bool
	err := s.MutateStateWithMeta(StateChangeEvent{Scope: "workspace", Kind: "dir_rule"}, func(st *state.State) error {
		clean, removed = st.Unfold(dir)
		return nil
	})
	return clean, removed, err
}

func canonicalTagName(st *state.State, raw string) string {
	for _, r := range st.Repos {
		for _, t := range r.Tags {
			if strings.EqualFold(t, raw) {
				return t
			}
		}
	}
	return raw
}

func cleanTags(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		k := strings.ToLower(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}
