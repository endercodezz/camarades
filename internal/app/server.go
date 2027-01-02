package app

import (
	"camarades/internal/adapter/postgres"
	"camarades/internal/codex"
	"camarades/internal/release"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type gateway struct {
	geminiRefresh chan struct{}
	codexSlot     chan struct{}
	runCodex      func(context.Context, []byte, func(codex.Prompt) error) (codex.Result, error)
	// Token rotation must not wait for a device login holding codexSlot.
	refreshSlot chan struct{}
	renewCodex  func(context.Context, []byte) (codex.Result, error)
	db          *postgres.DB
	vault       cipher.AEAD
	client      *http.Client
	slots       chan struct{}
	active      concurrency
	logRate     windows[int]
	loginRate   windows[string]
	checkRate   windows[int]
	links       setupLinks
	linkRate    windows[int]
	redeemRate  windows[string]
	proxy       netip.Prefix
	bodyBytes   atomic.Int64
	release     *release.Checker
	// Panel sessions of administrators need a second factor.
	requireFactor bool
	// Login attempts per client address and minute; zero means loginsPerMinute.
	loginLimit int
}

func digest(s string) []byte { x := sha256.Sum256([]byte(s)); return x[:] }

// Options configure the gateway handler.
type Options struct {
	// Master encrypts provider keys and TOTP secrets.
	Master string
	// UI is the panel directory; empty disables the panel.
	UI      string
	Proxy   netip.Prefix
	Updates *release.Checker
	// PrivateProviders lists internal networks providers may use.
	PrivateProviders []netip.Prefix
}

func New(db *postgres.DB, o Options) http.Handler {
	dialer := providerDialer(o.PrivateProviders)
	return newHandler(db, o, true, &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: dialer.DialContext, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 5 * time.Minute}})
}

