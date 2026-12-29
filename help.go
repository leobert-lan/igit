package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/util"
)

// ----------------------------------------------------------------
// 帮助系统：渐进式披露 (Progressive Disclosure)
// 1. 默认帮助 (概览看板，控制在 25 行一屏内，绝不滚屏)
// 2. 专题帮助 (help <topic> / help --<topic>)
// 3. 子命令帮助 (help <cmd> / <cmd> --help)
// 4. 会话上下文感知帮助 (REPL 动态按当前 Scope 裁减)
// ----------------------------------------------------------------

var helpOverviewText = `igit - 本地 git 仓库扫描与整理工具 (v` + strings.TrimPrefix(version, "v") + `)

用法:
  igit [选项]                  进入交互式作用域会话 (Tab 补全, exit 退出)
  igit <命令> [选项]            单次命令行执行并退出

核心命令 (按层次分组):
  导航 (Navigation)   cd <作用域> | ls | pwd
  浏览 (Explore)      list | tree | grep | stats
  整理 (Triage)       tag | group | status | note | set
  动作 (Actions)      open | tig | gui | export
  自管理 (GitOps)     ignore | remote | branches | fetch | pull | commit | push | share
  配置 (Config)       scan | config | vault | provider | dirs (hide/fold) | prune

通用选项:
  --home <dir>        指定数据目录 (默认 ~/.igit)
  --in=<作用域>        临时指定作用范围 (例: --in=group:工作)

更多帮助 (支持 igit help <topic> 或 help --<topic>):
  igit help scope     作用域语法与维度导航 (tag / group / file)
  igit help filter    list / tree 状态与过滤选项 (--dirty, --unpushed...)
  igit help tig       tig 智能开屏联动机制与设置
  igit help rules     目录级跳过与折叠规则 (hide / fold)
  igit help config    系统配置与扫描根设置
  igit help all       输出完整综合手册
  igit <命令> --help  查看具体子命令参数 (例: igit scan --help)`

const helpTopicScopeText = `[专题] 作用域语法与导航指南 (igit help scope)

作用域是 igit 对仓库集合的切片视角，所有数据命令均在当前作用域生效。

维度前缀:
  tag:<标签>            标签维度 (例: tag:待推送)
  group:<分组>          分组维度 (例: group:工作)
  file:<目录>           物理目录维度 (例: file:D:\repos)
  repo:<路径>           单个具体仓库

组合与层级:
  group:工作/tag:待推送  维度交集：工作分组里待推送的仓库
  group:工作/scan_git    钻取进入单个仓库（进入单仓后 tig / open / show 可用）
  * 注: ":" 与 "#" 均支持，系统输出统一使用 ":"

作用域导航 (会话内):
  cd <作用域>           进入指定作用域 (例: cd tag:待推送)
  cd ..                 上一层
  cd /                  回到全集根
  cd -                  回到上一个作用域
  cd .                  回到按当前物理目录推断的作用域
  ls                    查看当前作用域下的子项或仓库
  pwd                   显示当前所在作用域`

const helpTopicFilterText = `[专题] 仓库过滤与排序选项 (igit help filter)

适用于 list 与 tree 命令 (在命令行模式或会话内均生效):

状态过滤:
  --all                 查看全部 (默认只看"待处理"仓库)
  --dirty / --clean     有 / 无未提交改动的仓库
  --unpushed            有未推送至远端的提交
  --no-remote           尚未配置远程仓库
  --status=X            按生命周期状态 (new|active|done|archived)
  --ignored             已标记为忽略的记录
  --missing             磁盘上已找不到物理目录的记录

维度与搜索:
  --group=X             按分组名过滤
  --tag=X               按标签名过滤
  --query=X             路径或仓库名包含关键字 X

显示与排序:
  --sort=<字段>         排序字段 (path|commit|name|group|status|size)
  --desc                降序排列
  --limit=N             最多显示 N 条
  --width=N             表格输出宽度 (默认 120)

命令特有选项:
  list --short          压缩路径显示 (默认显示完整路径)
  list --json           输出为 JSON 格式
  tree --brief          只看目录骨架与数量，不逐个列仓库
  tree --depth=N        展开到第 N 层，超出折叠为一行摘要`

