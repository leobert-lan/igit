package provider

import (
	"context"
	"time"

	"github.com/leobert-lan/igit/internal/gitinfo"
	pubprovider "github.com/leobert-lan/igit/pkg/provider"
)

// 本包作为 pkg/provider 的薄兼容层，保持 igit 既有内部调用零变动，
// 四大托管平台驱动与 syncer-meta Plumbing 统一由 pkg/provider 维护。

const (
	SyncerMetaBranchName = pubprovider.SyncerMetaBranchName
	SyncerMetaFileName   = pubprovider.SyncerMetaFileName
	DefaultSyncerMetaKey = pubprovider.DefaultSyncerMetaKey
)

type (
	TokenGuide             = pubprovider.TokenGuide
	VerifyResult           = pubprovider.VerifyResult
	OwnerOption            = pubprovider.OwnerOption
	RemoteRepoCheck        = pubprovider.RemoteRepoCheck
	CreateRepoRequest      = pubprovider.CreateRepoRequest
	CreatedRepo            = pubprovider.CreatedRepo
	AndroidMeta            = pubprovider.AndroidMeta
	AndroidMetaHeaders     = pubprovider.AndroidMetaHeaders
	Driver                 = pubprovider.Driver
	GitHubDriver           = pubprovider.GitHubDriver
	GiteeDriver            = pubprovider.GiteeDriver
	GiteaDriver            = pubprovider.GiteaDriver
	GiteaServerPath        = pubprovider.GiteaServerPath
	GiteaOTPRequiredError  = pubprovider.GiteaOTPRequiredError
	MintedGiteaToken       = pubprovider.MintedGiteaToken
	AndroidGitDriver       = pubprovider.AndroidGitDriver
	SyncerMetadataEnvelope = pubprovider.SyncerMetadataEnvelope
	HTTPClientOptions      = pubprovider.HTTPClientOptions
)

func ForType(t pubprovider.ProviderType) (Driver, error) { return pubprovider.ForType(t) }
func AllTypes() []pubprovider.ProviderType               { return pubprovider.AllTypes() }
func ParseGiteaServerPath(rawURL string, allowInsecureSSL bool) (GiteaServerPath, error) {
	return pubprovider.ParseGiteaServerPath(rawURL, allowInsecureSSL)
}
func ClassifyAndroidGroup(namespace, repoName string) string {
	return pubprovider.ClassifyAndroidGroup(namespace, repoName)
}
func ApplyMaskRules(text string, rules map[string]string) string {
	return pubprovider.ApplyMaskRules(text, rules)
}
func FormatAndroidRepoPath(namespace, repoName, targetOrg string, maskRules map[string]string) string {
	return pubprovider.FormatAndroidRepoPath(namespace, repoName, targetOrg, maskRules)
}
func EncryptSyncerMeta(plaintext, passphrase string) (string, error) {
	return pubprovider.EncryptSyncerMeta(plaintext, passphrase)
}
func DecryptSyncerMeta(b64Ciphertext, passphrase string) (string, error) {
	return pubprovider.DecryptSyncerMeta(b64Ciphertext, passphrase)
}
func BuildSyncerMetaCommit(ctx context.Context, repoDir, gitExe string, env *SyncerMetadataEnvelope, passphrase string) (string, error) {
	return pubprovider.BuildSyncerMetaCommit(ctx, repoDir, gitExe, env, passphrase)
}
func ReadSyncerMetaFromRef(ctx context.Context, repoDir, gitExe, ref, passphrase string) (*SyncerMetadataEnvelope, error) {
	return pubprovider.ReadSyncerMetaFromRef(ctx, repoDir, gitExe, ref, passphrase)
}
func DetectExistingSyncerMeta(ctx context.Context, repoDir, gitExe, passphrase string) *SyncerMetadataEnvelope {
	return pubprovider.DetectExistingSyncerMeta(ctx, repoDir, gitExe, passphrase)
}
func IsGerritOrMetaRef(branch string) bool {
	return pubprovider.IsGerritOrMetaRef(branch)
}

// PushSyncerMetaBranch 保持 igit 既有 5 参数签名兼容，内部走 pkg/provider 3 分钟超时上下文。
func PushSyncerMetaBranch(repoDir, gitExe, remoteName, commitHash string, auth gitinfo.GitAuthContext) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return pubprovider.PushSyncerMetaBranch(ctx, repoDir, gitExe, remoteName, commitHash, auth)
}
