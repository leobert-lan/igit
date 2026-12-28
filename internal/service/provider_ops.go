package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/state"
)

// ProviderSummary 是向 REPL / GUI 暴露的脱敏平台配置摘要（绝不包含明文密钥）。
type ProviderSummary struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Type              config.ProviderType `json:"type"`
	Zone              config.TrustZone    `json:"zone"`
	BaseURL           string              `json:"base_url"`
	Username          string              `json:"username,omitempty"`
	DefaultOwner      string              `json:"default_owner,omitempty"`
	DefaultRemoteName string              `json:"default_remote_name"`
	Protocol          string              `json:"protocol"`
	GitAuthMode       string              `json:"git_auth_mode"`
	DefaultPrivate    bool                `json:"default_private"`
	HasToken          bool                `json:"has_token"`
	TokenProtected    bool                `json:"token_protected"`
	AutoCreateOrg     bool                `json:"auto_create_org"`
	SyncerMetaEnabled bool                `json:"syncer_meta_enabled"`
	HasCustomMetaKey  bool                `json:"has_custom_meta_key"`
	MaskRules         map[string]string   `json:"mask_rules,omitempty"`
	BypassProxy       bool                `json:"bypass_proxy"`
	AllowInsecureSSL  bool                `json:"allow_insecure_ssl"`
	TokenGuide        provider.TokenGuide `json:"token_guide"`
}

// SaveProviderInput 描述新增或更新平台目标的输入参数。
type SaveProviderInput struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Type              config.ProviderType `json:"type"`
	Zone              config.TrustZone    `json:"zone,omitempty"`
	BaseURL           string              `json:"base_url"`
	Username          string              `json:"username,omitempty"`
	DefaultOwner      string              `json:"default_owner,omitempty"`
	DefaultRemoteName string              `json:"default_remote_name,omitempty"`
	Protocol          string              `json:"protocol,omitempty"`
	GitAuthMode       string              `json:"git_auth_mode,omitempty"`
	DefaultPrivate    *bool               `json:"default_private,omitempty"`
	Token             string              `json:"token,omitempty"`
	ClearToken        bool                `json:"clear_token,omitempty"`
	AutoCreateOrg     *bool               `json:"auto_create_org,omitempty"`
	SyncerMetaEnabled *bool               `json:"syncer_meta_enabled,omitempty"`
	MetaKey           string              `json:"meta_key,omitempty"`
	ClearMetaKey      bool                `json:"clear_meta_key,omitempty"`
	MaskRules         map[string]string   `json:"mask_rules,omitempty"`
	BypassProxy       *bool               `json:"bypass_proxy,omitempty"`
	AllowInsecureSSL  *bool               `json:"allow_insecure_ssl,omitempty"`
	AutoVerify        bool                `json:"auto_verify,omitempty"`
}