const helpTopicTigText = `[专题] tig 智能联动指南 (igit help tig)

智能开屏:
  igit tig [关键字]     按仓库状态自动选择最佳开屏视图:
    有未提交改动  →  status 视图 (即刻查看改动)
    领先远端      →  仅查看未推送提交的差异
    没配上游/新仓 →  refs 视图
    其它干净状态  →  main 主视图 (提交历史)

选项与覆盖:
  --view=X             强制停在某一视图 (auto|main|status|log|refs)
  --print              只打印要执行的命令行，不弹出窗口
  --repo=X             当仓库名与视图名冲突时安全指定仓库

操作与快捷键:
  站在集合作用域时:    后接关键字模糊匹配 (多命中时列出候选编号供选择)
  站在单仓作用域时:    直接敲 tig 打开

配置项:
  igit config set tig-exe=<路径>    tig 不在 PATH 时指定其完整路径
  igit config set term-cmd=<命令>   指定拉起终端，占位符 {dir} {cmd}`

const helpTopicRulesText = `[专题] 目录级过滤与折叠规则 (igit help rules)

用于排除无关目录或保持输出整洁的全局规则:

命令:
  hide <目录>           整个目录不再出现，扫描也整棵跳过 (当前仓库/目录下可用 '.')
  unhide <目录>         取消隐藏
  fold <目录>           整个目录收拢成一行，只显示数量不展开仓库 (当前仓库/目录下可用 '.')
  unfold <目录>         取消折叠
  dirs                  列出当前已配置的所有隐藏与折叠规则

选项:
  -y, --yes             跳过二次确认提示，直接执行

示例:
  igit hide .                      在当前仓库或目录下快速隐藏当前目标 (需二次确认)
  igit fold .                      在当前仓库或目录下快速折叠当前目标 (需二次确认)
  igit hide D:\repos\temp_build    彻底不看此目录，扫描也不进
  igit fold D:\repos\third_party   只保留一行摘要，不展开细节
  igit dirs                        查看当前生效的所有规则`

const helpTopicConfigText = `[专题] 系统配置与扫描根设置 (igit help config)

核心准则: 如非必要，不使用复杂命令参数，选项交互永远是第一优先级！

推荐用法:
  config                直接进入交互式配置管理中心 (推荐，零记忆成本)

交互功能:
  • 📂 扫描根目录管理     (交互式查看、添加、编号移除扫描根)
  • 📦 报告导出设置       (修改导出目录、切换导出后自动打开)
  • ⚡ 性能与扫描深度     (交互式修改并发数、深度、Fast/Deep 模式)
  • 🚫 排除目录过滤管理   (交互式增删跳过的目录名)
  • 🔍 智能探测推荐目录   (粗扫磁盘发现高频代码目录并交互勾选)
  • 📝 在外部编辑器中打开 (直接拉起默认编辑器修改 config.json)

脚本/无头参数兼容 (CI/CD 自动化):
  config show           非交互打印当前配置参数
  config add-root <dir> 添加扫描根目录
  config rm-root <dir>  移除扫描根目录
  config set k=v        命令行键值设置 (如 jobs=8 max-depth=10 export_dir=...)`

