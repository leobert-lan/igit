package gitinfo

import (
	"github.com/leobert-lan/igit/pkg/gittransport"
)

func ExtractSSHKeyPath(prompt, detail string) string {
	return gittransport.ExtractSSHKeyPath(prompt, detail)
}

func ShortSSHKeyPath(keyID string) string {
	return gittransport.ShortSSHKeyPath(keyID)
}

func RewriteRemoteURLProtocol(rawURL, targetProto, providerBaseURL string) (string, bool) {
	return gittransport.RewriteRemoteURLProtocol(rawURL, targetProto, providerBaseURL)
}

func SSHAgentAvailable() bool {
	return gittransport.SSHAgentAvailable()
}

func AddSSHKeyToAgent(keyPath, passphrase, askPassExe string) error {
	return gittransport.AddSSHKeyToAgent(keyPath, passphrase, askPassExe)
}
