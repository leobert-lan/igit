package gui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	sessionCookieName = "igit_session"
	tokenHeaderName   = "X-IGIT-Token"
	seqStartHeader    = "X-IGIT-Seq-Start"
	seqEndHeader      = "X-IGIT-Seq-End"
)

type authGuard struct {
	token string
	seqFn func() uint64
}

type seqHeaderWriter struct {
	http.ResponseWriter
	startSeq    uint64
	seqFn       func() uint64
	wroteHeader bool
}

func (w *seqHeaderWriter) WriteHeader(statusCode int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.seqFn != nil {
			h := w.Header()
			h.Set(seqStartHeader, strconv.FormatUint(w.startSeq, 10))
			h.Set(seqEndHeader, strconv.FormatUint(w.seqFn(), 10))
		}
	}
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *seqHeaderWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func newAuthGuard() (*authGuard, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &authGuard{token: hex.EncodeToString(b)}, nil
}

func (a *authGuard) validToken(cand string) bool {
	if cand == "" || len(cand) != len(a.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cand), []byte(a.token)) == 1
}

// applySecurityHeaders 为所有本地 Web GUI 响应注入标准浏览器防攻击头。
// 允许同源媒体流（img/media/frame/object）用于原生图片/PDF/音视频预览，
// 但严格维持 frame-ancestors 'none' 与 script-src 'self' 防止跨站嵌入与脚本注入。
func applySecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; media-src 'self'; frame-src 'self'; object-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
}

// isLocalHost 拒绝非本机 Host 头，防止 DNS Rebinding 攻击。
func isLocalHost(host string) bool {
	h := host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		h = parsedHost
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// isAllowedOrigin 严格校验同源 Origin（含端口完全一致），阻止本机其他端口或外部站点跨站调用。
func isAllowedOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return false
		}
		if !isLocalHost(u.Host) {
			return false
		}
		if r.Host != "" && !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// isAllowedFetchSite 拒绝浏览器标记为跨站/同站异源的请求（仅放行空值、same-origin、none）。
func isAllowedFetchSite(r *http.Request) bool {
	site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	return site == "" || site == "same-origin" || site == "none"
}

// hasValidSession 仅允许请求头 X-IGIT-Token 或 HttpOnly SameSite=Strict Cookie 鉴权，API 路由禁用 ?token= 查询串。
func (a *authGuard) hasValidSession(r *http.Request) bool {
	if h := strings.TrimSpace(r.Header.Get(tokenHeaderName)); a.validToken(h) {
		return true
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && a.validToken(c.Value) {
		return true
	}
	return false
}

// handleEntryToken 在访问根页面携带 ?token=... 时校验并写入 HttpOnly Cookie，随后重定向剥离 URL 中的 token。
func (a *authGuard) handleEntryToken(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	rawTok := strings.TrimSpace(q.Get("token"))
	if rawTok == "" {
		return false
	}
	applySecurityHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	if !a.validToken(rawTok) {
		http.Error(w, "invalid session token", http.StatusForbidden)
		return true
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	q.Del("token")
	target := r.URL.Path
	if target == "" {
		target = "/"
	}
	if encoded := q.Encode(); encoded != "" {
		target += "?" + encoded
	}
	http.Redirect(w, r, target, http.StatusFound)
	return true
}

func (a *authGuard) protectAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		applySecurityHeaders(w)
		if !isLocalHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodOptions {
			http.Error(w, "forbidden preflight", http.StatusForbidden)
			return
		}
		if !isAllowedFetchSite(r) || !isAllowedOrigin(r) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if !a.hasValidSession(r) {
			writeJSONError(w, http.StatusUnauthorized, "未授权会话，请通过 igit gui 重新打开")
			return
		}
		if a.seqFn != nil && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			sw := &seqHeaderWriter{
				ResponseWriter: w,
				startSeq:       a.seqFn(),
				seqFn:          a.seqFn,
			}
			next(sw, r)
			return
		}
		next(w, r)
	}
}