var commandHelps = map[string]string{
	"scan": `igit scan - 扫描配置的根目录并更新状态

用法:
  igit scan [选项]

说明:
  扫描配置的根目录，分析 git 状态并并入本地状态库。
  在已选定目录或单仓作用域下执行时，将自动进行原位窄化刷新。

常用选项:
  --root=<dir>   临时指定扫描根 (可重复指定多个)
  --all          强制全局扫描 (即使当前在局部作用域下)
  --fast         不调用 git，只读 .git 目录 (极快，但拿不到详细改动)
  --deep         命中仓库后仍继续往下钻 (扫描嵌套子仓库)
  --size         统计仓库占用体积 (较耗时)
  --jobs=N       并发协程数
  --max-depth=N  目录最大下钻深度`,

	"list": `igit list - 列出当前作用域下的仓库

用法:
  igit list [选项]

常用选项:
  --all          查看全部 (默认只看"待处理"仓库)
  --dirty        只看有未提交改动的
  --clean        只看干净无改动的
  --unpushed     只看有未推送提交的
  --no-remote    只看没配远端的
  --group=X      按分组名过滤
  --tag=X        按标签过滤
  --status=X     按状态过滤 (new|active|done|archived)
  --query=X      按路径或名字关键字过滤
  --sort=X       排序 (path|commit|name|group|status|size)  --desc
  --short        压缩路径显示
  --json         输出为 JSON 数据
  --limit=N      最多显示 N 条
  --width=N      表格宽度 (默认 120)`,

	"tree": `igit tree - 按磁盘目录树展开仓库，查看空间分布

用法:
  igit tree [选项]

常用选项:
  --brief        只看目录骨架与数量，不逐个列仓库
  --depth=N      展开到第 N 层，超出折叠为一行摘要
  --dirty        只看有未提交改动的分支
  --unpushed     只看有未推送提交的分支
  --group=X      按分组过滤
  --tag=X        按标签过滤
  --status=X     按状态过滤`,

	"export": `igit export - 导出数据资产与健康治理报告

用法:
  igit export                    启动交互式向导，多选导出内容并自动打开文件夹 (推荐，免记指令)
  igit export --format=md|outline|csv|json [-o <输出文件>]  单文件输出 (脚本/管道兼容)

报告分文件说明:
  00_orphans_todo.md   游离仓库待整理地图 (依物理父目录聚合，评估风险，指导去哪整理)
  01_global_summary.md 全局资产与健康统计总览 (健康大盘、Group/Tag 看板)
  02_global_tree.md    全局物理目录树与路径清单 (层级骨架与路径对照)
  03_scope_*.md        当前作用域专项深度报告 (根据 Group/Tag/Dir/Repo 动态生成)
  repos.csv            全量资产表格 (带 UTF-8 BOM，Excel 双击即看)
  repos.json           完整机器可读备份数据`,

	"group": `igit group - 管理仓库分组 (单仓至多归属一个分组)

用法:
  group                单仓下打开分组选择菜单；分组下打开成员管理菜单；全集下查看所有分组
  group <仓库名>       为指定仓库打开分组编号选择菜单
  group <组名>         将当前仓库加入该分组 (若已有其他组需二次确认)
  group new <名>       新建空分组
  group set <仓> [名]  设置仓库分组 (缺省名时自动弹出编号选项)
  group rm             分组作用域下选择移出仓库；或删除分组 'group rm <名>'
  group clear [仓]     清空仓库所属分组

选项:
  -y, --yes            覆盖已有分组时跳过确认直接执行`,

	"tag": `igit tag - 管理仓库标签

用法:
  tag list             列出所有标签及使用频次
  tag filter [标签]    进入响应式标签漏斗检索 (同 lsbytag)
  tag add <标签>       为当前仓库打上标签 (单仓作用域下)
  tag rm <标签>        移除当前仓库的指定标签`,

	"lsbytag": `igit lsbytag - 响应式多维标签漏斗检索与就地导航

用法:
  lsbytag [初始标签...] 进入响应式多维标签漏斗检索交互

交互操作 (TUI 模式):
  Tab / Shift+Tab      在 [标签池] 与 [命中仓库清单] 之间切换操作焦点
  ↑ / ↓ (或 j / k)     在当前活动面板内上下移动光标
  Space (空格键)       勾选 / 取消当前高亮的标签（即时重算伴生频次与收敛交集）
  c                    清空所有已选标签，重置回初始全量
  Enter                在仓库区选中直达进入该单仓；在标签区命中单仓时直接直达
  q / Esc              退出检索并保持当前作用域

行输入/管道兼容指令:
  <编号/标签名>        追加伴生标签，实时收缩交集
  -<标签名> / pop      移除已选标签，空间动态回弹
  clear                清空所有已选标签，重置回初始全量
  #<序号>              直达并进入该目标仓库作用域
  q / quit             退出检索并保持当前作用域`,

	"ls-by-tag": `igit lsbytag - 响应式多维标签漏斗检索与就地导航 (同 lsbytag)`,

	"grep": `igit grep - 仓库元数据跨字段检索并直达

用法:
  grep <表达式> [选项]

检索字段:
  默认全字段匹配: name, path, remote, branch, commit, author, note, group, tag
  字段限定:       remote:corp  branch:feat  note:支付  group:核心  tag:go
  状态谓词:       is:dirty  is:clean  is:unpushed  is:ungrouped  is:no-remote  is:dupe
  否定过滤:       -group:归档  -tag:tmp  -is:dirty
  正则匹配:       -E 或 /pattern/

选项:
  -a, --all       跨越当前作用域，检索全盘可见仓库
  -E, --regex     将所有查询词视为正则表达式
  -v, --invert    反向输出未命中的仓库
  --field=X       仅在指定字段内匹配自由词 (例: --field=remote,note)
  --plain         纯文本输出，不进入编号选择
  --json          以 JSON 格式输出命中结果`,

	"gui": `igit gui - 启动内嵌本地 Web 工作台

用法:
  igit gui [--port=N] [--no-open]   独立前台启动并打开浏览器 (Ctrl+C 停止)
  gui                               在 REPL 会话内后台启动并打开当前作用域
  gui status | gui stop             查看或关闭会话内后台 GUI 服务`,

	"ui": `igit ui - 启动内嵌本地 Web 工作台 (同 gui)`,

	"status": `igit status - 查看或修改仓库状态

用法:
  status               查看当前仓库或作用域状态
  status <新状态>      更新状态: new | active | done | archived`,

	"note": `igit note - 查看或记录仓库备注

用法:
  note                 查看当前备注
  note <内容>          写入/更新备注`,

	"set": `igit set - 批量或针对性修改仓库属性

用法:
  igit set <关键字> [--group=X] [--status=X] [--tag=X] [--note=X] [--ignore]`,

	"dupes": `igit dupes - 查找全盘重复克隆的副本

用法:
  igit dupes           分析全盘仓库，找出同源或重复命名的克隆副本`,

	"stats": `igit stats - 统计概览或仓库画像

用法:
  igit stats           集合作用域下看总体统计；单仓下查看详细画像画像`,

	"open": `igit open - 在资源管理器中打开仓库目录

用法:
  igit open [关键字]   单仓下直接打开，集合下指定关键字打开`,

	"tig": helpTopicTigText,

	"rm": `igit rm - 从状态清单中删除记录

用法:
  igit rm <关键字>     从 igit 状态中移除记录 (不删除磁盘真实文件)`,

	"prune": `igit prune - 清理无效记录

用法:
  igit prune           扫描清理磁盘上物理文件已不存在且未被忽略的残留记录`,

	"dirs":   helpTopicRulesText,
	"hide":   helpTopicRulesText,
	"unhide": helpTopicRulesText,
	"fold":   helpTopicRulesText,
	"unfold": helpTopicRulesText,
	"config": helpTopicConfigText,

	"ignore": `igit ignore - 简易 .gitignore 创建与规则追加 (支持 Tab 补全)

用法:
  ignore               查看当前仓库 .gitignore 有效规则
  ignore add <模式...>  追加规则到 .gitignore (文件不存在时自动新建，支持 Tab 补全)
  ignore untracked     查看当前工作区未被跟踪的目录与文件`,

	"remote": `igit remote - 交互式远端管理与平台令牌配置 (AES-256-GCM 加密存储)

用法:
  remote                          拉起交互式远端管理面板 (数字菜单引导，推荐)
  remote token [远端名] [Token]   配置远端访问令牌 (缺省参数时交互引导，AES 加密保护)
  remote host-token [域名] [Token]配置平台全局默认 Token (如 github.com，缺省交互引导)
  remote user [远端名] [用户名]  绑定远端用户名 (缺省参数时交互引导)
  remote add [远端名] [URL]       添加新远端源 (缺省参数时交互引导)
  remote rm [远端名]             删除远端配置 (缺省参数时交互列表选择并确认)
  (注: 推荐直接输入 remote 进入交互面板统一管理)`,

	"fetch": `igit fetch - 远端更新抓取与拓扑诊断 (单远端直通，多远端全量抓取)

用法:
  fetch [远端名]       拉取最新 refs 并刷新 ahead/behind 拓扑状态 (多远端默认全量抓取)`,

	"pull": `igit pull - 仅快进安全同步 (多远端单选，分叉/Merge 提前拦截拒绝)

用法:
  pull [远端名]        仅在工作区干净且无分叉时执行快进同步 (多远端交互单选，若分叉提前拦截)`,

	"commit": `igit commit - 全量暂存并提交改动 (add -A & commit)

用法:
  commit [提交说明]    将工作区所有改动一次性打包提交 (不传说明时提示输入)`,

	"push": `igit push - 推送到远端跟踪分支 (多远端 Bubble Tea 光标复选，自动注入 Token)

用法:
  push [远端名]        推送到远端 (多远端可光标复选同时推送多个远端，自动适配已存 Token)`,

	"branches": `igit branches - 查看本地/远端分支并安全切换 (需 2 次确认)

用法:
  branches                    展示本地分支(*标出当前)及按远端分组的远端分支，并进入交互式 checkout 选择
  branches list               仅查看分支清单与追溯状态 (不进入切换菜单)
  branches checkout <分支名>  切换到指定本地或远端分支 (别名: co，需 2 次确认)

说明:
  • 当前所处本地分支以 * 标出
  • 远端分支按远端名分组展示，若本地不存在对应追溯分支会醒目标注提醒
  • 检出无本地追溯分支的远端分支时，自动提醒并创建本地追溯分支 (--track)
  • 所有 checkout 操作均强制执行 2 次确认，防止误切换`,

	"branch": `igit branches - 查看本地/远端分支并安全切换 (branches 的别名，详见 igit help branches)`,

	"vault": `igit vault - 管理受保护密钥保险库（默认开启主密码保护，可设置关闭）

用法:
  vault                     进入交互式保险库控制中心 (推荐)
  vault status              查看保护模式与解锁状态
  vault init [--unprotected] 初始化保险库 (默认开启主密码保护)
  vault unlock | lock       解锁或立即锁定保险库
  vault passwd              修改主密码 (不重加密已有平台密钥)
  vault protect on|off      开启或关闭主密码保护模式
  vault autolock <分钟>     设置无操作自动锁定时间 (0 表示会话内不超时)`,

	"provider": `igit provider - 管理 GitHub / Gitee / Gitea / AndroidGit 平台目标与 PAT 密钥

用法:
  provider                  进入交互式平台目标管理中心 (亦可在 config 中心进入)
  provider list             列出所有已配置发布目标
  provider add [平台]       交互式添加/编辑目标 (github | gitee | gitea | android)
  provider test <目标>      测试目标连通性与 Token 权限
  provider guide <平台>     输出 PAT 令牌创建页面与权限建议
  provider endpoint <id> <url> [--sync-remotes]
                            更新 AndroidGit 手机动态地址，可选批量迁移关联仓库远端
  provider rm <id>          删除平台目标`,

	"share": `igit share - 将本地仓库一键分享到 GitHub / Gitee / Gitea / AndroidGit

用法:
  share                     交互式选择目标并执行建仓、绑远端与安全推送
  share [on] github         分享到 GitHub (默认私有，自动防私密仓误推公网)
  share [on] gitee          分享到 Gitee (默认私有，自动防私密仓误推公网)
  share [on] gitea          分享到自托管 Gitea (支持反代子路径与自动创建私有组织)
  share [on] android        分享到手机 AndroidGit 摆渡机 (注入 X-Git-* 元数据与 syncer-meta 孤儿分支)

常用非交互选项:
  --owner=X  --name=X  --desc=X  --private/--public  --remote=X  --protocol=https|ssh
  --push=current|all|none  --tags  --attach  --overwrite-remote
  --namespace=X  --group=X  --target-org=X  --syncer-meta/--no-syncer-meta  -y`,
}

