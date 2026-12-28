package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/gui"
	"github.com/leobert-lan/igit/internal/pick"
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"

	"github.com/chzyer/readline"
)

// readSecretLine 无回显读取密码/Token，绝不写入 REPL 历史；在管道/测试模式下自动回退标准读取。
func readSecretLine(ctx *appCtx, msg string) (string, bool) {
	if ctx != nil && ctx.pipeScanner != nil {
		fmt.Print(msg)
		if !ctx.pipeScanner.Scan() {
			return "", false
		}
		return strings.TrimSpace(ctx.pipeScanner.Text()), true
	}
	if ctx != nil && ctx.rl != nil {
		b, err := ctx.rl.ReadPassword(msg)
		if err != nil {
			return "", false
		}
		return strings.TrimSpace(string(b)), true
	}
	if isTerminal(os.Stdin) {
		b, err := readline.Password(msg)
		if err != nil {
			return "", false
		}
		return strings.TrimSpace(string(b)), true
	}
	return readPromptLine(ctx, msg)
}

func formatVaultStatusLine(st security.VaultStatus) string {
	if !st.Initialized {
		return "未初始化（默认开启主密码保护）"
	}
	if !st.Protected {
		return "已关闭保护（本机静默免密模式）"
	}
	if st.Unlocked {
		if st.AutoLockMinutes > 0 && st.RemainingSeconds > 0 {
			return fmt.Sprintf("主密码保护 · 已解锁（约 %d 分 %d 秒后自动锁定）", st.RemainingSeconds/60, st.RemainingSeconds%60)
		}
		return "主密码保护 · 已解锁（本次会话有效）"
	}
	return fmt.Sprintf("主密码保护 · 已锁定（自动锁定超时: %d 分钟）", st.AutoLockMinutes)
}

func formatZoneBadge(z config.TrustZone) string {
	switch z {
	case config.ZonePublicCloud:
		return "[公网]"
	case config.ZoneRelay:
		return "[摆渡]"
	default:
		return "[私有]"
	}
}

// ensureVaultReadyInteractive 当遇到 VaultRequiredError 时在交互终端内原位引导初始化或解锁。
func ensureVaultReadyInteractive(ctx *appCtx, err error) bool {
	var vErr *service.VaultRequiredError
	if !errors.As(err, &vErr) {
		return false
	}
	svc := ctx.service()
	if vErr.Code == "vault_uninitialized" {
		fmt.Println("\n🔐 密钥保险库尚未初始化（默认开启主密码保护，可随时在设置中关闭）。")
		items := []pick.MenuItem{
			{Key: "1", Label: "🛡️ 设置主密码并开启保护 (默认推荐)", Detail: "使用密钥前需密码授权"},
			{Key: "2", Label: "⚡ 关闭保护（本机免密模式）", Detail: "使用本机绑定密钥自动解封，无需输密码"},
			{Key: "0", Label: "[取消]"},
		}
		chosen, cancelled := selectMenu(ctx, "请选择密钥保护方式:", "请选择 (1-2 / 0 取消): ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			return false
		}
		if chosen.Key == "2" {
			if _, ierr := svc.InitVault(false, "", security.DefaultAutoLockMinutes); ierr != nil {
				fmt.Fprintf(os.Stderr, "初始化保险库失败: %v\n", ierr)
				return false
			}
			fmt.Println("✅ 已初始化保险库（关闭保护模式，可随时执行 vault protect on 开启主密码保护）。")
			return true
		}
		return interactiveInitProtectedVault(ctx)
	}

	// vault_locked
	for attempt := 1; attempt <= 3; attempt++ {
		pw, ok := readSecretLine(ctx, fmt.Sprintf("🔐 请输入保险库主密码解锁 (第 %d/3 次，留空取消): ", attempt))
		if !ok || pw == "" {
			fmt.Println("已取消解锁。")
			return false
		}
		st, uerr := svc.UnlockVault(pw)
		if uerr == nil {
			fmt.Printf("🔓 保险库已解锁：%s\n", formatVaultStatusLine(st))
			return true
		}
		fmt.Fprintf(os.Stderr, "❌ 解锁失败: %v\n", uerr)
	}
	return false
}

func interactiveInitProtectedVault(ctx *appCtx) bool {
	pw1, ok := readSecretLine(ctx, "请设置保险库主密码 (至少 4 位，输入不回显): ")
	if !ok || pw1 == "" {
		fmt.Println("已取消。")
		return false
	}
	pw2, ok := readSecretLine(ctx, "请再次确认主密码: ")
	if !ok || pw1 != pw2 {
		fmt.Fprintln(os.Stderr, "❌ 两次输入的主密码不一致。")
		return false
	}
	st, err := ctx.service().InitVault(true, pw1, security.DefaultAutoLockMinutes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
		return false
	}
	fmt.Printf("✅ 密钥保险库已初始化并解锁：%s\n", formatVaultStatusLine(st))
	return true
}

// ---------------------------------------------------------------- vault

