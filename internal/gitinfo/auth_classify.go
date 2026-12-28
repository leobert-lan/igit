package gitinfo

import (
	"github.com/leobert-lan/igit/pkg/gittransport"
)

const askPassPromptMarker = gittransport.AskPassPromptMarker

// AuthFailureKind / AuthFailureInfo 与 pkg/gittransport 共享类型定义。
type (
	AuthFailureKind = gittransport.AuthFailureKind
	AuthFailureInfo = gittransport.AuthFailureInfo
)

const (
	AuthFailureNone          = gittransport.AuthFailureNone
	AuthFailureHTTPS         = gittransport.AuthFailureHTTPS
	AuthFailureSSHPassphrase = gittransport.AuthFailureSSHPassphrase
)

func RegisterSelfAskPass(exe string)             { gittransport.RegisterSelfAskPass(exe) }
func ExtractAskPassPrompt(output string) string  { return gittransport.ExtractAskPassPrompt(output) }
func CleanAskPassOutput(output string) string    { return gittransport.CleanAskPassOutput(output) }
func ClassifyGitAuthError(output string, isHTTPS bool) (AuthFailureInfo, bool) {
	return gittransport.ClassifyGitAuthError(output, isHTTPS)
}

func mergeEnv(base []string, overrides map[string]string, unsetKeys ...string) []string {
	return gittransport.MergeEnv(base, overrides, unsetKeys...)
}

func expandExtraEnv(base []string, extra map[string]string) map[string]string {
	return gittransport.ExpandNoProxy(base, extra)
}

func buildAuthGitPrefixArgs(auth GitAuthContext, nonInteractive bool) []string {
	return gittransport.BuildGitPrefixArgs(auth, nonInteractive)
}
