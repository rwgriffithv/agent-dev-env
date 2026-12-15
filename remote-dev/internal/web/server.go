// Package web is the browser-facing BFF: it owns login, cookies, CSRF,
// static assets, and the WebSocket terminal bridge. It talks to the auth
// adapter and the local PTY backend; it never talks to Docker.
package web

import (
	"bufio"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/config"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/opencode"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

var (
	assetVersionOnce  sync.Once
	assetVersionValue string
)

// assetVersion returns a short content hash of the embedded static assets. It is
// appended to asset URLs so a rebuilt binary busts browser and edge caches. The
// static files are served with a long max-age, so URLs must change when the
// bytes change.
func assetVersion() string {
	assetVersionOnce.Do(func() {
		digest := sha256.New()
		walkErr := fs.WalkDir(staticFS, "static", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, readErr := staticFS.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			_, _ = digest.Write([]byte(path))
			_, _ = digest.Write([]byte{0})
			_, _ = digest.Write(data)
			return nil
		})
		if walkErr != nil {
			// Embedded assets are compiled into the binary; a failed walk means
			// the asset tree is corrupt. Use a process-unique version so no
			// client keeps a stale cache instead of publishing a partial hash.
			assetVersionValue = fmt.Sprintf("invalid-%d", time.Now().UnixNano())
			return
		}
		assetVersionValue = hex.EncodeToString(digest.Sum(nil))[:12]
	})
	return assetVersionValue
}

const (
	maxLoginBodyBytes = 16 * 1024
	maxCSRFBodyBytes  = 4 * 1024
	// defaultLoginFailureDelay replaces the auth round trip for an unknown
	// username so the rejection does not return noticeably faster than a
	// wrong password.
	defaultLoginFailureDelay = 750 * time.Millisecond
)

// TerminalBackend is the port used by the web layer. The concrete
// implementation is the local PTY/tmux backend.
type TerminalBackend interface {
	Check() error
	Start(ctx context.Context, cols, rows uint16) (terminal.Session, error)
	ListWindows(ctx context.Context) ([]terminal.Window, error)
	SelectWindow(ctx context.Context, id string) error
	NewWindow(ctx context.Context) error
	KillSession(ctx context.Context) error
	PaneState(ctx context.Context) (terminal.PaneState, error)
	Scroll(ctx context.Context, pane terminal.PaneState, lines int) error
	CancelCopyMode(ctx context.Context, paneID string) error
	CancelCopyModeInSession(ctx context.Context) error
}

// Server wires the BFF dependencies.
type Server struct {
	Config             config.Config
	Auth               *identity.Client
	Sessions           *identity.SessionManager
	Terminal           TerminalBackend
	Voice              VoiceSource
	Skills             SkillSource
	CSRF               identity.CSRF
	Logger             *slog.Logger
	templates          *template.Template
	static             http.Handler
	hub                *terminalHub
	revalidateInterval time.Duration
	loginDelay         time.Duration
	voiceMu            sync.Mutex
	voiceCurrent       *voiceRegistration

	// paneMu serializes every tmux pane operation for the fixed session:
	// scrolls, key writes, copy-mode cleanup, tab changes, reset, startup, and
	// close. The generation and epoch fence old sockets and pre-tab scroll
	// frames.
	paneMu            sync.Mutex
	paneEpoch         atomic.Uint64
	sessionGeneration uint64
	panePollInterval  time.Duration
	currentController *scrollController
}

// New constructs the server. Cookie lifetime comes from the session response
// itself (the auth service's absolute expiry), so startup does not depend on a
// config read; Compose still orders startup after auth is healthy.
func New(cfg config.Config, logger *slog.Logger) (*Server, error) {
	client := identity.NewClient(cfg.AuthURL)
	opencodeClient := opencode.New(cfg.Workdir)

	templates, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	staticRoot, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, fmt.Errorf("mount static assets: %w", err)
	}
	return &Server{
		Config:             cfg,
		Auth:               client,
		Sessions:           &identity.SessionManager{Client: client, Username: cfg.Username},
		Terminal:           terminal.NewBackend(cfg.Workdir, cfg.TmuxSession),
		Voice:              opencodeClient,
		Skills:             opencodeClient,
		Logger:             logger,
		templates:          templates,
		static:             http.FileServer(http.FS(staticRoot)),
		hub:                &terminalHub{},
		revalidateInterval: defaultRevalidateInterval,
		loginDelay:         defaultLoginFailureDelay,
		panePollInterval:   defaultPanePollInterval,
	}, nil
}