func cmdVault(ctx *appCtx, a args) int {
	svc := ctx.service()
	interactive := isInteractiveMode(ctx, a)

	if len(a.pos) == 0 {
		if interactive {
			return vaultInteractive(ctx)
		}
		fmt.Printf("密钥保险库状态: %s\n", formatVaultStatusLine(svc.GetVaultStatus()))
		return 0
	}

	sub := strings.ToLower(a.pos[0])
	switch sub {
	case "status", "show":
		st := svc.GetVaultStatus()
		fmt.Printf("密钥保险库状态: %s\n", formatVaultStatusLine(st))
		return 0

	case "init":
		unprotected := a.has("unprotected", "no_protect")
		autoLock := a.int(security.DefaultAutoLockMinutes, "auto_lock", "autolock")
		if unprotected {
			st, err := svc.InitVault(false, "", autoLock)
			if err != nil {
				fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
				return 1
			}
			fmt.Printf("✅ 保险库已初始化: %s\n", formatVaultStatusLine(st))
			return 0
		}
		pw := a.str("", "password")
		if pw == "" {
			if !interactiveInitProtectedVault(ctx) {
				return 1
			}
			return 0
		}
		st, err := svc.InitVault(true, pw, autoLock)
		if err != nil {
			fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
			return 1
		}
		fmt.Printf("✅ 保险库已初始化: %s\n", formatVaultStatusLine(st))
		return 0

	case "unlock":
		pw := a.str("", "password")
		if pw == "" {
			var ok bool
			pw, ok = readSecretLine(ctx, "🔐 请输入保险库主密码: ")
			if !ok || pw == "" {
				fmt.Println("已取消。")
				return 0
			}
		}
		st, err := svc.UnlockVault(pw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "解锁失败: %v\n", err)
			return 1
		}
		fmt.Printf("🔓 已解锁: %s\n", formatVaultStatusLine(st))
		return 0

	case "lock":
		st := svc.LockVault()
		fmt.Printf("🔒 已锁定保险库: %s\n", formatVaultStatusLine(st))
		return 0

	case "passwd", "password":
		oldPw, ok := readSecretLine(ctx, "请输入当前主密码: ")
		if !ok || oldPw == "" {
			fmt.Println("已取消。")
			return 0
		}
		newPw1, ok := readSecretLine(ctx, "请输入新主密码 (至少 4 位): ")
		if !ok || newPw1 == "" {
			fmt.Println("已取消。")
			return 0
		}
		newPw2, ok := readSecretLine(ctx, "请再次确认新主密码: ")
		if !ok || newPw1 != newPw2 {
			fmt.Fprintln(os.Stderr, "❌ 两次输入的新主密码不一致。")
			return 1
		}
		if err := svc.ChangeVaultPassword(oldPw, newPw1); err != nil {
			fmt.Fprintf(os.Stderr, "修改主密码失败: %v\n", err)
			return 1
		}
		fmt.Println("✅ 主密码已更新（已有加密平台密钥保持有效）。")
		return 0

	case "protect":
		if len(a.pos) < 2 {
			fmt.Println("用法: vault protect on|off")
			return 2
		}
		mode := strings.ToLower(a.pos[1])
		switch mode {
		case "on", "enable", "true", "1":
			pw := a.str("", "password")
			if pw == "" {
				p1, ok := readSecretLine(ctx, "请设置主密码 (至少 4 位): ")
				if !ok || p1 == "" {
					fmt.Println("已取消。")
					return 0
				}
				p2, ok := readSecretLine(ctx, "请再次确认主密码: ")
				if !ok || p1 != p2 {
					fmt.Fprintln(os.Stderr, "❌ 两次输入的主密码不一致。")
					return 1
				}
				pw = p1
			}
			st, err := svc.SetVaultProtection(true, pw, security.DefaultAutoLockMinutes)
			if err != nil {
				fmt.Fprintf(os.Stderr, "开启保护失败: %v\n", err)
				return 1
			}
			fmt.Printf("🛡️ 已开启主密码保护: %s\n", formatVaultStatusLine(st))
			return 0
		case "off", "disable", "false", "0":
			pw := a.str("", "password")
			if pw == "" && svc.GetVaultStatus().Initialized && svc.GetVaultStatus().Protected {
				var ok bool
				pw, ok = readSecretLine(ctx, "关闭保护需验证当前主密码: ")
				if !ok || pw == "" {
					fmt.Println("已取消。")
					return 0
				}
			}
			st, err := svc.SetVaultProtection(false, pw, security.DefaultAutoLockMinutes)
			if err != nil {
				fmt.Fprintf(os.Stderr, "关闭保护失败: %v\n", err)
				return 1
			}
			fmt.Printf("⚡ 已关闭主密码保护（转为本机自动解封模式）: %s\n", formatVaultStatusLine(st))
			return 0
		default:
			fmt.Println("用法: vault protect on|off")
			return 2
		}

	case "autolock", "auto-lock":
		if len(a.pos) < 2 {
			fmt.Println("用法: vault autolock <分钟数>  (0 表示会话内不自动锁定)")
			return 2
		}
		mins, err := strconv.Atoi(a.pos[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "请输入有效整数分钟数。")
			return 2
		}
		st, err := svc.SetVaultAutoLock(mins)
		if err != nil {
			fmt.Fprintf(os.Stderr, "设置失败: %v\n", err)
			return 1
		}
		fmt.Printf("✅ 已更新自动锁定时间: %s\n", formatVaultStatusLine(st))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "未知 vault 子命令: %s（可用: status, init, unlock, lock, passwd, protect, autolock）\n", sub)
		return 2
	}
}

func vaultInteractive(ctx *appCtx) int {
	svc := ctx.service()
	for {
		st := svc.GetVaultStatus()
		fmt.Println()
		fmt.Println("╔═══════════════════════════════════════════════════════════════════╗")
		fmt.Println("║                     🔐 密钥保险库控制中心                         ║")
		fmt.Println("╚═══════════════════════════════════════════════════════════════════╝")
		fmt.Printf("当前状态: %s\n", formatVaultStatusLine(st))

		var items []pick.MenuItem
		if !st.Initialized {
			items = []pick.MenuItem{
				{Key: "1", Label: "🛡️ 初始化保险库（开启主密码保护 · 推荐）"},
				{Key: "2", Label: "⚡ 初始化保险库（关闭保护 · 本机免密模式）"},
				{Key: "0", Label: "[返回]"},
			}
			chosen, cancelled := selectMenu(ctx, "\n操作选项:", "请选择 (0-2): ", items)
			if cancelled || chosen == nil || chosen.Key == "0" {
				return 0
			}
			if chosen.Key == "1" {
				interactiveInitProtectedVault(ctx)
			} else if chosen.Key == "2" {
				cmdVault(ctx, args{pos: []string{"init"}, kv: map[string]string{"unprotected": "true"}})
			}
			continue
		}

		if st.Protected {
			if st.Unlocked {
				items = append(items, pick.MenuItem{Key: "1", Label: "🔒 立即锁定保险库", Detail: "清零内存密钥"})
			} else {
				items = append(items, pick.MenuItem{Key: "1", Label: "🔓 输入主密码解锁", Detail: "解锁后可使用受保护密钥"})
			}
			items = append(items,
				pick.MenuItem{Key: "2", Label: "🔑 修改主密码", Detail: "仅重封装主密钥，已有平台令牌不受影响"},
				pick.MenuItem{Key: "3", Label: "⚡ 关闭保护模式（转为免密便捷使用）", Detail: "需验证当前主密码"},
				pick.MenuItem{Key: "4", Label: "⏱️ 修改自动锁定时间", Detail: fmt.Sprintf("当前 %d 分钟，0 表示会话内不超时", st.AutoLockMinutes)},
				pick.MenuItem{Key: "0", Label: "[返回]"},
			)
		} else {
			items = append(items,
				pick.MenuItem{Key: "3", Label: "🛡️ 开启主密码保护模式", Detail: "设置主密码，使用密钥前需授权解锁"},
				pick.MenuItem{Key: "0", Label: "[返回]"},
			)
		}

		chosen, cancelled := selectMenu(ctx, "\n操作选项:", "请选择操作: ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			return 0
		}
		switch chosen.Key {
		case "1":
			if st.Unlocked {
				cmdVault(ctx, args{pos: []string{"lock"}})
			} else {
				cmdVault(ctx, args{pos: []string{"unlock"}})
			}
		case "2":
			cmdVault(ctx, args{pos: []string{"passwd"}})
		case "3":
			if st.Protected {
				cmdVault(ctx, args{pos: []string{"protect", "off"}})
			} else {
				cmdVault(ctx, args{pos: []string{"protect", "on"}})
			}
		case "4":
			raw := readPrompt(ctx, fmt.Sprintf("请输入自动锁定分钟数 (当前 %d，0=不超时): ", st.AutoLockMinutes))
			if raw != "" {
				cmdVault(ctx, args{pos: []string{"autolock", raw}})
			}
		}
	}
}

// ---------------------------------------------------------------- provider

