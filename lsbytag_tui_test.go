package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/leobert-lan/igit/internal/state"
)

func createTestRepoPool() []*state.Repo {
	return []*state.Repo{
		{ID: "r1", Path: "D:/work/repo-algo", Name: "repo-algo", Tags: []string{"client-bsi", "rust", "sdk"}, Group: "Core"},
		{ID: "r2", Path: "D:/work/repo-core", Name: "repo-core", Tags: []string{"client-bsi", "rust", "cli"}, Group: "Core"},
		{ID: "r3", Path: "D:/work/repo-ui", Name: "repo-ui", Tags: []string{"client-bsi", "flutter"}, Group: "Frontend"},
		{ID: "r4", Path: "D:/work/backend-srv", Name: "backend-srv", Tags: []string{"backend", "go"}, Group: "Cloud"},
	}
}

func TestLsByTagTUIInitialState(t *testing.T) {
	pool := createTestRepoPool()
	m := initialLsByTagModel(nil, pool, nil)

	if len(m.matchedRepos) != 4 {
		t.Fatalf("初始无标签时应匹配全部 4 个仓库, 实际: %d", len(m.matchedRepos))
	}
	if len(m.activeTags) != 0 {
		t.Fatalf("初始已选标签应为空, 实际: %d", len(m.activeTags))
	}
	if m.focus != focusTags {
		t.Fatalf("初始焦点应在标签区 (focusTags)")
	}
	if len(m.candidateTags) == 0 {
		t.Fatalf("初始候选伴生标签不应为空")
	}

	// 传递初始标签
	m2 := initialLsByTagModel(nil, pool, []string{"client-bsi"})
	if len(m2.matchedRepos) != 3 {
		t.Fatalf("指定 client-bsi 初始过滤应命中 3 个仓库, 实际: %d", len(m2.matchedRepos))
	}
	if !m2.activeTags["client-bsi"] {
		t.Fatalf("client-bsi 应处于激活状态")
	}
}

func TestLsByTagTUIKeyboardInteraction(t *testing.T) {
	pool := createTestRepoPool()
	m := initialLsByTagModel(nil, pool, nil)

	// 1. 测试在标签区按 Space 勾选当前指向的标签
	firstTag := m.candidateTags[0].name
	mUpdated, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = mUpdated.(lsByTagModel)

	if !m.activeTags[strings.ToLower(firstTag)] {
		t.Fatalf("按空格后标签 %s 应被激活", firstTag)
	}

	// 2. 测试再次按 Space 取消该标签
	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = mUpdated.(lsByTagModel)
	if m.activeTags[strings.ToLower(firstTag)] {
		t.Fatalf("再次按空格后标签 %s 应被取消激活", firstTag)
	}

	// 3. 测试上下移动光标
	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = mUpdated.(lsByTagModel)
	if m.tagCursor != 1 {
		t.Fatalf("光标下移期望为 1, 实际: %d", m.tagCursor)
	}

	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = mUpdated.(lsByTagModel)
	if m.tagCursor != 0 {
		t.Fatalf("光标上移期望为 0, 实际: %d", m.tagCursor)
	}

	// 4. 测试激活 client-bsi
	// 找到 client-bsi 所在索引并移动光标激活
	for i, it := range m.candidateTags {
		if strings.EqualFold(it.name, "client-bsi") {
			m.tagCursor = i
			break
		}
	}
	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = mUpdated.(lsByTagModel)
	if len(m.matchedRepos) != 3 {
		t.Fatalf("激活 client-bsi 应命中 3 个仓库, 实际: %d", len(m.matchedRepos))
	}

	// 5. 焦点切换 (Tab 切换到仓库清单)
	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = mUpdated.(lsByTagModel)
	if m.focus != focusRepos {
		t.Fatalf("按 Tab 后焦点应切换至仓库列表 (focusRepos)")
	}

	// 6. 在仓库列表上下移动
	mUpdated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = mUpdated.(lsByTagModel)
	if m.repoCursor != 1 {
		t.Fatalf("仓库列表光标下移期望为 1, 实际: %d", m.repoCursor)
	}

	// 7. 回车选中仓库进入
	mUpdated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = mUpdated.(lsByTagModel)
	if cmd == nil || !m.quitting {
		t.Fatalf("在仓库上按 Enter 应该退出 TUI")
	}
	if m.chosenRepo == nil || m.chosenRepo.Name != "repo-core" {
		t.Fatalf("期望选中的仓库为 repo-core, 实际: %v", m.chosenRepo)
	}
}

func TestLsByTagTUIClearAndEnterSingle(t *testing.T) {
	pool := createTestRepoPool()
	// 初始选择两个标签使结果仅剩 1 个仓库 (repo-ui)
	m := initialLsByTagModel(nil, pool, []string{"client-bsi", "flutter"})
	if len(m.matchedRepos) != 1 {
		t.Fatalf("client-bsi + flutter 期望收敛至 1 个仓库, 实际: %d", len(m.matchedRepos))
	}

	// 焦点在标签池时，由于命中仅剩 1 个单仓，直接回车应自动直达该单仓
	mUpdated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = mUpdated.(lsByTagModel)
	if cmd == nil || !m.quitting {
		t.Fatalf("命中唯一单仓时按 Enter 应该退出 TUI")
	}
	if m.chosenRepo == nil || m.chosenRepo.Name != "repo-ui" {
		t.Fatalf("期望选中的仓库为 repo-ui, 实际: %v", m.chosenRepo)
	}

	// 测试清空按键 c
	m2 := initialLsByTagModel(nil, pool, []string{"client-bsi", "flutter"})
	mUpdated, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m2 = mUpdated.(lsByTagModel)
	if len(m2.activeTags) != 0 {
		t.Fatalf("按 c 后已选标签应被清空, 实际: %d", len(m2.activeTags))
	}
	if len(m2.matchedRepos) != 4 {
		t.Fatalf("按 c 清空后应重置为全部 4 个仓库, 实际: %d", len(m2.matchedRepos))
	}
}

func TestLsByTagTUIViewRendering(t *testing.T) {
	pool := createTestRepoPool()
	m := initialLsByTagModel(nil, pool, []string{"client-bsi"})
	m.width = 120
	m.height = 30

	view := m.View()
	if !strings.Contains(view, "igit 响应式标签漏斗检索 (lsbytag)") {
		t.Fatalf("View 应包含主标题")
	}
	if !strings.Contains(view, "client-bsi") {
		t.Fatalf("View 应包含已选标签 client-bsi")
	}
	if !strings.Contains(view, "repo-algo") {
		t.Fatalf("View 应包含命中仓库 repo-algo")
	}
	if !strings.Contains(view, "标签漏斗") || !strings.Contains(view, "命中仓库清单") {
		t.Fatalf("View 应包含双栏标题")
	}

	// 退出状态下 View 应该返回空串
	m.quitting = true
	if m.View() != "" {
		t.Fatalf("退出状态下 View 应返回空串")
	}
}