// MintGiteaTokenInput 描述通过 Gitea 账号密码（及可选 2FA OTP）一次性签发 PAT 并加密保存的参数。
type MintGiteaTokenInput struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	BaseURL           string `json:"base_url"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	OTP               string `json:"otp,omitempty"`
	TokenName         string `json:"token_name,omitempty"`
	DefaultOwner      string `json:"default_owner,omitempty"`
	DefaultRemoteName string `json:"default_remote_name,omitempty"`
	Protocol          string `json:"protocol,omitempty"`
	GitAuthMode       string `json:"git_auth_mode,omitempty"`
	DefaultPrivate    *bool  `json:"default_private,omitempty"`
	AutoCreateOrg     *bool  `json:"auto_create_org,omitempty"`
	SyncerMetaEnabled *bool  `json:"syncer_meta_enabled,omitempty"`
	BypassProxy       *bool  `json:"bypass_proxy,omitempty"`
	AllowInsecureSSL  *bool  `json:"allow_insecure_ssl,omitempty"`
}

func toProviderSummary(p config.ProviderProfile) ProviderSummary {
	p = config.NormalizeProviderProfile(p)
	var guide provider.TokenGuide
	if drv, err := provider.ForType(p.Type); err == nil {
		guide = drv.TokenGuide(p.BaseURL)
	}
	var masks map[string]string
	if len(p.MaskRules) > 0 {
		masks = make(map[string]string, len(p.MaskRules))
		for k, v := range p.MaskRules {
			masks[k] = v
		}
	}
	return ProviderSummary{
		ID:                p.ID,
		Name:              p.Name,
		Type:              p.Type,
		Zone:              p.Zone,
		BaseURL:           p.BaseURL,
		Username:          p.Username,
		DefaultOwner:      p.DefaultOwner,
		DefaultRemoteName: p.ResolvedRemoteName(),
		Protocol:          p.ResolvedProtocol(),
		GitAuthMode:       p.ResolvedGitAuthMode(),
		DefaultPrivate:    p.ShouldDefaultPrivate(),
		HasToken:          strings.TrimSpace(p.EncryptedToken) != "",
		TokenProtected:    security.IsVaultCiphertext(p.EncryptedToken),
		AutoCreateOrg:     p.ShouldAutoCreateOrg(),
		SyncerMetaEnabled: p.ShouldSyncerMeta(),
		HasCustomMetaKey:  strings.TrimSpace(p.EncryptedMetaKey) != "",
		MaskRules:         masks,
		BypassProxy:       p.ShouldBypassProxy(),
		AllowInsecureSSL:  p.AllowInsecureSSL,
		TokenGuide:        guide,
	}
}

// ProviderTokenGuide 获取指定平台类型的 PAT / 凭据创建引导信息。
func (s *Service) ProviderTokenGuide(pType config.ProviderType, baseURL string) (provider.TokenGuide, error) {
	drv, err := provider.ForType(pType)
	if err != nil {
		return provider.TokenGuide{}, err
	}
	return drv.TokenGuide(baseURL), nil
}

// ListProviders 返回全部已配置的平台目标摘要。
func (s *Service) ListProviders() []ProviderSummary {
	s.SyncFromDiskIfChanged()
	var out []ProviderSummary
	s.Read(func(cfg *config.Config, _ *state.State) {
		out = make([]ProviderSummary, 0, len(cfg.Providers))
		for _, p := range cfg.Providers {
			out = append(out, toProviderSummary(p))
		}
	})
	return out
}

// GetProviderSummary 按 ID、名称或平台类型别名查询目标摘要。
func (s *Service) GetProviderSummary(query string) (*ProviderSummary, bool) {
	s.SyncFromDiskIfChanged()
	var found *ProviderSummary
	s.Read(func(cfg *config.Config, _ *state.State) {
		if p, ok := cfg.FindProvider(query); ok {
			sum := toProviderSummary(*p)
			found = &sum
		}
	})
	return found, found != nil
}

func (s *Service) findProviderProfile(query string) (config.ProviderProfile, bool) {
	var prof config.ProviderProfile
	var ok bool
	s.Read(func(cfg *config.Config, _ *state.State) {
		if p, f := cfg.FindProvider(query); f {
			prof = *p
			ok = true
		}
	})
	return prof, ok
}

// SaveProvider 新增或更新平台目标，按需通过保险库加密保存 Token 并在要求时立即连通校验。
func (s *Service) SaveProvider(ctx context.Context, in SaveProviderInput) (ProviderSummary, *provider.VerifyResult, error) {
	s.SyncFromDiskIfChanged()
	pType := config.ProviderType(strings.ToLower(strings.TrimSpace(string(in.Type))))
	if pType == "android" {
		pType = config.ProviderAndroidGit
	}
	drv, err := provider.ForType(pType)
	if err != nil {
		return ProviderSummary{}, nil, err
	}

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = string(pType)
	}

	// 读取旧记录以保留未重新输入的加密密钥
	existing, hasExisting := s.findProviderProfile(id)
	if hasExisting && !strings.EqualFold(existing.ID, id) {
		hasExisting = false
	}

	prof := config.ProviderProfile{
		ID:                id,
		Name:              in.Name,
		Type:              pType,
		Zone:              in.Zone,
		BaseURL:           in.BaseURL,
		Username:          in.Username,
		DefaultOwner:      in.DefaultOwner,
		DefaultRemoteName: in.DefaultRemoteName,
		Protocol:          in.Protocol,
		GitAuthMode:       in.GitAuthMode,
		DefaultPrivate:    in.DefaultPrivate,
		AutoCreateOrg:     in.AutoCreateOrg,
		SyncerMetaEnabled: in.SyncerMetaEnabled,
		MaskRules:         in.MaskRules,
		BypassProxy:       in.BypassProxy,
	}
	if in.AllowInsecureSSL != nil {
		prof.AllowInsecureSSL = *in.AllowInsecureSSL
	}
	if hasExisting {
		prof.EncryptedToken = existing.EncryptedToken
		prof.EncryptedMetaKey = existing.EncryptedMetaKey
		if prof.DefaultPrivate == nil {
			prof.DefaultPrivate = existing.DefaultPrivate
		}
		if prof.AutoCreateOrg == nil {
			prof.AutoCreateOrg = existing.AutoCreateOrg
		}
		if prof.SyncerMetaEnabled == nil {
			prof.SyncerMetaEnabled = existing.SyncerMetaEnabled
		}
		if prof.MaskRules == nil {
			prof.MaskRules = existing.MaskRules
		}
		if prof.BypassProxy == nil {
			prof.BypassProxy = existing.BypassProxy
		}
		if in.GitAuthMode == "" {
			prof.GitAuthMode = existing.GitAuthMode
		}
		if in.AllowInsecureSSL == nil {
			prof.AllowInsecureSSL = existing.AllowInsecureSSL
		}
	}
	prof = config.NormalizeProviderProfile(prof)

	if (pType == config.ProviderGitea || pType == config.ProviderAndroidGit) && strings.TrimSpace(prof.BaseURL) == "" {
		return ProviderSummary{}, nil, fmt.Errorf("%s 必须填写服务地址 (base_url)", prof.Name)
	}

	rawToken := strings.TrimSpace(in.Token)
	if in.ClearToken {
		prof.EncryptedToken = ""
		rawToken = ""
	} else if rawToken != "" {
		enc, serr := s.sealSecret(rawToken)
		if serr != nil {
			return ProviderSummary{}, nil, serr
		}
		prof.EncryptedToken = enc
	}

	rawMetaKey := strings.TrimSpace(in.MetaKey)
	if in.ClearMetaKey {
		prof.EncryptedMetaKey = ""
	} else if rawMetaKey != "" {
		enc, serr := s.sealSecret(rawMetaKey)
		if serr != nil {
			return ProviderSummary{}, nil, serr
		}
		prof.EncryptedMetaKey = enc
	}

	var verifyRes *provider.VerifyResult
	if in.AutoVerify {
		tokToVerify := rawToken
		if tokToVerify == "" && prof.EncryptedToken != "" {
			tokToVerify, err = s.openSecret(prof.EncryptedToken)
			if err != nil {
				return ProviderSummary{}, nil, err
			}
		}
		vr, verr := drv.Verify(ctx, prof, tokToVerify)
		verifyRes = vr
		if verr != nil {
			return toProviderSummary(prof), verifyRes, verr
		}
		if prof.Username == "" && vr != nil && vr.Username != "" {
			prof.Username = vr.Username
		}
	}

	if err := s.MutateConfig(func(cfg *config.Config) error {
		cfg.UpsertProvider(prof)
		return nil
	}); err != nil {
		return ProviderSummary{}, verifyRes, err
	}
	return toProviderSummary(prof), verifyRes, nil
}

// DeleteProvider 删除指定 ID 的平台配置。
func (s *Service) DeleteProvider(id string) (bool, error) {
	var removed bool
	err := s.MutateConfig(func(cfg *config.Config) error {
		removed = cfg.DeleteProvider(id)
		return nil
	})
	return removed, err
}

// TestProvider 使用保险库中存储的凭据测试已保存目标的连通性与权限。
func (s *Service) TestProvider(ctx context.Context, query string) (*provider.VerifyResult, error) {
	s.SyncFromDiskIfChanged()
	prof, ok := s.findProviderProfile(query)
	if !ok {
		return nil, fmt.Errorf("未找到平台配置: %s", query)
	}
	drv, err := provider.ForType(prof.Type)
	if err != nil {
		return nil, err
	}
	token := ""
	if prof.EncryptedToken != "" {
		token, err = s.openSecret(prof.EncryptedToken)
		if err != nil {
			return nil, err
		}
	}
	vr, verr := drv.Verify(ctx, prof, token)
	if verr == nil && vr != nil && vr.Username != "" && prof.Username == "" {
		_ = s.MutateConfig(func(cfg *config.Config) error {
			prof.Username = vr.Username
			cfg.UpsertProvider(prof)
			return nil
		})
	}
	return vr, verr
}

// TestProviderDraft 在正式保存前先测试草稿配置与临时 Token 的连通性。
func (s *Service) TestProviderDraft(ctx context.Context, in SaveProviderInput) (*provider.VerifyResult, error) {
	pType := config.ProviderType(strings.ToLower(strings.TrimSpace(string(in.Type))))
	if pType == "android" {
		pType = config.ProviderAndroidGit
	}
	drv, err := provider.ForType(pType)
	if err != nil {
		return nil, err
	}
	prof := config.NormalizeProviderProfile(config.ProviderProfile{
		ID:          in.ID,
		Name:        in.Name,
		Type:        pType,
		BaseURL:     in.BaseURL,
		Username:    in.Username,
		BypassProxy: in.BypassProxy,
	})
	if in.AllowInsecureSSL != nil {
		prof.AllowInsecureSSL = *in.AllowInsecureSSL
	}
	token := strings.TrimSpace(in.Token)
	if token == "" && strings.TrimSpace(in.ID) != "" {
		if existing, ok := s.findProviderProfile(in.ID); ok && existing.EncryptedToken != "" {
			token, err = s.openSecret(existing.EncryptedToken)
			if err != nil {
				return nil, err
			}
		}
	}
	return drv.Verify(ctx, prof, token)
}

// MintAndSaveGiteaToken 使用 Gitea 账号密码（+可选 2FA OTP）一次性申请 PAT，并立即通过保险库加密保存（密码绝不落盘）。
func (s *Service) MintAndSaveGiteaToken(ctx context.Context, in MintGiteaTokenInput) (ProviderSummary, *provider.MintedGiteaToken, error) {
	s.SyncFromDiskIfChanged()
	// 先确认保险库可写，避免在 Gitea 端签发孤儿令牌后再因保险库锁定而保存失败
	hdr := s.vaultHeaderClone()
	if err := s.vault.EnsureUnlocked(hdr); err != nil {
		return ProviderSummary{}, nil, s.wrapVaultErr(err, hdr)
	}

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = string(config.ProviderGitea)
	}
	existing, hasExisting := s.findProviderProfile(id)
	if hasExisting && !strings.EqualFold(existing.ID, id) {
		hasExisting = false
	}

	prof := config.ProviderProfile{
		ID:                id,
		Name:              in.Name,
		Type:              config.ProviderGitea,
		BaseURL:           in.BaseURL,
		Username:          strings.TrimSpace(in.Username),
		DefaultOwner:      in.DefaultOwner,
		DefaultRemoteName: in.DefaultRemoteName,
		Protocol:          in.Protocol,
		GitAuthMode:       in.GitAuthMode,
		DefaultPrivate:    in.DefaultPrivate,
		AutoCreateOrg:     in.AutoCreateOrg,
		SyncerMetaEnabled: in.SyncerMetaEnabled,
		BypassProxy:       in.BypassProxy,
	}
	if in.AllowInsecureSSL != nil {
		prof.AllowInsecureSSL = *in.AllowInsecureSSL
	}
	if hasExisting {
		prof.EncryptedMetaKey = existing.EncryptedMetaKey
		if prof.Name == "" {
			prof.Name = existing.Name
		}
		if prof.BaseURL == "" {
			prof.BaseURL = existing.BaseURL
		}
		if prof.DefaultOwner == "" {
			prof.DefaultOwner = existing.DefaultOwner
		}
		if prof.DefaultRemoteName == "" {
			prof.DefaultRemoteName = existing.DefaultRemoteName
		}
		if prof.Protocol == "" {
			prof.Protocol = existing.Protocol
		}
		if in.GitAuthMode == "" {
			prof.GitAuthMode = existing.GitAuthMode
		}
		if prof.DefaultPrivate == nil {
			prof.DefaultPrivate = existing.DefaultPrivate
		}
		if prof.AutoCreateOrg == nil {
			prof.AutoCreateOrg = existing.AutoCreateOrg
		}
		if prof.SyncerMetaEnabled == nil {
			prof.SyncerMetaEnabled = existing.SyncerMetaEnabled
		}
		if prof.BypassProxy == nil {
			prof.BypassProxy = existing.BypassProxy
		}
		if in.GitAuthMode == "" {
			prof.GitAuthMode = existing.GitAuthMode
		}
		if in.AllowInsecureSSL == nil {
			prof.AllowInsecureSSL = existing.AllowInsecureSSL
		}
	}
	prof = config.NormalizeProviderProfile(prof)

	giteaDrv := &provider.GiteaDriver{}
	minted, err := giteaDrv.MintAccessToken(ctx, prof, in.Username, in.Password, in.OTP, in.TokenName)
	if err != nil {
		return ProviderSummary{}, nil, err
	}

	encTok, err := s.sealSecret(minted.Token)
	if err != nil {
		return ProviderSummary{}, nil, err
	}
	prof.EncryptedToken = encTok
	if minted.Username != "" {
		prof.Username = minted.Username
	}
	if err := s.MutateConfig(func(cfg *config.Config) error {
		cfg.UpsertProvider(prof)
		return nil
	}); err != nil {
		return ProviderSummary{}, nil, err
	}
	return toProviderSummary(prof), minted, nil
}

// UpdateAndroidEndpoint 更新 AndroidGit 动态手机端点，并可选批量迁移本地仓库中匹配旧主机的 remote URL。
func (s *Service) UpdateAndroidEndpoint(query, newBaseURL string, updateMatchingRemotes bool) (int, ProviderSummary, error) {
	s.SyncFromDiskIfChanged()
	prof, ok := s.findProviderProfile(query)
	if !ok {
		return 0, ProviderSummary{}, fmt.Errorf("未找到 AndroidGit 目标配置: %s", query)
	}
	if prof.Type != config.ProviderAndroidGit {
		return 0, ProviderSummary{}, fmt.Errorf("目标 %s 不是 AndroidGit 类型", prof.Name)
	}
	cleanNew := strings.TrimRight(strings.TrimSpace(newBaseURL), "/")
	if cleanNew == "" {
		return 0, ProviderSummary{}, fmt.Errorf("新的服务地址不能为空")
	}
	if !strings.HasPrefix(cleanNew, "http://") && !strings.HasPrefix(cleanNew, "https://") {
		cleanNew = "http://" + cleanNew
	}
	newParsed, err := url.Parse(cleanNew)
	if err != nil || newParsed.Host == "" {
		return 0, ProviderSummary{}, fmt.Errorf("服务地址格式无效: %s", cleanNew)
	}
	oldBase := prof.BaseURL
	oldParsed, _ := url.Parse(oldBase)

	prof.BaseURL = cleanNew
	if err := s.MutateConfig(func(cfg *config.Config) error {
		cfg.UpsertProvider(prof)
		return nil
	}); err != nil {
		return 0, ProviderSummary{}, err
	}

	updatedCount := 0
	if updateMatchingRemotes && oldParsed != nil && oldParsed.Host != "" && !strings.EqualFold(oldParsed.Host, newParsed.Host) {
		var repos []*state.Repo
		var gitExe string
		s.Read(func(cfg *config.Config, st *state.State) {
			gitExe = cfg.GitExe
			for _, r := range st.Repos {
				if !r.Missing {
					repos = append(repos, cloneRepo(r))
				}
			}
		})
		for _, r := range repos {
			remotes, rerr := gitinfo.GetRemotesDetailed(r.Path, gitExe)
			if rerr != nil {
				continue
			}
			repoChanged := false
			for _, rd := range remotes {
				u, uerr := url.Parse(rd.FetchURL)
				if uerr != nil || u.Host == "" {
					continue
				}
				if strings.EqualFold(u.Host, oldParsed.Host) {
					u.Scheme = newParsed.Scheme
					u.Host = newParsed.Host
					u.User = nil
					if serr := gitinfo.SetRemoteURL(r.Path, gitExe, rd.Name, u.String()); serr == nil {
						repoChanged = true
					}
				}
			}
			if repoChanged {
				updatedCount++
				_, _ = s.RefreshRepo(r.ID)
			}
		}
	}

	return updatedCount, toProviderSummary(prof), nil
}
