# 元数据 Grep 与内嵌 Web GUI 设计规范 (Living Spec)

> **定位**：永驻设计规范
> **核心理念**：REPL 负责已知意图下的低延迟流转，Web GUI 负责高信息密度鸟瞰、Group 拖拽归类与进仓深度观察。两者共用同一套 Go 服务层与 `~/.igit/state.json`。

---

## 1. 界面与交互铁律

1. **外层管归属，内层管刻画**
   - **Group（互斥归属 $N:1$）**：在外层集合视图操作，支持「列表/目录树 → 左侧 Group 容器」与「Group 看板列间」双视角拖拽（单选与多选批量拖）。`未分组 → 进组` 即时生效并带 Undo；`Group A → Group B` 弹轻量确认并带 Undo。
   - **Tag（语义特征 $N:M$）**：严格**进入单仓后**操作（增/删/新建）；外层仅作徽章展示与多维伴生漏斗筛选。
2. **智能首屏与连续巡检**
   - 进入单仓默认采用整页视图，顶部提供来时路返回与 `← 上一个 / 下一个 →`（`[` / `]`，`Esc` 返回）。
   - 工作区脏时首屏落「改动」，干净时首屏落「文件」（优先预览 `README`）。
3. **文案克制原则**
   - 界面文案简短有效，靠布局与视觉层级自解释。
   - 禁止在界面上堆叠使用说明书、脏提示词或括号补充说明。

---

## 2. 元数据 `grep` 规范（REPL 与 GUI 共用）

### 2.1 检索字段

`internal/search` 统一覆盖：`name`、`path`、`remote`、`branch`、`commit`、`author`、`note`、`group`、`tag`。

### 2.2 查询语法

- **自由词**：空格分隔，默认 `AND`，大小写不敏感，支持引号短语。
- **字段限定**：`name:` / `path:` / `remote:` / `branch:` / `commit:` / `author:` / `note:` / `group:` / `tag:`。
- **状态谓词**：`is:dirty`、`is:clean`、`is:unpushed`、`is:ungrouped`、`is:no-remote`、`is:missing`、`is:dupe`。
- **否定过滤**：任意词或限定词前加 `-`（如 `-group:归档`、`-is:dirty`）。
- **正则匹配**：`-E` / `--regex`（或 GUI `.*` 开关），或任意词写成 `/pattern/`。

### 2.3 REPL 行为

- 默认在当前 Scope 内检索；`--all` / `-a` 跨出 Scope 搜全盘可见仓库（遵循 `hide` 规则）。
- 每条命中输出具体命中的字段与片段证据。
- 交互终端默认展示带编号清单：输入编号直接 `cd` 进仓；输入 `g` 启动/复用内嵌 GUI 并打开本次检索结果；回车/`q` 退出。
- 管道、非交互或传 `--plain` / `--json` 时纯输出不阻塞。

---

## 3. 架构分层与安全边界

- `internal/search`：跨字段元数据检索引擎与命中高亮区间计算。
- `internal/service`：共享业务服务层（线程安全 State/Config 读写、外部变更检测、Group/Tag/Note/Hide/Fold 治理、Undo 快照、Dupes 计算、异步 Scan 任务与完整非交互 GitOps 执行，含远端重命名时加密 Token 同步迁移）。
- `internal/gitinfo`：单仓内情与操作引擎（冲突/暂存/未暂存/未跟踪四分区改动、单文件与提交级 Diff、多分支 `--topo-order --parents` 提交树、文件级暂存/取消暂存/丢弃/Amend 提交、`.gitignore` 与 `.git/info/exclude` 读写及 `check-ignore` 诊断、分支增删改与 Merge/Cherry-pick、进行中状态机探测与轻量冲突闭环、Stash 与 Tag 管理、安全只读文件树懒加载与富内容预览分类/编码解码）。
- `internal/gui`：仅监听 `127.0.0.1` 的内嵌 HTTP + SSE 服务（一次性会话 Token 换 `HttpOnly; SameSite=Strict` Cookie + 本机 `Origin/Host` 校验），通过 `//go:embed` 内嵌零 Node 依赖的原生 ES Modules 前端（支持 SVG 泳道提交树、Unified/Side-by-Side Diff 与行内高亮、树形变更与精细提交、完整 Ignore 管理、冲突解决状态条，以及文件预览 V1：GFM Markdown 含仓内相对图片与链接跳转、零依赖代码高亮、JSON 树/CSV 表格、GB18030/UTF-16 编码识别、白名单受控媒体流图片/SVG 沙箱/PDF/音视频与兜底本地定位；V2 规划补齐图片视觉 Diff 与历史提交文件快照）。
- **双端共生**：
  - `igit gui`：前台运行本地服务并打开浏览器，`Ctrl+C` 退出。
  - REPL 内 `gui`（或 `grep` 中按 `g`）：后台协程启动本地服务并打开对应页面，**不阻塞 REPL**，两端共享内存状态与互斥锁，支持 `gui stop` / `gui status`。

---

## 4. 演进构想（待探索）：SSH 隧道与多机工作台

> **记录时间**：2026-12-21  
> **来源**：通过 `ssh -L 18080:127.0.0.1:18080 <host> 'igit gui --port=18080 --no-open'` 在 Mac 上安全访问 远端 ARM64 Linux 主机 的 `igit gui` 衍生出的方向。

- **零暴露远程接入模式**：远端设备上的 `igit gui`（及 TensorBoard 等本地 Web 工具）继续严格绑定 `127.0.0.1`，不开放局域网/公网端口，不额外引入 Nginx / HTTPS 证书 / 登录系统；全链路直接复用 SSH 加密与公钥鉴权，本地退出即自动回收远端进程与隧道。
- **轻量第一步（单机一键穿透）**：增加 `igit gui --ssh <alias|user@host>`，本地自动分配空闲端口、拉起 `ssh -L` 隧道、捕获远端输出的带 Token 入口链接并自动在本机浏览器打开，做到与打开本机 GUI 一样无感。
- **进阶形态（多机统一工作台）**：本地 `igit` GUI 作为总控台，管理配置好的多台主机（如本机 Mac / Windows / 远端主机 / 远端 Linux），按需通过 SSH 隧道拉起并代理各主机的 `igit` API，在同一个工作台内切换多机仓库空间，且远端无需常驻守护进程。
