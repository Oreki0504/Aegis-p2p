package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aegis/internal/secure"
	"aegis/internal/transport"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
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

func expectPairError(t *testing.T, h http.Handler, media string, body []byte, want string) {
	t.Helper()
	reply := webRequest(t, h, "pair", media, body, http.StatusUnprocessableEntity)
	var result map[string]string
	if json.Unmarshal(reply, &result) != nil || len(result) != 1 || result["error"] != want {
		t.Fatalf("expected only pairing error %q, got %q", want, result["error"])
	}
}

func webInviteCode(t *testing.T, n *node) []byte {
	t.Helper()
	code, err := n.writeInvitation(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(code)
}

func TestWebPairInputAndDiscoveryErrors(t *testing.T) {
	a, b := testNode(t), testNode(t)
	alice := a.webHandler(webAddr, "test")
	var state struct{ Relay string }
	if json.Unmarshal(webRequest(t, alice, "state", "", nil, 200), &state) != nil || state.Relay != "off" {
		t.Fatal("a LAN-only node must report the relay as off")
	}
	bad := "aegis:1:" + b.h.ID().String() + ":" + strings.Repeat("!", 43)
	expectPairError(t, alice, "text/plain", []byte(bad), "invalid_invite")
	var large bytes.Buffer
	if err := png.Encode(&large, image.NewGray(image.Rect(0, 0, 2049, 1))); err != nil {
		t.Fatal(err)
	}
	expectPairError(t, alice, "image/png", large.Bytes(), "invalid_invite")
	expectPairError(t, alice, "text/plain", webInviteCode(t, a), "own_invite")

	// Neither mDNS nor a rendezvous server has supplied an address.
	code := webInviteCode(t, b)
	start := time.Now()
	expectPairError(t, alice, "text/plain", code, "lan_only")
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("LAN-only failure took %v without a known address", elapsed)
	}
}

func TestWebPairIncompatiblePeer(t *testing.T) {
	a, b := testNode(t), testNode(t)
	b.h.RemoveStreamHandler(pairProtocol)
	b.h.SetStreamHandler("/aegis/pair/1", b.accept)
	if err := a.h.Connect(t.Context(), peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	expectPairError(t, a.webHandler(webAddr, "test"), "text/plain", webInviteCode(t, b), "incompatible")
}

func TestWebPairThroughLateRelayReservation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	a, b := testNode(t), testNode(t)
	server, err := transport.New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	r, err := relay.New(server)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}
	// The first lookup and circuit attempt see no registration. The
	// inviter reserves on the second lookup. Neither side is given a
	// usable direct address, even after the directory catches up.
	var lookups atomic.Int32
	joined := make(chan *transport.WAN, 1)
	server.SetStreamHandler("/aegis/rendezvous/1.0.0", func(s network.Stream) {
		defer s.Close()
		var target string
		if json.NewDecoder(s).Decode(&target) != nil {
			return
		}
		address := ""
		if target == "" {
			address = s.Conn().RemoteMultiaddr().String()
		} else if count := lookups.Add(1); count >= 2 {
			if count == 2 {
				w, err := transport.Join(ctx, b.h, info)
				if err != nil || w.Status() != "ready" {
					t.Errorf("late reservation: %v, status %s", err, w.Status())
					return
				}
				joined <- w
			}
			address = "/ip4/127.0.0.1/udp/0/quic-v1"
		}
		json.NewEncoder(s).Encode(address)
	})
	a.wan, err = transport.Join(ctx, a.h, info)
	if err != nil {
		t.Fatal(err)
	}
	if a.wan.Status() != "ready" {
		t.Fatal("scanner did not reserve a circuit")
	}
	alice := a.webHandler(webAddr, "test")
	webRequest(t, alice, "pair", "text/plain", webInviteCode(t, b), 200)
	if lookups.Load() < 2 || a.h.Network().Connectedness(b.h.ID()) != network.Limited {
		t.Fatal("pairing did not recover over a relay")
	}
	b.wan = <-joined
	for _, ends := range [][2]*node{{a, b}, {b, a}} {
		via, err := ends[0].send(ctx, ends[1].h.ID().String(), "relay test")
		if err != nil || !strings.Contains(via, "p2p-circuit") {
			t.Fatalf("relay delivery: %q, %v", via, err)
		}
	}
}

func TestWebPairHandshakeErrors(t *testing.T) {
	a, b := testNode(t), testNode(t)
	if err := a.h.Connect(t.Context(), peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	alice, bob := a.webHandler(webAddr, "test"), b.webHandler(webAddr, "test")
	old := webInviteCode(t, b)
	expired := webInviteCode(t, b)
	expectPairError(t, alice, "text/plain", old, "rejected")
	b.inv.Lock()
	b.inv.until = time.Now().Add(-time.Minute)
	b.inv.Unlock()
	expectPairError(t, alice, "text/plain", expired, "rejected")

	code := webInviteCode(t, b)
	for _, busy := range []*node{a, b} {
		func() {
			busy.pairing.Lock()
			defer busy.pairing.Unlock()
			expectPairError(t, alice, "text/plain", code, "busy")
		}()
	}
	// Busy peers must leave the code usable. A fresh invitation after success
	// must never overwrite the existing session, even when roles are swapped.
	webRequest(t, alice, "pair", "text/plain", code, 200)
	expectPairError(t, alice, "text/plain", webInviteCode(t, b), "already_paired")
	expectPairError(t, bob, "text/plain", webInviteCode(t, a), "already_paired")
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
	expectPairError(t, alice, "image/png", []byte("/tmp/fake.png"), "invalid_invite")
	expectPairError(t, alice, "text/plain", []byte("aegis:1:invalid:code"), "invalid_invite")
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
