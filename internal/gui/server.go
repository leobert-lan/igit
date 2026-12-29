package gui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/util"
	"github.com/leobert-lan/igit/pkg/gittransport"
)

//go:embed web web/views web/components
var webAssets embed.FS

// Server 管理内嵌本地 Web GUI 的生命周期与路由。
type Server struct {
	svc        *service.Service
	auth       *authGuard
	hub        *sseHub
	httpSrv    *http.Server
	ln         net.Listener
	addr       string
	watchStop  context.CancelFunc
	unsub      func()
	closeOnce  sync.Once
	repoRoutes func(mux *http.ServeMux)
}

// New 创建 Web GUI 服务实例（尚未监听端口）。
func New(svc *service.Service) (*Server, error) {
	auth, err := newAuthGuard()
	if err != nil {
		return nil, err
	}
	if svc != nil {
		auth.seqFn = svc.StateSeq
	}
	s := &Server{
		svc:  svc,
		auth: auth,
		hub:  newSSEHub(),
	}
	return s, nil
}

// Token 返回当前会话认证 Token（供测试或 URL 组装使用）。
func (s *Server) Token() string { return s.auth.token }

// Addr 返回实际监听地址（如 127.0.0.1:54321）。
func (s *Server) Addr() string { return s.addr }

// URL 构造携带初始上下文与会话 Token 的可打开链接。
func (s *Server) URL(scopeExpr, grepQuery string, regex bool, repoID string) string {
	q := url.Values{}
	q.Set("token", s.auth.token)
	if strings.TrimSpace(scopeExpr) != "" && strings.TrimSpace(scopeExpr) != "/" {
		q.Set("scope", scopeExpr)
	}
	if strings.TrimSpace(grepQuery) != "" {
		q.Set("q", grepQuery)
	}
	if regex {
		q.Set("regex", "1")
	}
	if strings.TrimSpace(repoID) != "" {
		q.Set("repo", repoID)
	}
	return fmt.Sprintf("http://%s/?%s", s.addr, q.Encode())
}

// Handler 返回完整路由 Handler（便于 httptest 直接测试）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Workspace & Governance APIs
	mux.HandleFunc("/api/events", s.auth.protectAPI(s.handleEvents))
	mux.HandleFunc("/api/workspace", s.auth.protectAPI(s.handleWorkspace))
	mux.HandleFunc("/api/search", s.auth.protectAPI(s.handleSearch))
	mux.HandleFunc("/api/groups", s.auth.protectAPI(s.handleGroups))
	mux.HandleFunc("/api/groups/move", s.auth.protectAPI(s.handleGroupsMove))
	mux.HandleFunc("/api/groups/undo", s.auth.protectAPI(s.handleGroupsUndo))
	mux.HandleFunc("/api/tags", s.auth.protectAPI(s.handleGlobalTags))
	mux.HandleFunc("/api/dirs/hide", s.auth.protectAPI(s.handleDirRule("hide")))
	mux.HandleFunc("/api/dirs/unhide", s.auth.protectAPI(s.handleDirRule("unhide")))
	mux.HandleFunc("/api/dirs/fold", s.auth.protectAPI(s.handleDirRule("fold")))
	mux.HandleFunc("/api/dirs/unfold", s.auth.protectAPI(s.handleDirRule("unfold")))
	mux.HandleFunc("/api/scan", s.auth.protectAPI(s.handleScanStart))
	mux.HandleFunc("/api/scan/status", s.auth.protectAPI(s.handleScanStatus))

	// Phase 3 & 4 Repo / GitOps / Config / Vault & Share routes
	s.registerRepoRoutes(mux)
	s.registerGitOpsRoutes(mux)
	s.registerExtendedGitOpsRoutes(mux)
	s.registerConfigRoutes(mux)
	s.registerShareRoutes(mux)

	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		applySecurityHeaders(w)
		if !isLocalHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" && s.auth.handleEntryToken(w, r) {
			return
		}
		// 显式指定静态资源 MIME，避免 Windows 注册表被第三方软件篡改（如 .svg）后在 nosniff 下拒载
		switch strings.ToLower(path.Ext(r.URL.Path)) {
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		case ".ico":
			w.Header().Set("Content-Type", "image/x-icon")
		case ".png":
			w.Header().Set("Content-Type", "image/png")
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-store")
		fileServer.ServeHTTP(w, r)
	})

	return mux
}

