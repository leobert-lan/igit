package security

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// NormalizeSSHKeyID 规范化 SSH 私钥标识（本地路径展开 ~ 并 Clean；host: 前缀统一小写）。
func NormalizeSSHKeyID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "host:") {
		return "host:" + strings.ToLower(strings.TrimSpace(s[5:]))
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "~\\") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			s = filepath.Join(home, s[1:])
		}
	}
	return filepath.Clean(s)
}

// SSHPassphraseCache 维护进程内已验证通过的 SSH 私钥口令缓存（纯内存，支持清零与按 host 索引）。
type SSHPassphraseCache struct {
	mu       sync.RWMutex
	entries  map[string][]byte // keyID -> passphrase bytes
	hostKeys map[string]string // lower(host) -> keyID
}

// NewSSHPassphraseCache 创建进程内 SSH 口令缓存。
func NewSSHPassphraseCache() *SSHPassphraseCache {
	return &SSHPassphraseCache{
		entries:  map[string][]byte{},
		hostKeys: map[string]string{},
	}
}

// Set 写入或更新私钥口令缓存，并可选关联对应 host。
func (c *SSHPassphraseCache) Set(keyID, host, passphrase string) {
	if c == nil || passphrase == "" {
		return
	}
	k := NormalizeSSHKeyID(keyID)
	h := strings.ToLower(strings.TrimSpace(host))
	if k == "" && h != "" {
		k = "host:" + h
	}
	if k == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.entries[k]; ok {
		clear(old)
	}
	buf := make([]byte, len(passphrase))
	copy(buf, passphrase)
	c.entries[k] = buf
	if h != "" {
		c.hostKeys[h] = k
	}
}

// RecordHostKey 仅记录 host 与 keyID 的关联（用于未缓存口令或使用 ssh-agent 时记忆私钥路径）。
func (c *SSHPassphraseCache) RecordHostKey(host, keyID string) {
	if c == nil {
		return
	}
	h := strings.ToLower(strings.TrimSpace(host))
	k := NormalizeSSHKeyID(keyID)
	if h == "" || k == "" {
		return
	}
	c.mu.Lock()
	c.hostKeys[h] = k
	c.mu.Unlock()
}

// Get 读取指定 keyID 的内存缓存口令。
func (c *SSHPassphraseCache) Get(keyID string) (string, bool) {
	if c == nil {
		return "", false
	}
	k := NormalizeSSHKeyID(keyID)
	if k == "" {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	b, ok := c.entries[k]
	if !ok || len(b) == 0 {
		return "", false
	}
	return string(b), true
}

// Has 判断指定 keyID 是否存在于会话缓存中。
func (c *SSHPassphraseCache) Has(keyID string) bool {
	if c == nil {
		return false
	}
	k := NormalizeSSHKeyID(keyID)
	if k == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	b, ok := c.entries[k]
	return ok && len(b) > 0
}

// HostKey 返回指定 host 在本会话中关联的 keyID。
func (c *SSHPassphraseCache) HostKey(host string) string {
	if c == nil {
		return ""
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hostKeys[h]
}

// LookupByHost 按 host 查找已缓存的 keyID 与口令。
func (c *SSHPassphraseCache) LookupByHost(host string) (keyID, passphrase string, ok bool) {
	if c == nil {
		return "", "", false
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return "", "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if k := c.hostKeys[h]; k != "" {
		if b, found := c.entries[k]; found && len(b) > 0 {
			return k, string(b), true
		}
	}
	fallback := "host:" + h
	if b, found := c.entries[fallback]; found && len(b) > 0 {
		return fallback, string(b), true
	}
	return "", "", false
}

// Delete 删除并清零指定 keyID 的内存口令。
func (c *SSHPassphraseCache) Delete(keyID string) bool {
	if c == nil {
		return false
	}
	k := NormalizeSSHKeyID(keyID)
	if k == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.entries[k]
	if ok {
		clear(b)
		delete(c.entries, k)
	}
	for h, mapped := range c.hostKeys {
		if mapped == k {
			delete(c.hostKeys, h)
		}
	}
	return ok
}

// ClearAll 清零并移除全部会话缓存的 SSH 口令。
func (c *SSHPassphraseCache) ClearAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, b := range c.entries {
		clear(b)
		delete(c.entries, k)
	}
}

// ListKeys 返回当前会话缓存中的所有 keyID（有序）。
func (c *SSHPassphraseCache) ListKeys() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.entries))
	for k, b := range c.entries {
		if len(b) > 0 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
