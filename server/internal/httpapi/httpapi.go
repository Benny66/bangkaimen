// Package httpapi 组装帮开门的 REST API、WebSocket 入口、头像静态目录与内嵌 H5。
//
// 路由采用显式分发而非 http.ServeMux，保证：
//   - /api/* 的错误响应始终是统一 JSON 信封；
//   - 其余 GET 未命中内嵌静态文件时回退到 H5 的 index.html；
//   - 头像目录只允许按英文名命名的单层文件，路径穿越与目录请求一律 404。
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bangkaimeng/pkg/protocol"
	"bangkaimeng/server/internal/auth"
	"bangkaimeng/server/internal/config"
	"bangkaimeng/server/internal/hub"
)

// Deps 是组装 HTTP 服务所需的依赖。
type Deps struct {
	Config config.Config
	Auth   *auth.Manager
	Hub    *hub.Hub
	// Web 是内嵌的 H5 静态资源文件系统（根目录为 index.html）。
	Web fs.FS
	// Now 可选，测试注入时间源（影响登录限流窗口）。
	Now func() time.Time
}

// Server 实现 http.Handler。
type Server struct {
	cfg          config.Config
	auth         *auth.Manager
	hub          *hub.Hub
	web          fs.FS
	now          func() time.Time
	loginLimiter *auth.Limiter
}