func cmdProvider(ctx *appCtx, a args) int {
	svc := ctx.service()
	interactive := isInteractiveMode(ctx, a)

	if len(a.pos) == 0 {
		if interactive {
			return providerInteractive(ctx)
		}
		printProviderList(svc.ListProviders(), svc.GetVaultStatus())
		return 0
	}

	sub := strings.ToLower(a.pos[0])
	switch sub {
	case "list", "show", "ls":
		printProviderList(svc.ListProviders(), svc.GetVaultStatus())
		return 0

	case "guide":
		pType := config.ProviderGitHub
		if len(a.pos) >= 2 {
			pType = parseProviderTypeArg(a.pos[1])
		}
		baseURL := a.str("", "url", "base_url")
		guide, err := svc.ProviderTokenGuide(pType, baseURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		printTokenGuide(guide)
		return 0

	case "add", "set", "config":
		var presetType config.ProviderType
		if len(a.pos) >= 2 {
			presetType = parseProviderTypeArg(a.pos[1])
		}
		if interactive && !a.has("token", "url", "base_url") {
			return providerAddInteractive(ctx, presetType, "")
		}
		return providerSaveFromFlags(ctx, presetType, a)

	case "test", "ping", "verify":
		if len(a.pos) < 2 {
			fmt.Println("用法: provider test <目标ID或平台名>")
			return 2
		}
		return providerTestOne(ctx, a.pos[1], interactive)

	case "endpoint", "ip":
		if len(a.pos) < 3 {
			fmt.Println("用法: provider endpoint <android目标ID> <新地址> [--sync-remotes]")
			return 2
		}
		n, sum, err := svc.UpdateAndroidEndpoint(a.pos[1], a.pos[2], a.has("sync_remotes", "sync"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "更新 AndroidGit 端点失败: %v\n", err)
			return 1
		}
		fmt.Printf("✅ 已更新 [%s] 端点为 %s", sum.Name, sum.BaseURL)
		if n > 0 {
			fmt.Printf("，并同步迁移了 %d 个本地仓库的远端地址", n)
		}
		fmt.Println("。")
		return 0

	case "rm", "remove", "del":
		if len(a.pos) < 2 {
			fmt.Println("用法: provider rm <目标ID>")
			return 2
		}
		id := a.pos[1]
		if interactive && !a.has("y", "yes") {
			if !confirmPrompt(ctx, fmt.Sprintf("确认删除平台目标 [%s] 吗? [y/N]: ", id)) {
				fmt.Println("已取消。")
				return 0
			}
		}
		removed, err := svc.DeleteProvider(id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "删除失败: %v\n", err)
			return 1
		}
		if !removed {
			fmt.Printf("未找到平台目标: %s\n", id)
			return 1
		}
		fmt.Printf("✅ 已删除平台目标: %s\n", id)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "未知 provider 子命令: %s（可用: list, add, test, guide, endpoint, rm）\n", sub)
		return 2
	}
}

func parseProviderTypeArg(raw string) config.ProviderType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "github", "gh":
		return config.ProviderGitHub
	case "gitee", "gt":
		return config.ProviderGitee
	case "gitea":
		return config.ProviderGitea
	case "android", "androidgit", "phone":
		return config.ProviderAndroidGit
	default:
		return config.ProviderType(strings.ToLower(strings.TrimSpace(raw)))
	}
}

func printTokenGuide(g provider.TokenGuide) {
	fmt.Printf("\n📖 %s\n", g.Title)
	if g.CreateURL != "" {
		fmt.Printf("   创建地址: %s\n", g.CreateURL)
	}
	if g.FineGrainedURL != "" {
		fmt.Printf("   细粒度页: %s\n", g.FineGrainedURL)
	}
	if g.ScopesHint != "" {
		fmt.Printf("   推荐权限: %s\n", g.ScopesHint)
	}
	if g.Notes != "" {
		fmt.Printf("   说明:     %s\n", g.Notes)
	}
}

