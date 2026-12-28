package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
)

// 与 igit 历史版本完全一致的盐值，确保既有密文零迁移直接互通。
const appSecretSalt = "igit-credential-vault-salt-v1"

func deriveKeyWithMachID(machID string) []byte {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	raw := fmt.Sprintf("%s|%s|%s|%s", appSecretSalt, machID, host, user)
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

func deriveKey() []byte {
	return deriveKeyWithMachID(getPlatformMachineID())
}

func sealBytes(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

func openBytes(key, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return nil, errors.New("密文数据长度不足")
	}
	nonce, cipherText := data[:nonceSize], data[nonceSize:]
	plain, err := gcm.Open(nil, nonce, cipherText, nil)
	if err != nil {
		return nil, fmt.Errorf("解密失败(密钥不匹配或密文损坏): %w", err)
	}
	return plain, nil
}

// Encrypt 使用 AES-256-GCM 与本机派生密钥加密明文字符串，返回 base64 编码的旧版兼容密文。
func Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	sealed, err := sealBytes(deriveKey(), []byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt 使用 AES-256-GCM 与本机派生密钥解密 base64 编码的旧版兼容密文。
func Decrypt(ciphertextB64 string) (string, error) {
	if ciphertextB64 == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return "", fmt.Errorf("密文解码失败: %w", err)
	}
	plain, err := openBytes(deriveKey(), data)
	if err == nil {
		return string(plain), nil
	}
	// macOS 兼容：早期版本在 darwin 上未读取 IOPlatformUUID，回退尝试空 machID 派生密钥。
	if runtime.GOOS == "darwin" && getPlatformMachineID() != "" {
		if legacyPlain, lerr := openBytes(deriveKeyWithMachID(""), data); lerr == nil {
			return string(legacyPlain), nil
		}
	}
	return "", err
}

// EncryptLegacy 是 Encrypt 的语义别名，明确标识用于兼容旧版 HostTokens/RepoTokens 密文。
func EncryptLegacy(plaintext string) (string, error) {
	return Encrypt(plaintext)
}

// DecryptLegacy 是 Decrypt 的语义别名，明确标识用于解密旧版无 v1: 前缀的本机绑定密文。
func DecryptLegacy(ciphertextB64 string) (string, error) {
	return Decrypt(ciphertextB64)
}
