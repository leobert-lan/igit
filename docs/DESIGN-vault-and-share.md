# 密钥保险库（Vault）与多端分享（Share）设计方案

## 1. 背景与目标

`igit` 现有凭据能力仅覆盖面向单个仓库或域名的 HTTPS Git 推拉 Token（`HostTokens` / `RepoTokens`），通过本机派生密钥静默加密落盘。随着引入“一键创建远端仓库并分享推送（`share`）”能力，工具需要托管具备建仓权限的高价值平台令牌（PAT / 私人令牌 / Basic Auth），并打通以下四类发布目标：

1. **GitHub**（公网托管平台）
2. **Gitee**（公网托管平台）
3. **Gitea**（Jetson 独立部署私有实例）
4. **AndroidGit**（手机端离线/局域网摆渡网关，兼容 `AndroidGit` 与 `GitSyncer` 元数据及 `syncer-meta` 特殊分支规约）

同时满足：
- **受保护的密钥使用方式**：默认开启主密码保护（解锁后按会话/超时有效），可在设置中验证主密码后关闭保护（转为本机静默自动解封）以换取便携操作；纯 Go 无 CGO，兼容 Windows / Jetson Linux ARM64 / macOS，本地与远程 SSH 体验一致。
- **REPL 与 GUI 双端一致**：核心逻辑全部下沉至 `internal/security`、`internal/provider`、`internal/service`，REPL 与内嵌 Web GUI 共享同一套状态、保险库会话、协议驱动与安全约束。

---

## 2. 受保护密钥保险库设计 (`internal/security`)

### 2.1 两层信封加密模型（KEK → DEK）

```text
[用户主密码 + 随机 Salt] --(PBKDF2-HMAC-SHA256, 600k)--> [KEK] --(AES-256-GCM)--> [WrappedDEK]
                                                                                         │
[本机特征密钥 (关闭保护时)] ---------------------------(AES-256-GCM)---------------------┘
                                                                                         ▼
                                                                                    [32B DEK]
                                                                                         │
                                                     ┌──────────────────┬────────────────┴─────────────────┐
                                                     ▼                  ▼                                  ▼
                                               GitHub PAT          Gitee Token                     AndroidGit 凭据
```

- **默认保护开启 (`mode: "protected"`)**：
  - DEK 由主密码派生的 KEK 封装落盘；DEK 仅在用户输入主密码解锁后驻留进程内存，支持自动锁定超时（默认 15 分钟无访问自动清零）与随时手动锁定。
  - 修改主密码仅重新封装 DEK，无需重加密已有密钥。
- **关闭保护 (`mode: "unprotected"`)**：
  - 需先验证当前主密码；通过后改用本机特征密钥封装同一把 DEK，落盘依然非明文，但启动时自动解封免输密码。
  - 补齐 macOS `IOPlatformUUID` 机器标识获取（同时兼容读取历史空机器标识密文）。
- **扩展性预留**：抽象极薄的 `Unlocker` 接口（当前实现 `PasswordUnlocker` 与 `MachineUnlocker`），未来如需本地生物识别解锁无需改动保险库底层结构。
- **密文格式与兼容**：保险库密文以 `v1:` 前缀标识；未带前缀的旧版 `HostTokens` / `RepoTokens` 保持原解码逻辑完全兼容。

---

## 3. 统一发布目标模型 (`internal/config` & `internal/provider`)

### 3.1 Provider Profile 数据模型

在 `config.json` 中引入 `vault` 保险库头与 `providers` 目标配置列表，支持同平台多账号/多自托管实例：

- `id` / `name`：唯一标识与展示名
- `type`：`github` | `gitee` | `gitea` | `androidgit`
- `zone`：`public_cloud` | `private` | `relay`（Trust Zone 隔离）
- `base_url`：平台根地址（支持自托管 Gitea 与动态变更的 AndroidGit 手机端点）
- `username` / `default_owner` / `default_remote_name` / `protocol`（`https` | `ssh`）
- `default_private`：默认 `true`（建仓默认私有）
- `encrypted_token`：保险库加密后的 PAT / 私人令牌 / Basic Auth 密码
- 扩展字段：
  - `auto_create_org`：Gitea 目标组织不存在时是否自动创建私有组织（默认 `true`）
  - `syncer_meta_enabled`：是否写入 `syncer-meta` 孤儿分支（AndroidGit 默认 `true`，其余默认 `false`）
  - `encrypted_meta_key`：可选自定义 `syncer-meta` 加密口令（留空兼容 GitSyncer 默认种子）
  - `mask_rules`：可选命名掩码规则（普通本地仓默认空）

### 3.2 四大驱动与 PAT 接入