var helpTopics = map[string]string{
	"scope":  helpTopicScopeText,
	"filter": helpTopicFilterText,
	"tig":    helpTopicTigText,
	"rules":  helpTopicRulesText,
	"config": helpTopicConfigText,
}

// fullHelpText 拼接生成的完整综合手册 (对应 help all)
func fullHelpText() string {
	var sb strings.Builder
	sb.WriteString(helpOverviewText)
	sb.WriteString("\n\n" + strings.Repeat("=", 70) + "\n\n")
	sb.WriteString(helpTopicScopeText)
	sb.WriteString("\n\n" + strings.Repeat("=", 70) + "\n\n")
	sb.WriteString(helpTopicFilterText)
	sb.WriteString("\n\n" + strings.Repeat("=", 70) + "\n\n")
	sb.WriteString(helpTopicTigText)
	sb.WriteString("\n\n" + strings.Repeat("=", 70) + "\n\n")
	sb.WriteString(helpTopicRulesText)
	sb.WriteString("\n\n" + strings.Repeat("=", 70) + "\n\n")
	sb.WriteString(helpTopicConfigText)
	return sb.String()
}

// usageText 保留兼容全局变量
var usageText = helpOverviewText

// normalizeHelpTopic 标准化用户输入的专题名 (去掉开头的 - 或 --，支持短别名)
func normalizeHelpTopic(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimLeft(s, "-")
	switch s {
	case "s", "scope", "scopes":
		return "scope"
	case "f", "filter", "filters":
		return "filter"
	case "t", "tig":
		return "tig"
	case "r", "rule", "rules":
		return "rules"
	case "c", "cfg", "config", "configs":
		return "config"
	case "a", "all":
		return "all"
	default:
		return s
	}
}

