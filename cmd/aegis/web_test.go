package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aegis/internal/secure"
	"github.com/libp2p/go-libp2p/core/peer"
)

const webAddr = "127.0.0.1:8123"
const origin = "http://" + webAddr

func TestWebAccess(t *testing.T) {
	h := testNode(t).webHandler(webAddr, "test")
	for _, tc := range []struct {
		method, path, host, source, auth string
		want                             int
	}{
		{"GET", "/", webAddr, "", "", 200},
		{"GET", "/zh", webAddr, "", "", 200},
		{"GET", "/icon.svg", webAddr, "", "", 200},
		{"GET", "/api/state", webAddr, "", "", 401},
		{"GET", "/api/state", webAddr, "", "Bearer wrong", 401},
		{"GET", "/api/state", "example.invalid", "", "Bearer test", 403},
		{"GET", "/api/state", webAddr, "https://example.invalid", "Bearer test", 403},
		{"GET", "/api/invite", webAddr, "", "Bearer test", 405},
		{"POST", "/api/invite", webAddr, "", "Bearer test", 403},
		{"POST", "/api/invite", webAddr, "null", "Bearer test", 403},
		{"POST", "/api/invite", webAddr, origin, "", 401},
		{"POST", "/api/invite", webAddr, "https://example.invalid", "Bearer test", 403},
		{"POST", "/api/pair", webAddr, origin, "Bearer test", 415},
		{"GET", "/api/alias", webAddr, "", "Bearer test", 405},
		{"POST", "/api/alias", webAddr, origin, "", 401},
		{"POST", "/api/alias", webAddr, "https://example.invalid", "Bearer test", 403},
		{"POST", "/api/alias", webAddr, origin, "Bearer test", 415},
	} {
		req := httptest.NewRequest(tc.method, origin+tc.path, nil)
		req.Host = tc.host
		req.Header.Set("Origin", tc.source)
		req.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s %s got %d want %d", tc.method, tc.path, w.Code, tc.want)
		}
		if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatal("missing security headers")
		}
		if tc.path == "/" && (!strings.Contains(w.Body.String(), `<html lang="en">`) || !strings.Contains(w.Body.String(), "Create Invite")) {
			t.Fatal("root route did not serve English UI")
		}
		if tc.path == "/zh" && (!strings.Contains(w.Body.String(), `<html lang="zh-CN">`) || !strings.Contains(w.Body.String(), "生成邀请码")) {
			t.Fatal("/zh route did not serve Chinese UI")
		}
	}
}

func webRequest(t *testing.T, h http.Handler, path, media string, body []byte, want int) []byte {
	t.Helper()
	method := http.MethodPost
	if path == "state" {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, origin+"/api/"+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", media)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s got %d want %d", path, w.Code, want)
	}
	return w.Body.Bytes()
}

func TestWebPairByCode(t *testing.T) {
	a, b := testNode(t), testNode(t)
	if err := a.h.Connect(t.Context(), peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, origin+"/api/invite", nil)
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	b.webHandler(webAddr, "test").ServeHTTP(w, req)
	code := w.Header().Get("X-Aegis-Invite")
	if w.Code != http.StatusOK || code == "" {
		t.Fatalf("missing invitation code, status %d", w.Code)
	}
	alice := a.webHandler(webAddr, "test")
	reply := webRequest(t, alice, "pair", "text/plain", []byte(code), 200)
	var paired struct{ ID string }
	if json.Unmarshal(reply, &paired) != nil || paired.ID != b.h.ID().String() {
		t.Fatal("wrong pairing identity")
	}
	// The code and PNG represent the same single-use invitation.
	webRequest(t, alice, "pair", "image/png", w.Body.Bytes(), 422)
}

