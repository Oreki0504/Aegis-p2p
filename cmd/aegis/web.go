package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"aegis/internal/secure"

	"github.com/libp2p/go-libp2p/core/peer"
)

//go:embed web/*
var assets embed.FS

func (n *node) serveWeb(ctx context.Context, autoOpen bool, slot int, quitOnClose bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := listener.Addr().String()
	token := base64.RawURLEncoding.EncodeToString(randomCode())
	var onWindowClosed func()
	if quitOnClose {
		onWindowClosed = cancel
	}
	srv := &http.Server{
		Handler:           n.webHandlerWithLifecycle(addr, token, onWindowClosed),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: time.Minute,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	// A fragment is never sent to the HTTP server as part of the request URL.
	fmt.Printf("http://%s/#%s\n", addr, token)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	if autoOpen {
		entry := "/"
		if prefersChineseUI() {
			entry = "/zh"
		}
		openBrowserWindow(fmt.Sprintf("http://%s%s#%s", addr, entry, token), slot)
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(timeout); err != nil {
			return srv.Close()
		}
		return nil
	}
}

func (n *node) webHandler(addr, token string) http.Handler {
	return n.webHandlerWithLifecycle(addr, token, nil)
}

func (n *node) webHandlerWithLifecycle(addr, token string, onAllClosed func()) http.Handler {
	mux := http.NewServeMux()
	for path, file := range map[string]string{
		"/{$}": "index.html", "/zh": "zh.html", "/zh/{$}": "zh.html",
		"/style.css": "style.css", "/app.js": "app.js", "/icon.svg": "icon.svg",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, assets, "web/"+file)
		})
	}
	var activeWindows atomic.Int32
	var closeSeq atomic.Uint64
	mux.HandleFunc("GET /api/alive", func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, ": ok\n\n")
		_ = rc.Flush()
		activeWindows.Add(1)
		closeSeq.Add(1)
		defer func() {
			if activeWindows.Add(-1) <= 0 && onAllClosed != nil {
				seq := closeSeq.Add(1)
				time.AfterFunc(3500*time.Millisecond, func() {
					if activeWindows.Load() <= 0 && closeSeq.Load() == seq {
						onAllClosed()
					}
				})
			}
		}()
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
					return
				}
				_ = rc.Flush()
			}
		}
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		contacts, err := n.store.Contacts()
		if err != nil {
			http.Error(w, "Cannot read contacts", 500)
			return
		}
		aliases, err := n.store.Aliases()
		if err != nil {
			http.Error(w, "Cannot read aliases", 500)
			return
		}
		messages, err := n.store.History()
		if err != nil {
			http.Error(w, "Cannot read messages", 500)
			return
		}
		peers := []string{}
		for _, p := range n.h.Network().Peers() {
			peers = append(peers, p.String())
		}
		if contacts == nil {
			contacts = []string{}
		}
		if aliases == nil {
			aliases = map[string]string{}
		}
		if messages == nil {
			messages = []secure.Message{}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": n.h.ID().String(), "contacts": contacts, "aliases": aliases,
			"peers": peers, "messages": messages, "relay": n.wan.Status(),
		})
	})
	mux.HandleFunc("POST /api/alias", func(w http.ResponseWriter, r *http.Request) {
		data, ok := readBody(w, r, "application/json", 4<<10)
		if !ok {
			return
		}
		var req struct {
			ID    string
			Alias *string // Omitted and null values must never clear a saved alias.
		}
		if !utf8.Valid(data) || json.Unmarshal(data, &req) != nil || req.Alias == nil {
			http.Error(w, "Invalid alias request", http.StatusBadRequest)
			return
		}
		id, err := peer.Decode(req.ID)
		if err != nil || id.String() != req.ID {
			http.Error(w, "Invalid peer ID", http.StatusBadRequest)
			return
		}
		err = n.store.SetAlias(req.ID, *req.Alias)
		switch {
		case errors.Is(err, secure.ErrInvalidAlias):
			http.Error(w, "Invalid alias", http.StatusBadRequest)
		case errors.Is(err, secure.ErrUnknownContact):
			http.Error(w, "Unknown contact", http.StatusNotFound)
		case err != nil:
			http.Error(w, "Cannot save alias", http.StatusInternalServerError)
		default:
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		}
	})
	mux.HandleFunc("POST /api/invite", func(w http.ResponseWriter, r *http.Request) {
		var image bytes.Buffer
		code, err := n.writeInvitation(&image)
		if err != nil {
			http.Error(w, "Cannot create invitation", 500)
			return
		}
		w.Header().Set("X-Aegis-Invite", code)
		w.Header().Set("Content-Type", "image/png")
		image.WriteTo(w)
	})
	mux.HandleFunc("POST /api/pair", func(w http.ResponseWriter, r *http.Request) {
		media, _, mErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		var id string
		var err error
		if mErr == nil && media == "text/plain" {
			data, ok := readBody(w, r, "text/plain", 512)
			if !ok {
				return
			}
			id, err = n.pairCode(r.Context(), string(data))
		} else {
			data, ok := readBody(w, r, "image/png", maxQRSize)
			if !ok {
				return
			}
			id, err = n.pairQR(r.Context(), bytes.NewReader(data))
		}
		if err != nil {
			code := "handshake_failed"
			var problem *pairError
			if errors.As(err, &problem) {
				code = problem.code
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			json.NewEncoder(w).Encode(map[string]string{"error": code})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
	mux.HandleFunc("POST /api/send", func(w http.ResponseWriter, r *http.Request) {
		data, ok := readBody(w, r, "application/json", 128<<10)
		if !ok {
			return
		}
		var msg struct{ To, Text string }
		if json.Unmarshal(data, &msg) != nil || msg.To == "" || strings.TrimSpace(msg.Text) == "" || len(msg.Text) > 16<<10 {
			http.Error(w, "Invalid message", 400)
			return
		}
		via, err := n.send(r.Context(), msg.To, msg.Text)
		if err != nil {
			http.Error(w, "Cannot send message", 422)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"via": via})
	})
	mux.HandleFunc("POST /api/sync", func(w http.ResponseWriter, r *http.Request) {
		stats, err := n.synchronize(r.Context())
		if err != nil {
			http.Error(w, "Sync failed", 502)
			return
		}
		json.NewEncoder(w).Encode(stats)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		if r.Host != addr || (r.Method != http.MethodGet || r.Header.Get("Origin") != "") && r.Header.Get("Origin") != "http://"+addr {
			http.Error(w, "Forbidden origin", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
				http.Error(w, "Authentication required", 401)
				return
			}
			w.Header().Set("Content-Type", "application/json")
		}
		if r.URL.Path == "/api/alive" {
			mux.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func readBody(w http.ResponseWriter, r *http.Request, want string, limit int64) ([]byte, bool) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != want {
		http.Error(w, "Unsupported media type", 415)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		http.Error(w, "Payload too large", 413)
		return nil, false
	}
	if err != nil {
		http.Error(w, "Invalid request", 400)
		return nil, false
	}
	return data, true
}
