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

// isLocalHost 拒绝非本机 Host 头，防止 DNS Rebinding 攻击。
func isLocalHost(host string) bool {
	h := host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		h = parsedHost
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// isAllowedOrigin 校验写请求的 Origin / Referer，防止本机其他网页跨站调用。
func isAllowedOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return (u.Scheme == "http" || u.Scheme == "https") && isLocalHost(u.Host)
	}
	return true
}

func (a *authGuard) hasValidSession(r *http.Request) bool {
	if h := strings.TrimSpace(r.Header.Get(tokenHeaderName)); a.validToken(h) {
		return true
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && a.validToken(c.Value) {
		return true
	}
	if q := strings.TrimSpace(r.URL.Query().Get("token")); a.validToken(q) {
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
		if !isLocalHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !isAllowedOrigin(r) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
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
