package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/leobert-lan/igit/internal/state"
)

type focusArea int

const (
	focusTags focusArea = iota
	focusRepos
)

type tagItem struct {
	name     string
	count    int
	selected bool
}

type lsByTagModel struct {
	ctx           *appCtx
	pool          []*state.Repo
	activeTags    map[string]bool
	matchedRepos  []*state.Repo
	candidateTags []tagItem

	focus      focusArea
	tagCursor  int
	tagOffset  int
	repoCursor int
	repoOffset int

	chosenRepo *state.Repo
	cancelled  bool
	quitting   bool

	width  int
	height int
}

func initialLsByTagModel(ctx *appCtx, pool []*state.Repo, initTags []string) lsByTagModel {
	activeMap := make(map[string]bool)
	for _, t := range initTags {
		t = strings.TrimSpace(t)
		if t != "" {
			activeMap[strings.ToLower(t)] = true
		}
	}

	m := lsByTagModel{
		ctx:        ctx,
		pool:       pool,
		activeTags: activeMap,
		focus:      focusTags,
		width:      100,
		height:     28,
	}
	m.recompute()
	return m
}

func (m *lsByTagModel) recompute() {
	var activeList []string
	for t := range m.activeTags {
		activeList = append(activeList, t)
	}
	sort.Strings(activeList)

	matched, facets := aggregateByTags(m.pool, activeList)
	m.matchedRepos = matched

	var items []tagItem
	// 1. 已选中的标签置顶展示
	for _, t := range activeList {
		items = append(items, tagItem{
			name:     t,
			count:    len(matched),
			selected: true,
		})
	}

	// 2. 伴生推荐标签紧随其后
	for _, f := range facets {
		items = append(items, tagItem{
			name:     f.Name,
			count:    f.Count,
			selected: false,
		})
	}

	m.candidateTags = items
}

func (m lsByTagModel) Init() tea.Cmd {
	return nil
}

func (m lsByTagModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			m.cancelled = true
			m.quitting = true
			return m, tea.Quit

		case "q", "Q":
			m.cancelled = true
			m.quitting = true
			return m, tea.Quit

		case "tab":
			if m.focus == focusTags {
				if len(m.matchedRepos) > 0 {
					m.focus = focusRepos
				}
			} else {
				m.focus = focusTags
			}
			return m, nil

		case "shift+tab":
			if m.focus == focusRepos {
				m.focus = focusTags
			} else if len(m.matchedRepos) > 0 {
				m.focus = focusRepos
			}
			return m, nil

		case "right", "l":
			if m.focus == focusTags && len(m.matchedRepos) > 0 {
				m.focus = focusRepos
			}
			return m, nil

		case "left", "h":
			if m.focus == focusRepos {
				m.focus = focusTags
			}
			return m, nil

		case "up", "k":
			if m.focus == focusTags {
				if m.tagCursor > 0 {
					m.tagCursor--
				} else if len(m.candidateTags) > 0 {
					m.tagCursor = len(m.candidateTags) - 1
				}
			} else {
				if m.repoCursor > 0 {
					m.repoCursor--
				} else if len(m.matchedRepos) > 0 {
					m.repoCursor = len(m.matchedRepos) - 1
				}
			}
			return m, nil

		case "down", "j":
			if m.focus == focusTags {
				if m.tagCursor < len(m.candidateTags)-1 {
					m.tagCursor++
				} else {
					m.tagCursor = 0
				}
			} else {
				if m.repoCursor < len(m.matchedRepos)-1 {
					m.repoCursor++
				} else {
					m.repoCursor = 0
				}
			}
			return m, nil

		case " ":
			if m.focus == focusTags && len(m.candidateTags) > 0 && m.tagCursor >= 0 && m.tagCursor < len(m.candidateTags) {
				tag := m.candidateTags[m.tagCursor]
				tagKey := strings.ToLower(tag.name)
				if m.activeTags[tagKey] {
					delete(m.activeTags, tagKey)
				} else {
					m.activeTags[tagKey] = true
				}
				m.recompute()
				if m.tagCursor >= len(m.candidateTags) {
					if len(m.candidateTags) > 0 {
						m.tagCursor = len(m.candidateTags) - 1
					} else {
						m.tagCursor = 0
					}
				}
				if m.repoCursor >= len(m.matchedRepos) {
					if len(m.matchedRepos) > 0 {
						m.repoCursor = len(m.matchedRepos) - 1
					} else {
						m.repoCursor = 0
					}
				}
			}
			return m, nil

		case "c", "C":
			if len(m.activeTags) > 0 {
				m.activeTags = make(map[string]bool)
				m.recompute()
				m.tagCursor = 0
				m.repoCursor = 0
			}
			return m, nil

		case "enter":
			if m.focus == focusRepos {
				if len(m.matchedRepos) > 0 && m.repoCursor >= 0 && m.repoCursor < len(m.matchedRepos) {
					m.chosenRepo = m.matchedRepos[m.repoCursor]
					m.quitting = true
					return m, tea.Quit
				}
			} else {
				// 焦点在标签池时，若交集仅剩唯一目标单仓，直接直达；若有多仓则切换焦点到仓库列表
				if len(m.matchedRepos) == 1 {
					m.chosenRepo = m.matchedRepos[0]
					m.quitting = true
					return m, tea.Quit
				}
				if len(m.matchedRepos) > 0 {
					m.focus = focusRepos
					m.repoCursor = 0
				}
			}
			return m, nil

		case "esc":
			if m.focus == focusRepos {
				m.focus = focusTags
			} else {
				m.cancelled = true
				m.quitting = true
				return m, tea.Quit
			}
			return m, nil
		}
	}

	return m, nil
}