func printProviderList(list []service.ProviderSummary, vs security.VaultStatus) {
	fmt.Printf("保险库状态: %s\n", formatVaultStatusLine(vs))
	if len(list) == 0 {
		fmt.Println("尚未配置任何发布目标。敲 provider add 或在 GUI 设置 -> 平台与密钥 中添加。")
		return
	}
	fmt.Printf("已配置发布目标 (%d 个):\n", len(list))
	for _, p := range list {
		tokTag := "[未配密钥]"
		if p.HasToken {
			if p.TokenProtected {
				tokTag = "[密钥已保险库加密]"
			} else {
				tokTag = "[已配密钥]"
			}
		}
		userInfo := p.Username
		if userInfo == "" {
			userInfo = "-"
		}
		extra := ""
		if p.Type == config.ProviderAndroidGit {
			metaTag := "关"
			if p.SyncerMetaEnabled {
				metaTag = "开"
			}
			extra = fmt.Sprintf("  syncer-meta:%s", metaTag)
		}
		fmt.Printf("  %-14s %-6s %-11s %s\n", p.ID, formatZoneBadge(p.Zone), p.Type, p.BaseURL)
		fmt.Printf("                 名称:%s  用户:%s  默认空间:%s  协议:%s  %s%s\n",
			p.Name, userInfo, fallbackDash(p.DefaultOwner), p.Protocol, tokTag, extra)
	}
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func providerTestOne(ctx *appCtx, query string, interactive bool) int {
	svc := ctx.service()
	vr, err := svc.TestProvider(context.Background(), query)
	if err != nil {
		var vErr *service.VaultRequiredError
		if interactive && errors.As(err, &vErr) && ensureVaultReadyInteractive(ctx, err) {
			vr, err = svc.TestProvider(context.Background(), query)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 连通性校验失败: %v\n", err)
		return 1
	}
	fmt.Printf("✅ %s\n", vr.Message)
	return 0
}

func providerSaveFromFlags(ctx *appCtx, pType config.ProviderType, a args) int {
	if pType == "" {
		pType = parseProviderTypeArg(a.str("github", "type"))
	}
	in := service.SaveProviderInput{
		ID:                a.str("", "id"),
		Name:              a.str("", "name"),
		Type:              pType,
		BaseURL:           a.str("", "url", "base_url"),
		Username:          a.str("", "user", "username"),
		DefaultOwner:      a.str("", "owner", "default_owner"),
		DefaultRemoteName: a.str("", "remote", "default_remote"),
		Protocol:          a.str("", "protocol"),
		Token:             a.str("", "token"),
		AutoVerify:        a.has("verify"),
	}
	if a.has("syncer_meta") {
		v := true
		in.SyncerMetaEnabled = &v
	} else if a.has("no_syncer_meta") {
		v := false
		in.SyncerMetaEnabled = &v
	}
	if a.has("bypass_proxy") {
		v := true
		in.BypassProxy = &v
	} else if a.has("no_bypass_proxy") {
		v := false
		in.BypassProxy = &v
	}
	if a.has("insecure_ssl") {
		v := true
		in.AllowInsecureSSL = &v
	}
	sum, vr, err := ctx.service().SaveProvider(context.Background(), in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "保存平台目标失败: %v\n", err)
		return 1
	}
	fmt.Printf("✅ 已保存平台目标 [%s] (%s · %s)\n", sum.ID, sum.Name, sum.BaseURL)
	if vr != nil && vr.Message != "" {
		fmt.Printf("   %s\n", vr.Message)
	}
	return 0
}

func providerInteractive(ctx *appCtx) int {
	svc := ctx.service()
	for {
		list := svc.ListProviders()
		vs := svc.GetVaultStatus()
		fmt.Println()
		fmt.Println("╔═══════════════════════════════════════════════════════════════════╗")
		fmt.Println("║                  🌐 平台目标与密钥管理中心                        ║")
		fmt.Println("╚═══════════════════════════════════════════════════════════════════╝")
		printProviderList(list, vs)

		items := []pick.MenuItem{
			{Key: "+", Label: "[+] 新增 / 配置平台目标", Detail: "GitHub / Gitee / 自托管 Gitea / AndroidGit"},
			{Key: "v", Label: "[🔐] 管理密钥保险库与保护开关", Detail: formatVaultStatusLine(vs)},
		}
		for i, p := range list {
			items = append(items, pick.MenuItem{
				Key:    strconv.Itoa(i + 1),
				Label:  fmt.Sprintf("%s %s (%s)", formatZoneBadge(p.Zone), p.Name, p.ID),
				Detail: p.BaseURL,
				Value:  p.ID,
			})
		}
		items = append(items, pick.MenuItem{Key: "0", Label: "[返回]"})

		chosen, cancelled := selectMenu(ctx, "\n请选择目标或操作:", "请选择: ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			return 0
		}
		switch chosen.Key {
		case "+":
			providerAddInteractive(ctx, "", "")
		case "v":
			vaultInteractive(ctx)
		default:
			if id, ok := chosen.Value.(string); ok {
				providerManageSingle(ctx, id)
			}
		}
	}
}

func providerManageSingle(ctx *appCtx, id string) {
	svc := ctx.service()
	for {
		sum, ok := svc.GetProviderSummary(id)
		if !ok {
			return
		}
		fmt.Printf("\n--- 目标详情: %s (%s · %s) ---\n", sum.Name, sum.ID, sum.BaseURL)
		items := []pick.MenuItem{
			{Key: "1", Label: "🔌 测试连通性与密钥权限"},
			{Key: "2", Label: "✏️ 编辑配置 / 更新密钥 (PAT)"},
			{Key: "3", Label: "📖 查看密钥创建引导链接"},
		}
		if sum.Type == config.ProviderAndroidGit {
			items = append(items, pick.MenuItem{Key: "4", Label: "📡 更新手机 IP/端点 (可选同步迁移仓库远端)"})
		}
		items = append(items,
			pick.MenuItem{Key: "5", Label: "🗑️ 删除此目标"},
			pick.MenuItem{Key: "0", Label: "[返回列表]"},
		)
		chosen, cancelled := selectMenu(ctx, "选择操作:", "请选择: ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			return
		}
		switch chosen.Key {
		case "1":
			providerTestOne(ctx, id, true)
		case "2":
			providerAddInteractive(ctx, sum.Type, sum.ID)
		case "3":
			printTokenGuide(sum.TokenGuide)
			if sum.TokenGuide.CreateURL != "" && confirmPrompt(ctx, "是否在浏览器中打开创建页面? [y/N]: ") {
				if err := gui.OpenBrowser(sum.TokenGuide.CreateURL); err != nil {
					fmt.Fprintf(os.Stderr, "打开浏览器失败（远程 SSH 下请手工复制上方链接）: %v\n", err)
				}
			}
		case "4":
			newURL := readPrompt(ctx, fmt.Sprintf("请输入新的 AndroidGit 地址 (当前 %s): ", sum.BaseURL))
			if newURL == "" {
				continue
			}
			syncRemotes := confirmPrompt(ctx, "是否同步更新本地所有指向旧地址的仓库 remote URL? [Y/n]: ")
			if strings.TrimSpace(newURL) != "" {
				n, updated, err := svc.UpdateAndroidEndpoint(id, newURL, syncRemotes)
				if err != nil {
					fmt.Fprintf(os.Stderr, "更新失败: %v\n", err)
				} else {
					fmt.Printf("✅ 已更新为 %s（同步迁移 %d 个仓库）。\n", updated.BaseURL, n)
				}
			}
		case "5":
			if confirmPrompt(ctx, fmt.Sprintf("确认删除目标 [%s] 吗? [y/N]: ", id)) {
				_, _ = svc.DeleteProvider(id)
				fmt.Printf("✅ 已删除目标 [%s]\n", id)
				return
			}
		}
	}
}

func providerAddInteractive(ctx *appCtx, presetType config.ProviderType, editID string) int {
	svc := ctx.service()
	pType := presetType
	if pType == "" {
		items := []pick.MenuItem{
			{Key: "1", Label: "GitHub", Detail: "[公网] Personal Access Token"},
			{Key: "2", Label: "Gitee", Detail: "[公网] 私人令牌 (Private Token)"},
			{Key: "3", Label: "Gitea (自托管私有实例)", Detail: "[私有] Access Token，支持自动建私有组织"},
			{Key: "4", Label: "AndroidGit (手机摆渡机)", Detail: "[摆渡] Basic Auth + X-Git-* 元数据 + syncer-meta"},
			{Key: "0", Label: "[取消]"},
		}
		chosen, cancelled := selectMenu(ctx, "\n请选择平台类型:", "请选择 (1-4 / 0 取消): ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			return 0
		}
		switch chosen.Key {
		case "1":
			pType = config.ProviderGitHub
		case "2":
			pType = config.ProviderGitee
		case "3":
			pType = config.ProviderGitea
		case "4":
			pType = config.ProviderAndroidGit
		}
	}

	var cur *service.ProviderSummary
	if editID != "" {
		cur, _ = svc.GetProviderSummary(editID)
	} else {
		cur, _ = svc.GetProviderSummary(string(pType))
	}

	defID := string(pType)
	defName := config.DefaultDisplayNameForType(pType)
	defURL := config.DefaultBaseURLForType(pType)
	defUser := ""
	defOwner := ""
	defRemote := config.DefaultRemoteNameForType(pType)
	defProto := "https"
	defSyncerMeta := pType == config.ProviderAndroidGit
	defBypassProxy := pType == config.ProviderGitea || pType == config.ProviderAndroidGit
	defInsecureSSL := false
	if cur != nil {
		defID = cur.ID
		defName = cur.Name
		defURL = cur.BaseURL
		defUser = cur.Username
		defOwner = cur.DefaultOwner
		defRemote = cur.DefaultRemoteName
		defProto = cur.Protocol
		defSyncerMeta = cur.SyncerMetaEnabled
		defBypassProxy = cur.BypassProxy
		defInsecureSSL = cur.AllowInsecureSSL
	}

	id := defID
	if editID == "" {
		if v := readPrompt(ctx, fmt.Sprintf("目标 ID (回车默认 %s): ", defID)); v != "" {
			id = v
		}
	}
	name := defName
	if v := readPrompt(ctx, fmt.Sprintf("显示名称 (回车默认 %s): ", defName)); v != "" {
		name = v
	}

	baseURL := defURL
	if pType == config.ProviderGitea || pType == config.ProviderAndroidGit {
		promptMsg := "服务地址 Base URL"
		if defURL != "" {
			promptMsg += fmt.Sprintf(" (回车默认 %s)", defURL)
		} else if pType == config.ProviderGitea {
			promptMsg += " (支持 Nginx 子路径，如 http://192.0.2.10/gitea)"
		}
		if v := readPrompt(ctx, promptMsg+": "); v != "" {
			baseURL = v
		}
		if strings.TrimSpace(baseURL) == "" {
			fmt.Fprintln(os.Stderr, "服务地址不能为空。")
			return 1
		}
	}

	bypassProxy := defBypassProxy
	insecureSSL := defInsecureSSL
	if pType == config.ProviderGitea || pType == config.ProviderAndroidGit {
		hint := "Y/n"
		if !defBypassProxy {
			hint = "y/N"
		}
		ans := strings.ToLower(readPrompt(ctx, fmt.Sprintf("绕过系统代理直连内网? [%s]: ", hint)))
		if ans == "y" || ans == "yes" {
			bypassProxy = true
		} else if ans == "n" || ans == "no" {
			bypassProxy = false
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURL)), "https://") {
			sslHint := "y/N"
			if defInsecureSSL {
				sslHint = "Y/n"
			}
			sans := strings.ToLower(readPrompt(ctx, fmt.Sprintf("允许自签名 HTTPS 证书? [%s]: ", sslHint)))
			if sans == "y" || sans == "yes" {
				insecureSSL = true
			} else if sans == "n" || sans == "no" {
				insecureSSL = false
			}
		}
	}

	// Gitea 支持双模式：手工粘贴 PAT，或使用账号密码（+可选 2FA OTP）一次性申请 PAT（密码绝不落盘）
	if pType == config.ProviderGitea {
		authItems := []pick.MenuItem{
			{Key: "1", Label: "🔑 Personal Access Token (PAT)", Detail: "粘贴已有访问令牌"},
			{Key: "2", Label: "👤 账号密码登录并自动签发 PAT", Detail: "一次性调用 Gitea API 申请令牌，密码绝不落盘（支持 2FA OTP）"},
			{Key: "0", Label: "[取消]"},
		}
		chosenAuth, cancelled := selectMenu(ctx, "\n请选择 Gitea 认证方式:", "请选择 (1-2 / 0 取消): ", authItems)
		if cancelled || chosenAuth == nil || chosenAuth.Key == "0" {
			return 0
		}
		if chosenAuth.Key == "2" {
			return providerGiteaMintInteractive(ctx, id, name, baseURL, defUser, defOwner, defRemote, defProto, bypassProxy, insecureSSL)
		}
	}

	if guide, err := svc.ProviderTokenGuide(pType, baseURL); err == nil {
		printTokenGuide(guide)
		if guide.CreateURL != "" && pType != config.ProviderAndroidGit && confirmPrompt(ctx, "是否在本地浏览器打开令牌创建页? [y/N]: ") {
			if err := gui.OpenBrowser(guide.CreateURL); err != nil {
				fmt.Fprintf(os.Stderr, "无法唤起浏览器（远程 SSH 环境请手动复制上方 URL）: %v\n", err)
			}
		}
	}

	user := defUser
	if pType == config.ProviderAndroidGit {
		if defUser == "" {
			defUser = "admin"
		}
		if v := readPrompt(ctx, fmt.Sprintf("Basic Auth 用户名 (回车默认 %s): ", defUser)); v != "" {
			user = v
		} else {
			user = defUser
		}
	} else {
		if v := readPrompt(ctx, fmt.Sprintf("登录用户名 (可留空自动反查，当前 %s): ", fallbackDash(defUser))); v != "" {
			user = v
		}
	}

	tokenPrompt := "请输入访问令牌 PAT (输入不回显"
	if pType == config.ProviderAndroidGit {
		tokenPrompt = "请输入 Basic Auth 密码/令牌 (输入不回显"
	}
	if cur != nil && cur.HasToken {
		tokenPrompt += "，回车保持现有密钥不变"
	}
	tokenPrompt += "): "
	tok, ok := readSecretLine(ctx, tokenPrompt)
	if !ok {
		fmt.Println("已取消。")
		return 0
	}

	ownerPrompt := "默认归属组织/命名空间 (可留空用个人账号"
	if pType == config.ProviderAndroidGit {
		ownerPrompt = "默认目标组织 TargetOrg (供手机推送自托管 Gitea，留空按分组自动归类"
	}
	if defOwner != "" {
		ownerPrompt += "，回车默认 " + defOwner
	}
	ownerPrompt += "): "
	owner := defOwner
	if v := readPrompt(ctx, ownerPrompt); v != "" {
		owner = v
	}

	proto := defProto
	if pType != config.ProviderAndroidGit {
		if v := readPrompt(ctx, fmt.Sprintf("默认推送协议 [https/ssh] (回车默认 %s): ", defProto)); v != "" {
			proto = v
		}
	}

	syncerMeta := defSyncerMeta
	if pType == config.ProviderAndroidGit {
		hint := "Y/n"
		if !defSyncerMeta {
			hint = "y/N"
		}
		ans := strings.ToLower(readPrompt(ctx, fmt.Sprintf("分享到 AndroidGit 时默认写入 syncer-meta 孤儿分支? [%s]: ", hint)))
		if ans == "y" || ans == "yes" {
			syncerMeta = true
		} else if ans == "n" || ans == "no" {
			syncerMeta = false
		}
	}

	in := service.SaveProviderInput{
		ID:                id,
		Name:              name,
		Type:              pType,
		BaseURL:           baseURL,
		Username:          user,
		DefaultOwner:      owner,
		DefaultRemoteName: defRemote,
		Protocol:          proto,
		Token:             tok,
		SyncerMetaEnabled: &syncerMeta,
		BypassProxy:       &bypassProxy,
		AllowInsecureSSL:  &insecureSSL,
		AutoVerify:        tok != "" || (cur != nil && cur.HasToken) || pType == config.ProviderAndroidGit,
	}

	sum, vr, err := svc.SaveProvider(context.Background(), in)
	if err != nil {
		var vErr *service.VaultRequiredError
		if errors.As(err, &vErr) && ensureVaultReadyInteractive(ctx, err) {
			sum, vr, err = svc.SaveProvider(context.Background(), in)
		}
	}
	if err != nil {
		// 若连通性失败，询问是否仍强制保存（例如手机当前不在身边或内网暂时不可达）
		fmt.Fprintf(os.Stderr, "⚠️ 校验未通过: %v\n", err)
		if confirmPrompt(ctx, "是否跳过连通性校验仍保存配置? [y/N]: ") {
			in.AutoVerify = false
			sum, _, err = svc.SaveProvider(context.Background(), in)
			if err != nil {
				fmt.Fprintf(os.Stderr, "保存失败: %v\n", err)
				return 1
			}
			fmt.Printf("✅ 已离线保存目标 [%s] (%s)\n", sum.ID, sum.BaseURL)
			return 0
		}
		return 1
	}

	fmt.Printf("✅ 已保存并验证平台目标 [%s] (%s · %s)\n", sum.ID, sum.Name, sum.BaseURL)
	if vr != nil && vr.Message != "" {
		fmt.Printf("   %s\n", vr.Message)
	}
	return 0
}