func TestWebPairAndSend(t *testing.T) {
	a, b := testNode(t), testNode(t)
	if err := a.h.Connect(t.Context(), peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	alice, bob := a.webHandler(webAddr, "test"), b.webHandler(webAddr, "test")
	state := webRequest(t, alice, "state", "", nil, 200)
	if !bytes.Contains(state, []byte(`"contacts":[]`)) || !bytes.Contains(state, []byte(`"messages":[]`)) {
		t.Fatal("empty state requires arrays")
	}
	webRequest(t, alice, "pair", "image/png", []byte("/tmp/fake.png"), 422)
	webRequest(t, alice, "pair", "text/plain", []byte("aegis:1:invalid:code"), 422)
	webRequest(t, alice, "pair", "image/png", make([]byte, maxQRSize+1), 413)
	webRequest(t, alice, "send", "application/json", []byte("{}"), 400)
	data := webRequest(t, bob, "invite", "", nil, 200)
	reply := webRequest(t, alice, "pair", "image/png", data, 200)
	var paired struct{ ID string }
	if json.Unmarshal(reply, &paired) != nil || paired.ID != b.h.ID().String() {
		t.Fatal("wrong pairing identity")
	}
	webRequest(t, alice, "pair", "image/png", data, 422)
	for _, tc := range []struct {
		sender, receiver http.Handler
		to               string
	}{
		{alice, bob, b.h.ID().String()}, {bob, alice, a.h.ID().String()},
	} {
		text := "你好\n<test>"
		payload, _ := json.Marshal(map[string]string{"to": tc.to, "text": text})
		reply = webRequest(t, tc.sender, "send", "application/json", payload, 200)
		if !bytes.Contains(reply, []byte("/quic-v1")) {
			t.Fatal("missing direct acknowledgment")
		}
		webRequest(t, tc.receiver, "sync", "", nil, 200)
		var result struct {
			ID              string
			Contacts, Peers []string
			Messages        []secure.Message
		}
		state = webRequest(t, tc.receiver, "state", "", nil, 200)
		if json.Unmarshal(state, &result) != nil || result.ID != tc.to || len(result.Contacts) != 1 || len(result.Peers) != 1 || len(result.Messages) == 0 {
			t.Fatal("incomplete state")
		}
		msg := result.Messages[len(result.Messages)-1]
		if msg.Text != text || msg.To != tc.to || msg.From != result.Contacts[0] {
			t.Fatal("incorrect received message")
		}
	}
}

func TestWebLocalAlias(t *testing.T) {
	a, b := testNode(t), testNode(t)
	if err := a.h.Connect(t.Context(), peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	alice, bob := a.webHandler(webAddr, "test"), b.webHandler(webAddr, "test")
	id := b.h.ID().String()
	checkState := func(h http.Handler, contact, alias string) {
		t.Helper()
		var state struct {
			Contacts []string
			Aliases  map[string]string
		}
		if err := json.Unmarshal(webRequest(t, h, "state", "", nil, 200), &state); err != nil {
			t.Fatal(err)
		}
		if state.Aliases == nil || state.Contacts == nil {
			t.Fatal("expected aliases object and contacts array")
		}
		if contact == "" && len(state.Contacts) != 0 ||
			contact != "" && (len(state.Contacts) != 1 || state.Contacts[0] != contact) {
			t.Fatalf("unexpected contact IDs: %v", state.Contacts)
		}
		if alias == "" && len(state.Aliases) != 0 ||
			alias != "" && (len(state.Aliases) != 1 || state.Aliases[contact] != alias) {
			t.Fatalf("unexpected aliases: %v", state.Aliases)
		}
	}
	setAlias := func(alias string, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"id": id, "alias": alias})
		if err != nil {
			t.Fatal(err)
		}
		reply := webRequest(t, alice, "alias", "application/json; charset=utf-8", body, want)
		if want == 200 {
			var result struct{ OK bool }
			if json.Unmarshal(reply, &result) != nil || !result.OK {
				t.Fatalf("unexpected alias response: %s", reply)
			}
		}
	}

	checkState(alice, "", "")
	setAlias("not paired", 404)
	qr := webRequest(t, bob, "invite", "", nil, 200)
	webRequest(t, alice, "pair", "image/png", qr, 200)
	setAlias("小明 👋", 200)
	checkState(alice, id, "小明 👋")
	checkState(bob, a.h.ID().String(), "")

	for _, body := range []string{
		`{"id":"` + id + `"}`,
		`{"id":"` + id + `","alias":null}`,
		`{"id":"` + id + `","alias":123}`,
		`{"id":"` + id + `","alias":"` + "\xff" + `"}`,
		`{"alias":"missing ID"}`,
		`{"id":"invalid","alias":"wrong ID"}`,
		`{"id":`,
	} {
		webRequest(t, alice, "alias", "application/json", []byte(body), 400)
	}
	webRequest(t, alice, "alias", "application/json", make([]byte, 4097), 413)
	setAlias(strings.Repeat("字", 33), 400)
	setAlias("line\nbreak", 400)
	checkState(alice, id, "小明 👋")
	setAlias("Bob", 200)
	checkState(alice, id, "Bob")
	setAlias("", 200)
	checkState(alice, id, "")
}