func (m lsByTagModel) View() string {
	if m.quitting {
		return ""
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	subStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	cursorStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("208"))
	checkedStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	badgeStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("213"))
	tagStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("75"))
	countStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

	boxHeight := m.height - 8
	if boxHeight < 10 {
		boxHeight = 10
	} else if boxHeight > 22 {
		boxHeight = 22
	}
	visibleRows := boxHeight - 4
	if visibleRows < 3 {
		visibleRows = 3
	}

	// 1. 调整标签滚动偏移
	tagOffset := m.tagOffset
	if m.tagCursor < tagOffset {
		tagOffset = m.tagCursor
	} else if m.tagCursor >= tagOffset+visibleRows {
		tagOffset = m.tagCursor - visibleRows + 1
	}
	if tagOffset < 0 {
		tagOffset = 0
	}
	maxTagOffset := len(m.candidateTags) - visibleRows
	if maxTagOffset < 0 {
		maxTagOffset = 0
	}
	if tagOffset > maxTagOffset {
		tagOffset = maxTagOffset
	}

	// 2. 调整仓库列表滚动偏移
	repoOffset := m.repoOffset
	if m.repoCursor < repoOffset {
		repoOffset = m.repoCursor
	} else if m.repoCursor >= repoOffset+visibleRows {
		repoOffset = m.repoCursor - visibleRows + 1
	}
	if repoOffset < 0 {
		repoOffset = 0
	}
	maxRepoOffset := len(m.matchedRepos) - visibleRows
	if maxRepoOffset < 0 {
		maxRepoOffset = 0
	}
	if repoOffset > maxRepoOffset {
		repoOffset = maxRepoOffset
	}

	// 渲染标签池清单
	var leftLines []string
	if len(m.candidateTags) == 0 {
		leftLines = append(leftLines, subStyle.Render("  (当前可见仓库未标注标签)"))
	} else {
		end := tagOffset + visibleRows
		if end > len(m.candidateTags) {
			end = len(m.candidateTags)
		}
		for i := tagOffset; i < end; i++ {
			it := m.candidateTags[i]
			cursor := "  "
			if m.focus == focusTags && m.tagCursor == i {
				cursor = cursorStyle.Render("▸ ")
			}

			box := "[ ]"
			if it.selected {
				box = checkedStyle.Render("[✓]")
			}

			name := it.name
			if it.selected {
				name = checkedStyle.Render(it.name)
			} else if m.focus == focusTags && m.tagCursor == i {
				name = cursorStyle.Render(it.name)
			}

			cnt := countStyle.Render(fmt.Sprintf("(%d)", it.count))
			leftLines = append(leftLines, fmt.Sprintf("%s%s %s %s", cursor, box, name, cnt))
		}
	}
	for len(leftLines) < visibleRows {
		leftLines = append(leftLines, "")
	}

	// 渲染仓库清单
	var rightLines []string
	if len(m.matchedRepos) == 0 {
		rightLines = append(rightLines, subStyle.Render("  (无匹配仓库，请按 Space 取消或按 c 清空标签)"))
	} else {
		end := repoOffset + visibleRows
		if end > len(m.matchedRepos) {
			end = len(m.matchedRepos)
		}
		for i := repoOffset; i < end; i++ {
			r := m.matchedRepos[i]
			cursor := "  "
			if m.focus == focusRepos && m.repoCursor == i {
				cursor = cursorStyle.Render("▸ ")
			}

			idxStr := fmt.Sprintf("#%-2d ", i+1)
			nameStr := r.Name
			if m.focus == focusRepos && m.repoCursor == i {
				nameStr = cursorStyle.Render(r.Name)
			}

			grpStr := ""
			if r.Group != "" {
				grpStr = " " + badgeStyle.Render("("+r.Group+")")
			}

			tagBadgeStr := ""
			if len(r.Tags) > 0 {
				tagBadgeStr = " " + tagStyle.Render("["+strings.Join(r.Tags, ", ")+"]")
			}

			rightLines = append(rightLines, fmt.Sprintf("%s%s%s%s%s", cursor, idxStr, nameStr, grpStr, tagBadgeStr))
		}
	}
	for len(rightLines) < visibleRows {
		rightLines = append(rightLines, "")
	}

	// 宽度自适应与分栏盒装
	leftWidth := 34
	rightWidth := m.width - leftWidth - 6
	if rightWidth < 40 {
		rightWidth = 40
	} else if rightWidth > 90 {
		rightWidth = 90
	}

	tagActiveBorder := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("39")).
		Padding(0, 1)

	tagInactiveBorder := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Padding(0, 1)

	repoActiveBorder := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("39")).
		Padding(0, 1)

	repoInactiveBorder := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Padding(0, 1)

	var leftHeader, rightHeader string
	if m.focus == focusTags {
		posStr := ""
		if len(m.candidateTags) > 0 {
			posStr = fmt.Sprintf(" · %d/%d", m.tagCursor+1, len(m.candidateTags))
		}
		leftHeader = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39")).
			Render(fmt.Sprintf("🏷️  标签漏斗 (已选 %d%s) ●", len(m.activeTags), posStr))
	} else {
		leftHeader = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).
			Render(fmt.Sprintf("🏷️  标签漏斗 (已选 %d · 共 %d)", len(m.activeTags), len(m.candidateTags)))
	}

	if m.focus == focusRepos {
		posStr := ""
		if len(m.matchedRepos) > 0 {
			posStr = fmt.Sprintf(" · %d/%d", m.repoCursor+1, len(m.matchedRepos))
		}
		rightHeader = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39")).
			Render(fmt.Sprintf("📂 命中仓库清单 (收敛至 %d%s) ●", len(m.matchedRepos), posStr))
	} else {
		rightHeader = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).
			Render(fmt.Sprintf("📂 命中仓库清单 (收敛至 %d)", len(m.matchedRepos)))
	}

	leftBody := leftHeader + "\n\n" + strings.Join(leftLines, "\n")
	rightBody := rightHeader + "\n\n" + strings.Join(rightLines, "\n")

	var leftBox, rightBox string
	if m.focus == focusTags {
		leftBox = tagActiveBorder.Width(leftWidth).Height(boxHeight).Render(leftBody)
		rightBox = repoInactiveBorder.Width(rightWidth).Height(boxHeight).Render(rightBody)
	} else {
		leftBox = tagInactiveBorder.Width(leftWidth).Height(boxHeight).Render(leftBody)
		rightBox = repoActiveBorder.Width(rightWidth).Height(boxHeight).Render(rightBody)
	}

	var mainView string
	if m.width >= 80 {
		mainView = lipgloss.JoinHorizontal(lipgloss.Top, leftBox, " ", rightBox)
	} else {
		mainView = lipgloss.JoinVertical(lipgloss.Left, leftBox, "\n", rightBox)
	}

	// 顶部与底部状态
	titleStr := titleStyle.Render("🏷️  igit 响应式标签漏斗检索 (lsbytag)")
	var activeList []string
	for t := range m.activeTags {
		activeList = append(activeList, t)
	}
	sort.Strings(activeList)

	tagsSummary := "(全部仓库，未添加过滤标签)"
	if len(activeList) > 0 {
		tagsSummary = "[" + strings.Join(activeList, "] + [") + "]"
	}

	scopeName := "全景"
	if m.ctx != nil && m.ctx.res != nil {
		scopeName = scopeLabel(m.ctx.res)
	}
	subtitleStr := subStyle.Render(fmt.Sprintf("作用域: %s  |  已选标签: %s  |  命中: %d 个仓库", scopeName, tagsSummary, len(m.matchedRepos)))

	var helpStr string
	if m.focus == focusTags {
		helpStr = subStyle.Render("操作: [Tab/→] 切换至仓库清单  [↑/↓ / j/k] 移动光标  [Space] 勾选/反选标签  [c] 清空标签  [Enter] 直达/前往  [q/Esc] 退出")
	} else {
		helpStr = subStyle.Render("操作: [Tab/←] 切换回标签筛选  [↑/↓ / j/k] 选择仓库  [Enter] 直达进入该仓库  [Esc] 返回标签区  [q] 退出")
	}

	return fmt.Sprintf("\n%s\n%s\n\n%s\n\n%s\n", titleStr, subtitleStr, mainView, helpStr)
}

func runLsByTagTUI(ctx *appCtx, pool []*state.Repo, initTags []string) int {
	m := initialLsByTagModel(ctx, pool, initTags)
	p := tea.NewProgram(m)
	finalM, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动标签检索 TUI 失败 (%v)，回退至标准行输入模式。\n", err)
		return textLsByTag(ctx, args{pos: initTags}, pool, initTags)
	}

	res := finalM.(lsByTagModel)
	if res.cancelled || res.chosenRepo == nil {
		fmt.Println("已退出标签检索。")
		return 0
	}
	return enterRepo(ctx, res.chosenRepo)
}