// newHandler builds the gateway. Production handlers require 2FA for
// administrator sessions and the strict login rate; tests may relax both.
func newHandler(db *postgres.DB, o Options, production bool, client *http.Client) http.Handler {
	ui := o.UI
	block, err := aes.NewCipher(digest(o.Master))
	if err != nil {
		panic(err)
	}
	vault, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	g := &gateway{proxy: o.Proxy, db: db, vault: vault, client: client, slots: make(chan struct{}, 64), codexSlot: make(chan struct{}, 1), runCodex: codex.Run, refreshSlot: make(chan struct{}, 1), renewCodex: codex.Renew, release: o.Updates, requireFactor: production}
	g.geminiRefresh = make(chan struct{}, 1)
	if !production {
		g.loginLimit = 1000
	}
	mux := http.NewServeMux()
	control := make(chan struct{}, 32)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if db.Ping(ctx) != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /auth/totp/{action}", g.factor)
	mux.HandleFunc("POST /auth/login", g.login)
	mux.HandleFunc("POST /auth/logout", g.logout)
	mux.HandleFunc("POST /auth/logout-others", g.logoutOthers)
	mux.HandleFunc("POST /auth/password", g.changePassword)
	mux.HandleFunc("GET /auth/gemini/callback", g.finishGemini)
	mux.HandleFunc("GET /me", g.me)
	mux.HandleFunc("POST /me/providers/check", g.checkOffer)
	mux.HandleFunc("POST /me/providers", g.offerProvider)
	mux.HandleFunc("PATCH /me/providers/{id}", g.replaceOffer)
	mux.HandleFunc("POST /me/chatgpt/{action}", g.offerChatGPT)
	mux.HandleFunc("POST /me/gemini/login", g.startGemini)
	mux.HandleFunc("POST /me/antigravity/login", g.antigravitySignIn)
	mux.HandleFunc("POST /me/antigravity/import", g.importAntigravity)
	mux.HandleFunc("DELETE /me/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		if kind := r.PathValue("kind"); kind != "providers" && kind != "chatgpt" && kind != "gemini" {
			fail(w, 404, "Unknown resource")
			return
		}
		g.withdraw(w, r)
	})
	api := http.NewServeMux()
	api.HandleFunc("GET /admin/state", g.state)
	api.HandleFunc("PATCH /admin/team/{id}", g.updateTeam)
	api.HandleFunc("POST /admin/team/{id}/reset", g.resetUsage)
	api.HandleFunc("POST /admin/accounts/{id}/unlock", g.unlockAccount)
	api.HandleFunc("DELETE /admin/accounts/{id}/sessions", g.revokeSessions)
	api.HandleFunc("POST /admin/chatgpt/login", g.chatgpt)
	api.HandleFunc("POST /admin/chatgpt/import", g.chatgpt)
	api.HandleFunc("POST /admin/chatgpt/{id}/refresh", g.chatgpt)
	api.HandleFunc("POST /admin/chatgpt/{id}/{decision}", g.decide)
	api.HandleFunc("POST /admin/gemini/client", g.saveGoogleClient)
	api.HandleFunc("POST /admin/gemini/login", g.startGemini)
	api.HandleFunc("POST /admin/antigravity/login", g.antigravitySignIn)
	api.HandleFunc("POST /admin/antigravity/import", g.importAntigravity)
	api.HandleFunc("POST /admin/gemini/{id}/{decision}", g.decide)
	api.HandleFunc("POST /admin/providers/check", g.checkProvider)
	api.HandleFunc("POST /admin/providers/{id}/models", g.providerModels)
	api.HandleFunc("POST /admin/providers/{id}/publish", g.publishModels)
	api.HandleFunc("POST /admin/providers/{id}/{decision}", g.decide)
	api.HandleFunc("DELETE /admin/chatgpt/{id}", g.deleteChatGPT)
	api.HandleFunc("PATCH /admin/chatgpt/{id}", g.toggleChatGPT)
	api.HandleFunc("POST /admin/{kind}", g.create)
	api.HandleFunc("PATCH /admin/{kind}/{id}", g.update)
	api.HandleFunc("DELETE /admin/{kind}/{id}", g.remove)
	mux.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		allowed, factor := g.sessionAdmin(r)
		if !allowed {
			fail(w, 401, "Administrator sign-in required")
			return
		}
		if g.requireFactor && !factor {
			fail(w, 403, "Two-factor authentication required")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/admin/antigravity/") {
			// The handlers set their own limits: a first sign-in takes longer.
			api.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/admin/chatgpt/") {
			r.Body = http.MaxBytesReader(w, r.Body, codex.MaxFile+1024)
			api.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		api.ServeHTTP(w, r.WithContext(ctx))
	})
	mux.HandleFunc("GET /v1/models", g.models)
	for _, path := range []string{"chat/completions", "responses", "messages", "embeddings", "messages/count_tokens"} {
		mux.HandleFunc("POST /v1/"+path, g.forward)
	}
	mux.HandleFunc("POST /connect/codes", g.createLink)
	mux.HandleFunc("POST /connect/exchange", g.redeemLink)
	mux.HandleFunc("GET /connect/{script}", connectScript)
	if ui != "" {
		fs := http.FileServerFS(os.DirFS(ui))
		mux.Handle("GET /assets/", fs)
		mux.Handle("GET /{$}", fs)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
		slots := control
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			slots = g.slots
		}
		if r.URL.Path == "/healthz" {
			mux.ServeHTTP(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			fail(w, 503, "Server busy")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func send(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func fail(w http.ResponseWriter, status int, msg string) {
	note(w, "%s", msg)
	send(w, status, map[string]any{"error": map[string]string{"message": msg, "type": http.StatusText(status)}})
}

func (g *gateway) member(w http.ResponseWriter, r *http.Request) int {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.Header.Get("Authorization") == "" {
		token = r.Header.Get("X-Api-Key")
	} else if token == r.Header.Get("Authorization") || r.Header.Get("X-Api-Key") != "" {
		token = ""
	}
	var id int
	if !strings.HasPrefix(token, "sk-cm-") || len(token) != 70 {
		fail(w, 401, "Invalid API key")
		return 0
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	err := g.db.QueryRow(ctx, "SELECT k.id FROM api_keys k LEFT JOIN accounts a ON a.id=k.account WHERE k.digest=$1 AND k.enabled AND (k.account IS NULL OR a.enabled)", digest(token)).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, 503, "Database unavailable")
		return 0
	}
	if err != nil {
		fail(w, 401, "Invalid API key")
		return 0
	}
	return id
}