| 驱动 | 凭据接入（PAT / 令牌） | 校验端点 | 建仓与推送特征 |
| :--- | :--- | :--- | :--- |
| `github` | 一键跳转预填 `repo` 权限创建页 / Fine-grained PAT 页 | `GET /user`（并解析 `X-OAuth-Scopes`） | 支持个人与组织建仓，`auto_init=false`，默认私有；支持 HTTPS/SSH remote |
| `gitee` | 一键跳转私人令牌创建页（`projects`, `user_info`） | `GET /api/v5/user` | 支持个人与组织建仓，`auto_init=false`，默认私有；支持 HTTPS/SSH remote |
| `gitea` | 一键跳转 `<base_url>/user/settings/applications` | `GET /api/v1/user` + `/api/v1/version` | 查仓 → 目标为组织时查/自动建私有组织 → 建仓（`auto_init=false`） |
| `androidgit` | Basic Auth 用户名与密码/Token + 动态地址 | `GET /ping` + `/api/v1/repos/metadata` | 无需 REST 建仓（首推自动 `init --bare`）；推前调 `/api/v1/repos/refs` 查重；注入 Preemptive Basic Auth + HTTP/1.1 稳定性参数 + `X-Git-*` 元数据 Header；按需纯 Plumbing 写入 `syncer-meta` |

### 3.3 AndroidGit & GitSyncer 协议兼容细节

1. **路径规约**：规范路径为 `{targetOrg}/{repoSlug}.git`；若填写多级 `namespace`，各段与仓库名用 `__` 双下划线拼接（按需应用 `mask_rules`）。
2. **HTTP Extra Headers**：推送时通过 `-c http.extraHeader=...` 注入 `X-Git-Namespace`、`X-Git-Group`、`X-Git-Target-Org`、`X-Git-Display-Name`、`X-Git-Description`（至少保证 `Group` / `Target-Org` 非空以触发手机端落盘 `[relay "metadata"]`）。
3. **传输与错误处理**：注入 `Authorization: Basic <base64>` 预先认证头、`http.version=HTTP/1.1`、`Expect:`、缓冲区与超时参数；在日志和错误输出中严格脱敏 Basic Auth 凭据；专门识别 `HTTP 507 Insufficient Storage`、401 鉴权失败与休眠断连。
4. **`syncer-meta` 孤儿分支**：纯 Git Plumbing（`hash-object -w` → `mktree` → `commit-tree`）在对象库生成仅含 `syncer.enc`（AES-256-GCM + Base64，`SHA256(passphrase)` 派生）的孤儿提交并定向推送 `+<hash>:refs/heads/syncer-meta`，全程不修改工作区、暂存区和业务分支。
5. **安全红线**：
   - `.git/config` 中的 remote URL **绝不写入明文密码/Token**；
   - 日常 `igit` 推送默认采用安全非强制推送，自动过滤 Gerrit 隐藏 refs；
   - **公网防误推警示**：仓库已关联私有 GitLab / Gitea / AndroidGit 远端时，若向 `public_cloud`（GitHub / Gitee）执行 `share`，给出显式警告确认。

---

## 4. 服务编排与双端交互

### 4.1 共享服务层 (`internal/service`)
- **保险库管理**：状态查询、初始化、解锁、锁定、改密、开关保护模式；遇到锁定时返回结构化 `VaultRequiredError`（GUI 映射为 HTTP `423 Locked` + `code: "vault_locked"` / `"vault_uninitialized"`）。
- **目标管理**：Profile 增删改查（永不向前端明文回传 Token）、连通性测试、AndroidGit 动态端点一键更新（可选同步更新关联仓库的 remote URL）。
- **分享编排**：`PrepareShare`（本地提交/分支/已有 remote 检查、远端查重、命名与元数据预填、公网防误推告警）→ `ExecuteShare`（建仓 → 绑定干净 remote → 安全推送 → 可选推 `syncer-meta` → 刷新状态并广播 SSE）。
- **日常 GitOps 联动**：`fetch` / `pull` / `push` 自动按远端主机匹配已配置 Profile，复用保险库凭据及 AndroidGit 专属 HTTP Header / 传输参数。

### 4.2 REPL 与 GUI 入口
- **REPL**：
  - `vault`：保险库初始化、状态、解锁、锁定、改密、保护开关（无回显密码输入，不写入历史）；
  - `provider`：平台目标交互管理（亦挂载在 `config` 交互中心）；
  - `share [github|gitee|gitea|android|<profile>]`：菜单向导与快捷直达并存。
- **GUI**：
  - 设置弹窗新增「平台与密钥」Tab：展示保险库状态与保护开关、四大目标卡片、PAT 一键引导链接、连通性测试与 AndroidGit 端点快速切换；
  - 单仓工作台新增「分享到...」弹窗，并与保险库解锁弹窗无缝联动。