func providerGiteaMintInteractive(ctx *appCtx, id, name, baseURL, defUser, defOwner, defRemote, defProto string, bypassProxy, insecureSSL bool) int {
	svc := ctx.service()
	user := defUser
	uPrompt := "请输入 Gitea 用户名"
	if defUser != "" {
		uPrompt += fmt.Sprintf(" (回车默认 %s)", defUser)
	}
	if v := readPrompt(ctx, uPrompt+": "); v != "" {
		user = v
	}
	if strings.TrimSpace(user) == "" {
		fmt.Fprintln(os.Stderr, "用户名不能为空。")
		return 1
	}
	pw, ok := readSecretLine(ctx, "请输入 Gitea 登录密码 (输入不回显，仅用于一次性申请 PAT，绝不落盘): ")
	if !ok || pw == "" {
		fmt.Println("已取消。")
		return 0
	}
	tokName := readPrompt(ctx, "新令牌名称 (回车自动生成 igit-<host>-<time>): ")
	owner := defOwner
	if v := readPrompt(ctx, fmt.Sprintf("默认归属组织/空间 (留空用个人账号，当前 %s): ", fallbackDash(defOwner))); v != "" {
		owner = v
	}
	proto := defProto
	if v := readPrompt(ctx, fmt.Sprintf("默认推送协议 [https/ssh] (回车默认 %s): ", defProto)); v != "" {
		proto = v
	}

	in := service.MintGiteaTokenInput{
		ID:                id,
		Name:              name,
		BaseURL:           baseURL,
		Username:          user,
		Password:          pw,
		TokenName:         tokName,
		DefaultOwner:      owner,
		DefaultRemoteName: defRemote,
		Protocol:          proto,
		BypassProxy:       &bypassProxy,
		AllowInsecureSSL:  &insecureSSL,
	}

	sum, minted, err := svc.MintAndSaveGiteaToken(context.Background(), in)
	if err != nil {
		var vErr *service.VaultRequiredError
		if errors.As(err, &vErr) && ensureVaultReadyInteractive(ctx, err) {
			sum, minted, err = svc.MintAndSaveGiteaToken(context.Background(), in)
		}
	}
	if err != nil {
		var otpErr *provider.GiteaOTPRequiredError
		if errors.As(err, &otpErr) {
			fmt.Printf("🔐 %s\n", otpErr.Message)
			otp := readPrompt(ctx, "请输入 2FA 动态验证码 (OTP): ")
			if otp == "" {
				fmt.Println("已取消。")
				return 0
			}
			in.OTP = otp
			sum, minted, err = svc.MintAndSaveGiteaToken(context.Background(), in)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 签发 Gitea PAT 失败: %v\n", err)
		return 1
	}
	fmt.Printf("✅ %s\n", minted.Message)
	fmt.Printf("   已加密保存目标 [%s] (%s · %s)，密码未落盘。\n", sum.ID, sum.Name, sum.BaseURL)
	return 0
}

// ---------------------------------------------------------------- share

func cmdShare(ctx *appCtx, a args) int {
	// 兼容自然语序: share on github / share on AndroidGit
	pos := a.pos
	if len(pos) > 0 && strings.EqualFold(pos[0], "on") {
		pos = pos[1:]
	}
	targetQuery := ""
	if len(pos) > 0 {
		targetQuery = pos[0]
	}

	r := targetRepoForOps(ctx, "share", args{kv: a.kv})
	if r == nil {
		return 2
	}

	svc := ctx.service()
	interactive := isInteractiveMode(ctx, a)

	// 1. 解析或交互选择发布目标 Profile
	profileID := ""
	if targetQuery != "" {
		pType := parseProviderTypeArg(targetQuery)
		if sum, ok := svc.GetProviderSummary(targetQuery); ok {
			profileID = sum.ID
		} else {
			// 若传的是平台名且存在多个实例，交互选择；若未配置则引导立即配置
			all := svc.ListProviders()
			var matches []service.ProviderSummary
			for _, p := range all {
				if p.Type == pType {
					matches = append(matches, p)
				}
			}
			if len(matches) == 1 {
				profileID = matches[0].ID
			} else if len(matches) > 1 && interactive {
				items := make([]pick.MenuItem, len(matches))
				for i, m := range matches {
					items[i] = pick.MenuItem{
						Key:    strconv.Itoa(i + 1),
						Label:  fmt.Sprintf("%s (%s)", m.Name, m.ID),
						Detail: m.BaseURL,
						Value:  m.ID,
					}
				}
				chosen, cancelled := selectMenu(ctx, "\n选择要分享的目标实例:", "请选择: ", items)
				if cancelled || chosen == nil {
					fmt.Println("已取消。")
					return 0
				}
				profileID = chosen.Value.(string)
			} else if interactive {
				fmt.Printf("尚未配置 [%s] 平台目标。\n", targetQuery)
				if !confirmPrompt(ctx, "是否现在立即配置该目标? [Y/n]: ") && readPrompt(ctx, "") != "" {
					return 0
				}
				if code := providerAddInteractive(ctx, pType, ""); code != 0 {
					return code
				}
				if sum, ok := svc.GetProviderSummary(string(pType)); ok {
					profileID = sum.ID
				}
			}
		}
	}

	if profileID == "" {
		if !interactive {
			fmt.Println("用法: share [on] <github|gitee|gitea|android|目标ID> [选项]")
			return 2
		}
		list := svc.ListProviders()
		if len(list) == 0 {
			fmt.Println("尚未配置任何发布目标，先添加一个目标吧：")
			if code := providerAddInteractive(ctx, "", ""); code != 0 {
				return code
			}
			list = svc.ListProviders()
			if len(list) == 0 {
				return 0
			}
		}
		items := make([]pick.MenuItem, 0, len(list)+2)
		for i, p := range list {
			items = append(items, pick.MenuItem{
				Key:    strconv.Itoa(i + 1),
				Label:  fmt.Sprintf("%s Share on %s (%s)", formatZoneBadge(p.Zone), p.Name, p.ID),
				Detail: p.BaseURL,
				Value:  p.ID,
			})
		}
		items = append(items,
			pick.MenuItem{Key: "+", Label: "[+] 新增平台目标..."},
			pick.MenuItem{Key: "0", Label: "[取消]"},
		)
		chosen, cancelled := selectMenu(ctx, fmt.Sprintf("\n分享仓库 [%s] 到哪个目标?", r.Name), "请选择: ", items)
		if cancelled || chosen == nil || chosen.Key == "0" {
			fmt.Println("已取消。")
			return 0
		}
		if chosen.Key == "+" {
			if code := providerAddInteractive(ctx, "", ""); code != 0 {
				return code
			}
			return cmdShare(ctx, a)
		}
		profileID = chosen.Value.(string)
	}

	// 2. 准备分享计划（如遇保险库锁定，交互端原位解锁并重新预检以获取组织列表和查重结果）
	plan, err := svc.PrepareShare(context.Background(), r.ID, profileID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "准备分享失败: %v\n", err)
		return 1
	}
	if plan.VaultLocked && interactive {
		vErr := &service.VaultRequiredError{
			Code:    "vault_locked",
			Status:  svc.GetVaultStatus(),
			Message: "密钥保险库已锁定，请解锁以继续分享",
		}
		if !plan.VaultInitialized {
			vErr.Code = "vault_uninitialized"
		}
		if !ensureVaultReadyInteractive(ctx, vErr) {
			return 1
		}
		plan, err = svc.PrepareShare(context.Background(), r.ID, profileID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "准备分享失败: %v\n", err)
			return 1
		}
	}

	// 3. 构造执行参数（非交互走参数 + 默认值；交互走简洁向导确认）
	execReq := service.ShareExecuteRequest{
		RepoID:               r.ID,
		ProfileID:            plan.Profile.ID,
		Owner:                a.str(plan.SuggestedOwner, "owner"),
		RepoName:             a.str(plan.SuggestedName, "name"),
		Description:          a.str(plan.SuggestedDescription, "desc", "description"),
		Private:              plan.SuggestedPrivate,
		RemoteName:           a.str(plan.SuggestedRemoteName, "remote"),
		Protocol:             a.str(plan.SuggestedProtocol, "protocol"),
		OnRemoteRepoExists:   "abort",
		OverwriteLocalRemote: a.has("overwrite_remote"),
		PushMode:             a.str("current", "push"),
		PushTags:             a.has("tags"),
		AllowPublicConfirmed: a.has("y", "yes", "allow_public"),
		Namespace:            a.str(plan.SuggestedNamespace, "namespace"),
		Group:                a.str(plan.SuggestedGroup, "group"),
		TargetOrg:            a.str(plan.SuggestedTargetOrg, "target_org"),
		DisplayName:          a.str(plan.SuggestedDisplayName, "display_name"),
		IncludeSyncerMeta:    plan.SuggestedSyncerMeta,
	}
	if a.has("public") {
		execReq.Private = false
	} else if a.has("private") {
		execReq.Private = true
	}
	if a.has("attach") {
		execReq.OnRemoteRepoExists = "attach"
	}
	if a.has("syncer_meta") {
		execReq.IncludeSyncerMeta = true
	} else if a.has("no_syncer_meta") {
		execReq.IncludeSyncerMeta = false
	}

	if interactive && !a.has("y", "yes") {
		if !fillShareInteractive(ctx, plan, &execReq) {
			fmt.Println("已取消分享。")
			return 0
		}
	}

	fmt.Printf("🚀 正在分享 [%s] 到 %s (%s)...\n", r.Name, plan.Profile.Name, plan.Profile.BaseURL)
	res, err := svc.ExecuteShare(context.Background(), execReq)
	if err != nil {
		var vErr *service.VaultRequiredError
		if interactive && errors.As(err, &vErr) && ensureVaultReadyInteractive(ctx, err) {
			res, err = svc.ExecuteShare(context.Background(), execReq)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 分享失败: %v\n", err)
		return 1
	}

	fmt.Println()
	fmt.Printf("✅ 分享完成！\n")
	fmt.Printf("   目标平台: %s (%s)\n", res.ProfileName, res.ProviderType)
	fmt.Printf("   本地远端: %s -> %s\n", res.RemoteName, res.RemoteURL)
	if res.WebURL != "" {
		fmt.Printf("   访问页面: %s\n", res.WebURL)
	}
	if res.RemotePath != "" {
		fmt.Printf("   远端路径: %s\n", res.RemotePath)
	}
	if res.Pushed {
		fmt.Println("   代码推送: 成功")
	}
	if res.SyncerMetaPushed {
		shortHash := res.SyncerMetaCommit
		if len(shortHash) > 8 {
			shortHash = shortHash[:8]
		}
		fmt.Printf("   元数据分支: refs/heads/%s 已写入 (%s，未改动工作区)\n", provider.SyncerMetaBranchName, shortHash)
	}
	for _, w := range res.Warnings {
		fmt.Printf("   ⚠️ %s\n", w)
	}
	refreshRepoState(ctx, r)
	return 0
}