// Handler returns the fully wrapped HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /{$}", s.terminalPage)
	mux.HandleFunc("GET /ws", s.terminalWS)
	mux.HandleFunc("GET /api/tabs", s.listTabs)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("POST /api/tabs/select", s.selectTab)
	mux.HandleFunc("POST /api/tabs/new", s.newTab)
	mux.HandleFunc("POST /api/session/reset", s.resetSession)
	mux.HandleFunc("GET /api/session/status", s.sessionStatus)
	mux.HandleFunc("GET /api/voice/stream", s.voiceStream)
	mux.HandleFunc("POST /api/speech/capability", s.speechCapability)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		cacheControl := "public, no-cache"
		if r.URL.Query().Get("v") == assetVersion() {
			cacheControl = "public, max-age=31536000, immutable"
		}
		s.static.ServeHTTP(&staticCacheWriter{ResponseWriter: w, cacheControl: cacheControl}, r)
	})))
	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		setSecurityHeaders(recorder)
		defer func() {
			if recovered := recover(); recovered != nil {
				s.Logger.Error("panic serving request", "method", r.Method, "path", r.URL.Path)
				if !recorder.wroteHeader {
					http.Error(recorder, "internal server error", http.StatusInternalServerError)
				}
			}
			level := slog.LevelInfo
			if strings.HasPrefix(r.URL.Path, "/static/") {
				level = slog.LevelDebug
			}
			s.Logger.Log(r.Context(), level, "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"duration_ms", time.Since(start).Milliseconds(),
				"client", ClientIP(r),
			)
		}()
		next.ServeHTTP(recorder, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(data)
}

// Unwrap exposes the original writer to http.ResponseController.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Hijack lets the WebSocket library take over the connection through the
// logging recorder.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijacking not supported")
	}
	return hijacker.Hijack()
}

// staticCacheWriter applies the cache policy from the version query only to a
// successful response. Missing or failed assets must never inherit immutable
// caching, or a transient 404 could be pinned in browsers and at the edge.
type staticCacheWriter struct {
	http.ResponseWriter
	cacheControl string
	wroteHeader  bool
}

func (w *staticCacheWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	if status >= http.StatusBadRequest {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", w.cacheControl)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *staticCacheWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *staticCacheWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	// Same-origin keeps the URL out of every cross-origin request while still
	// letting Chromium serialize a real Origin on form-navigation POSTs.
	// "no-referrer" makes Chromium send "Origin: null" for those POSTs, which
	// breaks the strict Origin check in allowOrigin.
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=()")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; media-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := s.templates.ExecuteTemplate(w, name, data); err != nil {
		s.Logger.Error("render template", "template", name, "err", err)
	}
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request, location string) {
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, payload any) {
	writeJSON(w, status, payload)
}

// ClientIP returns the real client address. This app is the edge-facing tier:
// Caddy passes Cloudflare's CF-Connecting-IP and strips client-supplied
// X-Client-IP / X-Forwarded-For, so only that header is read, and only from a
// private peer. It is validated as an IP literal. X-Client-IP is never read
// here; the app asserts it toward auth (see web-deploy-env/docs/client-ip.md).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(strings.TrimSpace(host))
	if peer == nil || !isPrivateAddress(peer) {
		return host
	}
	if raw := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); raw != "" {
		if asserted := net.ParseIP(raw); asserted != nil {
			return asserted.String()
		}
	}
	return peer.String()
}

func isPrivateAddress(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// allowOrigin enforces the configured public origin. It never trusts Host.
//
// Chromium serializes the Origin of a same-origin form-navigation POST as the
// literal string "null" when the page is served with Referrer-Policy:
// no-referrer. Browsers set Sec-Fetch-Site themselves and page script cannot
// override it, so a null origin is admitted only beside "Sec-Fetch-Site:
// same-origin". CSRF token checks still gate every form and JSON caller (a
// cross-site page can neither read the token nor set the __Host- cookie), and
// the WebSocket handshake still requires the configured Origin host plus a
// live session. A missing origin header fails closed.
func (s *Server) allowOrigin(r *http.Request) error {
	expected := "https://" + s.Config.Domain
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	switch origin {
	case expected:
		return nil
	case "null":
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "same-origin") {
			return nil
		}
		return fmt.Errorf("null origin without same-origin fetch metadata")
	case "":
		return fmt.Errorf("missing origin")
	default:
		return fmt.Errorf("origin not allowed")
	}
}
