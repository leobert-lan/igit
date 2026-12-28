package provider

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/leobert-lan/igit/pkg/gittransport"
)

const (
	// SyncerMetaBranchName 对齐 GitSyncer 与 AndroidGit 的自述元数据孤儿分支名。
	SyncerMetaBranchName = "syncer-meta"
	// SyncerMetaFileName 对齐 GitSyncer 的自述密文文件名。
	SyncerMetaFileName = "syncer.enc"
	// DefaultSyncerMetaKey 与 GitSyncer/internal/crypto/cipher.go 完全一致，保证两工具互认互通。
	DefaultSyncerMetaKey = "GitSyncer-Secret-MasterKey-2026-Immutable-Salt"
)

// SyncerMetadataEnvelope 与 GitSyncer/internal/drivers/common/metadata.go 字段完全一致。
type SyncerMetadataEnvelope struct {
	Version   int               `json:"v"`
	Root      string            `json:"root"`
	Group     string            `json:"group"`
	Subgroups []string          `json:"subgroups,omitempty"`
	Project   string            `json:"project"`
	Masks     map[string]string `json:"masks,omitempty"`
	CreatedAt int64             `json:"created_at"`
}

func deriveSyncerMetaKey(passphrase string) []byte {
	if passphrase == "" {
		passphrase = DefaultSyncerMetaKey
	}
	h := sha256.Sum256([]byte(passphrase))
	return h[:]
}

// EncryptSyncerMeta 使用与 GitSyncer 完全兼容的 AES-256-GCM + Base64 加密元数据 JSON。
func EncryptSyncerMeta(plaintext, passphrase string) (string, error) {
	key := deriveSyncerMetaKey(passphrase)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSyncerMeta 解密 GitSyncer 兼容格式的 syncer.enc 密文。
func DecryptSyncerMeta(b64Ciphertext, passphrase string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Ciphertext))
	if err != nil {
		return "", fmt.Errorf("decode syncer.enc base64 failed: %w", err)
	}
	key := deriveSyncerMetaKey(passphrase)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("syncer.enc ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt syncer.enc failed: %w", err)
	}
	return string(plain), nil
}

// BuildSyncerMetaCommit 使用纯 Git Plumbing 命令在对象库构造独立孤儿提交，绝不触碰工作区、暂存区或当前分支。
func BuildSyncerMetaCommit(ctx context.Context, repoDir, gitExe string, env *SyncerMetadataEnvelope, passphrase string) (string, error) {
	if env == nil {
		return "", errors.New("metadata envelope cannot be nil")
	}
	exe := gittransport.ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	cp := *env
	if cp.Version == 0 {
		cp.Version = 1
	}
	if cp.CreatedAt == 0 {
		cp.CreatedAt = time.Now().Unix()
	}

	payloadJSON, err := json.Marshal(cp)
	if err != nil {
		return "", fmt.Errorf("序列化 syncer-meta 失败: %w", err)
	}
	encB64, err := EncryptSyncerMeta(string(payloadJSON), passphrase)
	if err != nil {
		return "", fmt.Errorf("加密 syncer-meta 失败: %w", err)
	}

	runPlumbing := func(stdin string, extraEnv map[string]string, args ...string) (string, error) {
		pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		fullArgs := append([]string{"-C", repoDir}, args...)
		cmd := exec.CommandContext(pCtx, exe, fullArgs...)
		cmd.WaitDelay = gittransport.DefaultWaitDelay
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		if len(extraEnv) > 0 {
			cmd.Env = gittransport.MergeEnv(os.Environ(), extraEnv)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("git %s 失败: %s (%w)", strings.Join(args, " "), strings.TrimSpace(stderr.String()), err)
		}
		return strings.TrimSpace(stdout.String()), nil
	}

	blobHash, err := runPlumbing(encB64, nil, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	treeEntry := fmt.Sprintf("100644 blob %s\t%s\n", blobHash, SyncerMetaFileName)
	treeHash, err := runPlumbing(treeEntry, nil, "mktree")
	if err != nil {
		return "", err
	}
	commitMsg := fmt.Sprintf("chore(sync): initialize repository syncer metadata envelope [%s]", cp.Project)
	authorEnv := map[string]string{
		"GIT_AUTHOR_NAME":     "GitSyncer",
		"GIT_AUTHOR_EMAIL":    "syncer@system.local",
		"GIT_COMMITTER_NAME":  "GitSyncer",
		"GIT_COMMITTER_EMAIL": "syncer@system.local",
	}
	commitHash, err := runPlumbing("", authorEnv, "commit-tree", treeHash, "-m", commitMsg)
	if err != nil {
		return "", err
	}
	return commitHash, nil
}

// PushSyncerMetaBranch 将构造好的孤儿提交定向推送到远端 refs/heads/syncer-meta（不检出、不改动本地 HEAD）。
func PushSyncerMetaBranch(ctx context.Context, repoDir, gitExe, remoteName, commitHash string, auth gittransport.AuthContext) (string, error) {
	refspec := fmt.Sprintf("+%s:refs/heads/%s", strings.TrimSpace(commitHash), SyncerMetaBranchName)
	return gittransport.PushRefspecs(ctx, repoDir, gitExe, remoteName, []string{refspec}, nil, auth, true)
}

// ReadSyncerMetaFromRef 从指定引用（如 refs/heads/syncer-meta 或 origin/syncer-meta）读取并解密元数据。
func ReadSyncerMetaFromRef(ctx context.Context, repoDir, gitExe, ref, passphrase string) (*SyncerMetadataEnvelope, error) {
	exe := gittransport.ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pCtx, exe, "--no-optional-locks", "-C", repoDir, "cat-file", "-p", fmt.Sprintf("%s:%s", ref, SyncerMetaFileName))
	cmd.WaitDelay = gittransport.DefaultWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	plain, err := DecryptSyncerMeta(string(out), passphrase)
	if err != nil {
		return nil, err
	}
	var env SyncerMetadataEnvelope
	if err := json.Unmarshal([]byte(plain), &env); err != nil {
		return nil, err
	}
	return &env, nil
}

// DetectExistingSyncerMeta 尝试从本地仓库已有的 syncer-meta 分支或远端追踪分支读取元数据用于自动预填。
func DetectExistingSyncerMeta(ctx context.Context, repoDir, gitExe, passphrase string) *SyncerMetadataEnvelope {
	exe := gittransport.ResolveGit(gitExe)
	if exe == "" {
		return nil
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pCtx, exe, "--no-optional-locks", "-C", repoDir, "for-each-ref", "--format=%(refname)", "refs/heads/"+SyncerMetaBranchName, "refs/remotes/*/"+SyncerMetaBranchName)
	cmd.WaitDelay = gittransport.DefaultWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(out), "\n") {
		ref := strings.TrimSpace(line)
		if ref == "" {
			continue
		}
		if env, err := ReadSyncerMetaFromRef(ctx, repoDir, gitExe, ref, passphrase); err == nil && env != nil {
			return env
		}
	}
	return nil
}

// IsGerritOrMetaRef 判断分支/引用是否应从普通业务分支全推中排除。
func IsGerritOrMetaRef(branch string) bool {
	b := strings.TrimSpace(branch)
	if b == SyncerMetaBranchName {
		return true
	}
	for _, p := range []string{"refs/changes/", "refs/for/", "refs/meta/", "refs/notes/review", "refs/drafts/"} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	return false
}