func fillShareInteractive(ctx *appCtx, plan *service.SharePlan, req *service.ShareExecuteRequest) bool {
	fmt.Println()
	fmt.Println("╔═══════════════════════════════════════════════════════════════════╗")
	fmt.Printf("║  Share on %-22s · 仓库: %-24s ║\n", plan.Profile.Name, plan.RepoName)
	fmt.Println("╚═══════════════════════════════════════════════════════════════════╝")

	if !plan.HasCommits {
		fmt.Println("⚠️ 检测到仓库尚无任何提交。仅支持“仅建仓绑定”，或请先执行 commit 后再分享。")
		req.PushMode = "none"
	} else if plan.IsDirty {
		fmt.Println("💡 提示: 工作区有未提交改动，本次仅推送已提交的记录。")
	}

	if plan.PublicZoneWarning != "" {
		fmt.Printf("\n🚨 %s\n", plan.PublicZoneWarning)
		if !confirmPrompt(ctx, "确认仍要向公网平台分享此仓库吗? [y/N]: ") {
			return false
		}
		req.AllowPublicConfirmed = true
	}

	// Owner / TargetOrg
	if len(plan.Owners) > 1 {
		ownerItems := make([]pick.MenuItem, 0, len(plan.Owners)+1)
		for i, o := range plan.Owners {
			ownerItems = append(ownerItems, pick.MenuItem{
				Key:   strconv.Itoa(i + 1),
				Label: o.Label,
				Value: o.Name,
			})
		}
		ownerItems = append(ownerItems, pick.MenuItem{Key: "c", Label: "[手动输入自定义名称]"})
		title := "请选择归属空间/组织:"
		if plan.Profile.Type == config.ProviderAndroidGit {
			title = "请选择 AndroidGit 目标组织 (TargetOrg，供手机推送自托管 Gitea):"
		}
		chosen, cancelled := selectMenu(ctx, "\n"+title, "请选择: ", ownerItems)
		if cancelled || chosen == nil {
			return false
		}
		if chosen.Key == "c" {
			if v := readPrompt(ctx, fmt.Sprintf("请输入目标组织/空间 (默认 %s): ", req.Owner)); v != "" {
				req.Owner = v
			}
		} else {
			req.Owner = chosen.Value.(string)
		}
	} else {
		lbl := "归属空间/组织"
		if plan.Profile.Type == config.ProviderAndroidGit {
			lbl = "目标组织 (TargetOrg)"
		}
		if v := readPrompt(ctx, fmt.Sprintf("%s (回车默认 %s): ", lbl, fallbackDash(req.Owner))); v != "" {
			req.Owner = v
		}
	}
	if plan.Profile.Type == config.ProviderAndroidGit {
		req.TargetOrg = req.Owner
	}

	if v := readPrompt(ctx, fmt.Sprintf("远端仓库名 (回车默认 %s): ", req.RepoName)); v != "" {
		req.RepoName = v
		req.DisplayName = v
	}

	if v := readPrompt(ctx, fmt.Sprintf("仓库描述 (回车默认 %s): ", fallbackDash(req.Description))); v != "" {
		req.Description = v
	}

	if plan.Profile.Type == config.ProviderAndroidGit {
		if v := readPrompt(ctx, fmt.Sprintf("业务分组 Group (回车默认 %s): ", fallbackDash(req.Group))); v != "" {
			req.Group = v
		}
		if v := readPrompt(ctx, fmt.Sprintf("命名空间 Namespace (可选，多级用 / 分隔，回车默认 %s): ", fallbackDash(req.Namespace))); v != "" {
			req.Namespace = v
		}
		metaDef := "Y/n"
		if !req.IncludeSyncerMeta {
			metaDef = "y/N"
		}
		ans := strings.ToLower(readPrompt(ctx, fmt.Sprintf("附带写入 syncer-meta 孤儿元数据分支? [%s]: ", metaDef)))
		if ans == "y" || ans == "yes" {
			req.IncludeSyncerMeta = true
		} else if ans == "n" || ans == "no" {
			req.IncludeSyncerMeta = false
		}
	} else {
		visDef := "private"
		if !req.Private {
			visDef = "public"
		}
		if v := strings.ToLower(readPrompt(ctx, fmt.Sprintf("可见性 [private/public] (回车默认 %s): ", visDef))); v != "" {
			req.Private = v != "public"
		}
		if v := strings.ToLower(readPrompt(ctx, fmt.Sprintf("远端协议 [https/ssh] (回车默认 %s): ", req.Protocol))); v != "" {
			req.Protocol = v
		}
	}

	if v := readPrompt(ctx, fmt.Sprintf("本地 remote 别名 (回车默认 %s): ", req.RemoteName)); v != "" {
		req.RemoteName = v
	}
	for _, rd := range plan.ExistingRemotes {
		if strings.EqualFold(rd.Name, req.RemoteName) {
			fmt.Printf("⚠️ 本地已存在名为 [%s] 的远端 (%s)。\n", rd.Name, rd.FetchURL)
			if !confirmPrompt(ctx, "是否覆盖其远端地址? [y/N]: ") {
				return false
			}
			req.OverwriteLocalRemote = true
			break
		}
	}

	if plan.RemoteCheck != nil && plan.RemoteCheck.Exists {
		fmt.Printf("\n⚠️ %s\n", plan.RemoteCheck.Message)
		if confirmPrompt(ctx, "是否直接关联该已有远端仓库并推送? [y/N]: ") {
			req.OnRemoteRepoExists = "attach"
		} else {
			return false
		}
	}

	if plan.HasCommits {
		pushItems := []pick.MenuItem{
			{Key: "1", Label: fmt.Sprintf("推送当前分支 (%s) 并设上游 (默认)", fallbackDash(plan.CurrentBranch)), Value: "current"},
			{Key: "2", Label: fmt.Sprintf("推送全部本地分支 (%d 个，自动排除 syncer-meta/Gerrit 引用)", len(plan.LocalBranches)), Value: "all"},
			{Key: "3", Label: "仅建仓并绑定 remote，暂不推送", Value: "none"},
		}
		chosen, cancelled := selectMenu(ctx, "\n推送方式:", "请选择 (1-3): ", pushItems)
		if cancelled || chosen == nil {
			return false
		}
		req.PushMode = chosen.Value.(string)
		if req.PushMode != "none" {
			req.PushTags = confirmPrompt(ctx, "是否一并推送标签 (--tags)? [y/N]: ")
		}
	}

	// 最终确认摘要
	fmt.Println("\n--- 分享执行摘要 ---")
	fmt.Printf("  目标: %s %s (%s)\n", formatZoneBadge(plan.Profile.Zone), plan.Profile.Name, plan.Profile.BaseURL)
	fmt.Printf("  仓库: %s/%s", req.Owner, req.RepoName)
	if plan.Profile.Type != config.ProviderAndroidGit {
		vis := "私有 (Private)"
		if !req.Private {
			vis = "⚠️ 公开 (Public)"
		}
		fmt.Printf(" · %s · %s", vis, req.Protocol)
	} else {
		fmt.Printf(" · group=%s · syncer-meta=%v", req.Group, req.IncludeSyncerMeta)
	}
	fmt.Printf("\n  本地远端: %s · 推送模式: %s (tags=%v)\n", req.RemoteName, req.PushMode, req.PushTags)

	if !req.Private && plan.Profile.Zone == config.ZonePublicCloud {
		return confirmPrompt(ctx, "⚠️ 即将创建公网【公开】仓库，确认继续? [y/N]: ")
	}
	ans := strings.ToLower(readPrompt(ctx, "确认执行分享? [Y/n]: "))
	return ans == "" || ans == "y" || ans == "yes"
}

