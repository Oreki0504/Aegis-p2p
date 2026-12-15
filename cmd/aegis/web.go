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
	"time"

	"aegis/internal/secure"
)

//go:embed web/*
var assets embed.FS

func (n *node) serveWeb(ctx context.Context) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := listener.Addr().String()
	token := base64.RawURLEncoding.EncodeToString(randomCode())
	srv := &http.Server{
		Handler:           n.webHandler(addr, token),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: time.Minute,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	// A fragment is never sent to the HTTP server as part of the request URL.
	fmt.Printf("http://%s/#%s\n", addr, token)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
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
	mux := http.NewServeMux()
	for path, file := range map[string]string{"/{$}": "index.html", "/style.css": "style.css", "/app.js": "app.js"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, assets, "web/"+file)
		})
	}
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		contacts, err := n.store.Contacts()
		if err != nil {
			http.Error(w, "Cannot read contacts", 500)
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
		if messages == nil {
			messages = []secure.Message{}
		}
		json.NewEncoder(w).Encode(map[string]any{"id": n.h.ID().String(), "contacts": contacts, "peers": peers, "messages": messages})
	})
	mux.HandleFunc("POST /api/invite", func(w http.ResponseWriter, r *http.Request) {
		var image bytes.Buffer
		if err := n.writeInvitation(&image); err != nil {
			http.Error(w, "Cannot create invitation", 500)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		image.WriteTo(w)
	})
	mux.HandleFunc("POST /api/pair", func(w http.ResponseWriter, r *http.Request) {
		data, ok := readBody(w, r, "image/png", maxQRSize)
		if !ok {
			return
		}
		id, err := n.pairQR(r.Context(), bytes.NewReader(data))
		if err != nil {
			http.Error(w, "Pairing failed", 422)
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