// helpTopicNames 给 Tab 补全使用的候选主题名
func helpTopicNames() []string {
	names := []string{"scope", "filter", "tig", "rules", "config", "all"}
	for cmd := range commandHelps {
		names = append(names, cmd)
	}
	sort.Strings(names)
	return names
}

// printCommandHelp 输出单个子命令的帮助
func printCommandHelp(cmd string) int {
	clean := strings.ToLower(strings.TrimSpace(cmd))
	clean = strings.TrimLeft(clean, "-")
	if h, ok := commandHelps[clean]; ok {
		fmt.Println(h)
		return 0
	}
	fmt.Fprintf(os.Stderr, "未找到命令 %s 的专属帮助，请查看常用命令概览:\n\n", cmd)
	fmt.Println(helpOverviewText)
	return 1
}

// printHelp 命令行入口帮助分发: igit --help [topic] 或 igit help [topic]
func printHelp(args []string) {
	if len(args) == 0 {
		fmt.Println(helpOverviewText)
		return
	}

	topic := normalizeHelpTopic(args[0])
	if topic == "" || topic == "help" {
		fmt.Println(helpOverviewText)
		return
	}
	if topic == "all" {
		fmt.Println(fullHelpText())
		return
	}
	if text, ok := helpTopics[topic]; ok {
		fmt.Println(text)
		return
	}
	if text, ok := commandHelps[topic]; ok {
		fmt.Println(text)
		return
	}

	fmt.Fprintf(os.Stderr, "未知帮助主题或命令: %s\n\n", args[0])
	fmt.Println("可用专题: scope | filter | tig | rules | config | all")
	fmt.Println("输入 igit --help 查看概览，或 igit help <topic> 查看对应栏目。")
}