func providerCompletions(ctx *appCtx) []string {
	base := []string{"github", "gitee", "gitea", "android"}
	if ctx == nil || ctx.cfg == nil {
		return base
	}
	seen := map[string]bool{}
	var out []string
	for _, b := range base {
		seen[b] = true
		out = append(out, b)
	}
	for _, p := range ctx.cfg.Providers {
		if p.ID != "" && !seen[strings.ToLower(p.ID)] {
			seen[strings.ToLower(p.ID)] = true
			out = append(out, p.ID)
		}
	}
	return out
}

// resolveRepoAuthInteractive 复用 service 层的统一凭据解析（含受保护保险库与 AndroidGit 传输头注入）。
func resolveRepoAuthInteractive(ctx *appCtx, r *state.Repo, rd gitinfo.RemoteDetail, forPush bool) (gitinfo.GitAuthContext, bool) {
	_, auth, _, err := ctx.service().ResolveAuthForRemote(r.ID, rd, forPush, nil)
	if err != nil {
		var vErr *service.VaultRequiredError
		if errors.As(err, &vErr) && isInteractiveMode(ctx, args{}) {
			if ensureVaultReadyInteractive(ctx, err) {
				_, auth, _, err = ctx.service().ResolveAuthForRemote(r.ID, rd, forPush, nil)
				if err == nil {
					return auth, true
				}
			}
			return gitinfo.GitAuthContext{}, false
		}
		fmt.Fprintf(os.Stderr, "⚠️ 解析远端鉴权失败: %v\n", err)
		return resolveRepoAuth(ctx, r, rd), true
	}
	return auth, true
}