// Start 在 127.0.0.1:<port> 启动本地服务（port <= 0 自动分配空闲端口）。
func (s *Server) Start(port int) (string, error) {
	bind := fmt.Sprintf("127.0.0.1:%d", port)
	if port <= 0 {
		bind = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		return "", err
	}
	s.ln = ln
	s.addr = ln.Addr().String()

	watchCtx, cancel := context.WithCancel(context.Background())
	s.watchStop = cancel
	s.unsub = s.svc.Subscribe(func(ev service.Event) {
		s.hub.publish(ev)
	})
	s.svc.StartWatcher(watchCtx)

	s.httpSrv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s.addr, nil
}

// Shutdown 优雅停止 HTTP 服务、SSE 与外部变更监听。
func (s *Server) Shutdown(ctx context.Context) error {
	var retErr error
	s.closeOnce.Do(func() {
		if s.watchStop != nil {
			s.watchStop()
		}
		if s.unsub != nil {
			s.unsub()
		}
		s.hub.closeAll()
		if s.httpSrv != nil {
			retErr = s.httpSrv.Shutdown(ctx)
		} else if s.ln != nil {
			retErr = s.ln.Close()
		}
	})
	return retErr
}

// OpenBrowser 跨平台唤起系统默认浏览器打开指定链接（仅允许 http:// 与 https:// 协议）。
func OpenBrowser(rawURL string) error {
	cleanURL, err := gittransport.ValidateExternalURL(rawURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", cleanURL)
	case "darwin":
		cmd = exec.Command("open", cleanURL)
	default:
		cmd = exec.Command("xdg-open", cleanURL)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Start()
}

// OpenDirInExplorer 跨平台在系统文件管理器中打开本地目录（拒绝 UNC 与非法路径）。
func OpenDirInExplorer(path string) error {
	cleanPath, err := gittransport.ValidateLocalDirPath(path)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", cleanPath)
	case "darwin":
		cmd = exec.Command("open", cleanPath)
	default:
		cmd = exec.Command("xdg-open", cleanPath)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Start()
}

// ValidateLocalFilePath 校验待在文件管理器中定位的本地普通文件路径（拒绝 UNC、控制字符、前导 - 与越界符号链接）。
func ValidateLocalFilePath(rawPath string) (string, error) {
	s := strings.TrimSpace(rawPath)
	if s == "" {
		return "", fmt.Errorf("文件路径不能为空")
	}
	if gittransport.HasControlChars(s) {
		return "", fmt.Errorf("文件路径不能包含控制字符")
	}
	if gittransport.IsUNCPath(s) {
		return "", fmt.Errorf("禁止访问 UNC 网络共享路径")
	}
	if strings.HasPrefix(s, "-") {
		return "", fmt.Errorf("文件路径不能以 - 开头")
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)
	if gittransport.IsUNCPath(clean) {
		return "", fmt.Errorf("禁止访问 UNC 网络共享路径")
	}
	fi, err := os.Stat(util.LongPath(clean))
	if err != nil {
		return "", fmt.Errorf("文件不存在: %s", clean)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("路径是目录而非文件: %s", clean)
	}
	if realPath, err := filepath.EvalSymlinks(clean); err == nil && gittransport.IsUNCPath(realPath) {
		return "", fmt.Errorf("禁止符号链接指向 UNC 网络共享路径")
	}
	return clean, nil
}

// RevealFileInExplorer 在系统文件管理器中定位并选中指定文件，绝不直接执行文件本身。
func RevealFileInExplorer(filePath string) error {
	cleanPath, err := ValidateLocalFilePath(filePath)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		// Windows explorer 的 /select, 参数遇到未引号包裹的逗号会拆参，含逗号时安全退回打开父目录。
		if strings.Contains(cleanPath, ",") {
			return OpenDirInExplorer(filepath.Dir(cleanPath))
		}
		cmd = exec.Command("explorer", "/select,", cleanPath)
	case "darwin":
		cmd = exec.Command("open", "-R", cleanPath)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(cleanPath))
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Start()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	return dec.Decode(dst)
}