// cmdHelp 会话 (REPL) 内的帮助处理
func cmdHelp(ctx *appCtx, args []string) {
	// 敲了具体参数，如 help scope, help --filter, help scan 等
	if len(args) > 0 {
		printHelp(args)
		return
	}

	// 未提供参数时，提供上下文感知的紧凑型帮助 (<= 20 行，保证一屏容纳)
	if ctx != nil && ctx.res != nil {
		fmt.Printf("当前作用域: %s · %d 个仓库\n\n", scopeLabel(ctx.res), ctx.res.Totals.Repos)
		fmt.Println("  当前可用命令:")
		for _, act := range availableActions(ctx.res) {
			fmt.Printf("    %s%s\n", util.PadRightDisplay(act.cmd, 16), act.desc)
		}
		fmt.Println()
		fmt.Println("  作用域导航:")
		fmt.Printf("    %scd <作用域> (例: cd tag:待推送, cd ..)\n", util.PadRightDisplay("走进去/切换", 16))
		fmt.Printf("    %sls (查看当前作用域下的子项或仓库)\n", util.PadRightDisplay("列出子项", 16))
		fmt.Printf("    %spwd (显示当前位置)\n", util.PadRightDisplay("当前位置", 16))
		fmt.Println()
		fmt.Println("  提示:")
		fmt.Println("    敲 help <topic> 查看专题 (scope | filter | tig | rules | config)")
		fmt.Println("    敲 help all 查看完整综合手册，敲 exit 退出")
		return
	}

	fmt.Println(helpOverviewText)
}