// avatarFilePattern 限制头像目录内只允许「英文名.扩展名」形式的单层文件名。
var avatarFilePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,23}\.[a-z0-9]{1,5}$`)

// New 校验依赖并创建 HTTP 服务。
func New(deps Deps) (*Server, error) {
	if deps.Auth == nil {
		return nil, errors.New("httpapi: Auth 不能为空")
	}
	if deps.Hub == nil {
		return nil, errors.New("httpapi: Hub 不能为空")
	}
	if deps.Web == nil {
		return nil, errors.New("httpapi: Web 不能为空")
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &Server{
		cfg:          deps.Config,
		auth:         deps.Auth,
		hub:          deps.Hub,
		web:          deps.Web,
		now:          now,
		loginLimiter: auth.NewLimiter(protocol.LoginRateLimit, protocol.LoginRateWindow, now),
	}, nil
}

// Handler 返回可挂到 http.Server 上的处理器。
func (s *Server) Handler() http.Handler {
	return s
}

// ServeHTTP 按路径分组分发请求。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := r.URL.Path

	switch {
	case path == "/healthz":
		s.handleHealthz(w, r)
	case path == "/ws":
		s.hub.ServeWS(w, r)
	case path == "/api" || strings.HasPrefix(path, "/api/"):
		s.handleAPI(w, r)
	case s.cfg.AvatarBaseIsLocal() && s.cfg.AvatarBaseURL != "/" &&
		(strings.HasPrefix(path, s.cfg.AvatarBaseURL) || path == strings.TrimSuffix(s.cfg.AvatarBaseURL, "/")):
		s.serveAvatar(w, r)
	case strings.HasPrefix(path, "/avatars/") || path == "/avatars":
		// 绝对头像地址模式或自定义头像路径下，本地 /avatars/ 不提供文件。
		http.NotFound(w, r)
	default:
		s.handleStatic(w, r)
	}
}

// ---- 健康检查 ----

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- API 路由 ----

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/auth/login":
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		s.handleLogin(w, r)
	case r.URL.Path == "/api/snapshot":
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		s.handleSnapshot(w, r)
	case r.URL.Path == "/api/requests":
		switch r.Method {
		case http.MethodGet:
			s.handleListRequests(w, r)
		case http.MethodPost:
			s.handleCreateRequest(w, r)
		default:
			methodNotAllowed(w)
		}
	case strings.HasPrefix(r.URL.Path, "/api/requests/"):
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		s.handleRequestAction(w, r)
	default:
		writeError(w, http.StatusNotFound, protocol.CodeInvalidRequest, "接口不存在")
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.loginLimiter.Allow(ip) {
		slog.Warn("登录请求被限流", "ip", ip)
		writeError(w, http.StatusTooManyRequests, protocol.CodeRateLimited, "登录尝试过于频繁，请稍后再试")
		return
	}

	var req protocol.LoginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name, err := protocol.NormalizeEnglishName(req.EnglishName)
	if err != nil {
		slog.Warn("登录失败", "reason", "英文名不合法")
		writeError(w, http.StatusBadRequest, protocol.CodeInvalidName, err.Error())
		return
	}
	if !s.auth.VerifyPassword(req.Password) {
		slog.Warn("登录失败", "english_name", name, "reason", "凭据不正确")
		writeError(w, http.StatusUnauthorized, protocol.CodeInvalidCredentials, "英文名或共用口令不正确")
		return
	}

	member, created, hubErr := s.hub.EnsureMember(name)
	if hubErr != nil {
		slog.Warn("登录失败", "english_name", name, "reason", "成员创建或查询失败")
		writeHubError(w, hubErr)
		return
	}
	token, expiresAt, err := s.auth.Issue(member.ID, member.EnglishName)
	if err != nil {
		slog.Error("签发登录令牌失败", "english_name", member.EnglishName, "err", err)
		writeError(w, http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
		return
	}
	slog.Info("登录成功", "english_name", member.EnglishName, "created", created)
	writeJSON(w, http.StatusOK, protocol.LoginResponse{
		Token:     token,
		ExpiresAt: expiresAt,
		Member:    member,
	})
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	snap, hubErr := s.hub.SnapshotFor(claims.MemberID)
	if hubErr != nil {
		writeHubError(w, hubErr)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

type requestsResponse struct {
	Requests []protocol.Request `json:"requests"`
}

func (s *Server) handleListRequests(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticate(w, r); !ok {
		return
	}
	limit := protocol.HistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, protocol.CodeInvalidRequest, "limit 参数不合法")
			return
		}
		limit = n
	}
	list, hubErr := s.hub.ListRecentRequests(limit)
	if hubErr != nil {
		writeHubError(w, hubErr)
		return
	}
	writeJSON(w, http.StatusOK, requestsResponse{Requests: list})
}

func (s *Server) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input protocol.CreateRequestInput
	if !decodeJSON(w, r, &input) {
		return
	}
	req, hubErr := s.hub.CreateRequest(claims.MemberID, input)
	if hubErr != nil {
		writeHubError(w, hubErr)
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleRequestAction(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/requests/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, protocol.CodeInvalidRequest, "接口不存在")
		return
	}
	id64, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || id64 == 0 {
		writeError(w, http.StatusNotFound, protocol.CodeRequestNotFound, "求助不存在")
		return
	}
	id := uint(id64)
	if uint64(id) != id64 {
		writeError(w, http.StatusNotFound, protocol.CodeRequestNotFound, "求助不存在")
		return
	}

	var req protocol.Request
	var hubErr *hub.Error
	switch parts[1] {
	case "accept":
		req, hubErr = s.hub.AcceptRequest(claims.MemberID, id)
	case "open":
		req, hubErr = s.hub.OpenRequest(claims.MemberID, id)
	case "cancel":
		req, hubErr = s.hub.CancelRequest(claims.MemberID, id)
	default:
		writeError(w, http.StatusNotFound, protocol.CodeInvalidRequest, "接口不存在")
		return
	}
	if hubErr != nil {
		writeHubError(w, hubErr)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

// ---- 鉴权与请求解析 ----

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (auth.Claims, bool) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeError(w, http.StatusUnauthorized, protocol.CodeUnauthorized, "请先登录")
		return auth.Claims{}, false
	}
	claims, err := s.auth.Verify(token)
	if err != nil || !s.hub.CheckMember(claims.MemberID, claims.EnglishName) {
		writeError(w, http.StatusUnauthorized, protocol.CodeUnauthorized, "登录已过期，请重新登录")
		return auth.Claims{}, false
	}
	return claims, true
}

func bearerToken(header string) string {
	fields := strings.Fields(strings.TrimSpace(header))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return ""
	}
	return fields[1]
}

// decodeJSON 限制请求体 64KB 并严格解析 JSON；失败时已写好错误响应并返回 false。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.ContentLength > protocol.MaxJSONBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge, "请求体过大（最大 64KB）")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge, "请求体过大（最大 64KB）")
			return false
		}
		writeError(w, http.StatusBadRequest, protocol.CodeInvalidRequest, "请求体格式不正确")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge, "请求体过大（最大 64KB）")
			return false
		}
		writeError(w, http.StatusBadRequest, protocol.CodeInvalidRequest, "请求体格式不正确")
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
			return first
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ---- 头像静态目录 ----

func (s *Server) serveAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	base := s.cfg.AvatarBaseURL
	rel := strings.TrimPrefix(r.URL.Path, base)
	if r.URL.Path == strings.TrimSuffix(base, "/") {
		rel = ""
	}
	// 只允许单层「英文名.扩展名」文件：空路径（目录）、编码后的 ../、斜杠、反斜杠都会被拒绝。
	if !avatarFilePattern.MatchString(rel) {
		http.NotFound(w, r)
		return
	}
	rootAbs, err := filepath.Abs(s.cfg.AvatarDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(rootAbs, rel)
	fullAbs, err := filepath.Abs(full)
	if err != nil || !strings.HasPrefix(fullAbs, rootAbs+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Lstat(fullAbs)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(fullAbs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, rel, info.ModTime(), f)
}

// ---- 内嵌 H5 静态资源与 SPA 回退 ----

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel != "" && fs.ValidPath(rel) {
		if info, err := fs.Stat(s.web, rel); err == nil && info.Mode().IsRegular() {
			f, err := s.web.Open(rel)
			if err == nil {
				defer f.Close()
				serveFSFile(w, r, rel, info.ModTime(), f)
				return
			}
		}
	}
	s.serveIndex(w, r)
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	f, err := s.web.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	serveFSFile(w, r, "index.html", info.ModTime(), f)
}

func serveFSFile(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, f fs.File) {
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "读取静态资源失败", http.StatusInternalServerError)
			return
		}
		rs = bytes.NewReader(data)
	}
	http.ServeContent(w, r, name, modTime, rs)
}

// ---- 响应辅助 ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("写入 JSON 响应失败", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	if code == "" {
		code = protocol.CodeInternal
	}
	if strings.TrimSpace(message) == "" {
		message = "服务暂时不可用"
	}
	writeJSON(w, status, protocol.ErrorResponse{Error: protocol.ErrorBody{Code: code, Message: message}})
}

func writeHubError(w http.ResponseWriter, e *hub.Error) {
	if e == nil {
		writeError(w, http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
		return
	}
	status := e.Status
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	writeError(w, status, e.Code, e.Message)
}

func methodNotAllowed(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, protocol.CodeInvalidRequest, "请求方法不支持")
}
