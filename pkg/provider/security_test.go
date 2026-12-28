package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSSRFMetadataAndProtocolBlocking(t *testing.T) {
	badURLs := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://[fe80::1]/secret",
		"http://0.0.0.0:8080/admin",
		"http://224.0.0.1/mcast",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/_INFO",
		"http://127.0.0.1:8080/\r\nX-Injected: 1",
	}
	for _, raw := range badURLs {
		if _, err := ValidateOutboundURL(raw); err == nil {
			t.Fatalf("ValidateOutboundURL must reject %q", raw)
		}
		if _, _, _, err := doJSON(context.Background(), http.MethodGet, raw, nil, nil, 2*time.Second); err == nil {
			t.Fatalf("doJSON must reject %q", raw)
		}
	}
}

func TestCrossHostRedirectStripsAuthAndAccessToken(t *testing.T) {
	var leakedAuth string
	var leakedQuery string
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth = r.Header.Get("Authorization")
		leakedQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer targetSrv.Close()

	// 用 localhost 作为跳板指向 127.0.0.1（不同 hostname 触发跨主机剥离）
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal?access_token=top_secret_tok", http.StatusFound)
	}))
	defer redirectSrv.Close()

	localhostURL := strings.Replace(redirectSrv.URL, "127.0.0.1", "localhost", 1)
	code, _, _, err := doJSON(context.Background(), http.MethodGet, localhostURL+"/start", map[string]string{
		"Authorization": "Bearer super_secret_pat",
	}, nil, 5*time.Second)
	if err != nil || code != http.StatusOK {
		t.Fatalf("redirect request failed: code=%d err=%v", code, err)
	}
	if leakedAuth != "" {
		t.Fatalf("cross-host redirect leaked Authorization header: %q", leakedAuth)
	}
	if strings.Contains(leakedQuery, "top_secret_tok") {
		t.Fatalf("cross-host redirect leaked access_token query: %q", leakedQuery)
	}
}

func TestGiteeErrorNeverLeaksAccessToken(t *testing.T) {
	drv := &GiteeDriver{}
	// 指向不可连接本地端口触发网络错误，验证返回的错误与 VerifyResult 不含明文 token
	prof := ProviderProfile{
		Type:    ProviderGitee,
		BaseURL: "http://127.0.0.1:1",
	}
	const secretTok = "gitee_super_secret_token_98765"
	vr, err := drv.Verify(context.Background(), prof, secretTok)
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), secretTok) {
		t.Fatalf("Verify error leaked plaintext Gitee token: %s", err.Error())
	}
	if vr != nil && strings.Contains(vr.Message, secretTok) {
		t.Fatalf("VerifyResult.Message leaked plaintext Gitee token: %s", vr.Message)
	}
}
