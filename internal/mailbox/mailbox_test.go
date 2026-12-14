package mailbox

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/secure"
	"aegis/internal/transport"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	_ "github.com/mattn/go-sqlite3"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestMailboxOverQUIC(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	local := func() host.Host {
		h, err := transport.New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
		check(t, err)
		t.Cleanup(func() { h.Close() })
		return h
	}
	open := func() *sql.DB {
		db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "local.db"))
		check(t, err)
		t.Cleanup(func() { db.Close() })
		return db
	}
	server, alice, bob := local(), local(), local()
	db := open()
	check(t, Serve(ctx, server, db))
	info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}
	check(t, alice.Connect(ctx, info))
	a, err := secure.New(open(), alice.ID().String())
	check(t, err)
	b, err := secure.New(open(), bob.ID().String())
	check(t, err)
	offer, err := b.Offer()
	check(t, err)
	first, err := a.Initiate(bob.ID().String(), offer)
	check(t, err)
	reply, err := b.Accept(alice.ID().String(), first)
	check(t, err)
	check(t, a.Confirm(bob.ID().String(), reply))
	makeMail := func() secure.Envelope {
		env, err := a.Encrypt(bob.ID().String(), "offline message", time.Now().Unix()+600)
		check(t, err)
		return env
	}
	count := func(want int) {
		t.Helper()
		var n int
		check(t, db.QueryRow("SELECT count(*) FROM mailbox").Scan(&n))
		if n != want {
			t.Fatalf("mailbox count %d, want %d", n, want)
		}
	}
	put := func(e secure.Envelope) error { return Put(ctx, alice, server.ID(), e) }
	env := makeMail()
	bad := env
	bad.From = server.ID().String()
	if put(bad) == nil {
		t.Fatal("accepted forged sender")
	}
	bad = env
	bad.Expires = 0
	if put(bad) == nil {
		t.Fatal("accepted expired mail")
	}
	count(0)

	// Bob has not connected. A repeated PUT must preserve the original mail.
	check(t, put(env))
	check(t, put(env))
	bad = env
	bad.Cipher = []byte("corrupt")
	if put(bad) == nil {
		t.Fatal("overwrote first delivery")
	}
	count(1)
	var seq int64
	var stored []byte
	check(t, db.QueryRow("SELECT seq,cipher FROM mailbox").Scan(&seq, &stored))
	if !bytes.Equal(stored, env.Cipher) || bytes.Contains(stored, []byte("offline message")) {
		t.Fatal("expected opaque envelope")
	}
	if _, err = call(ctx, alice, server.ID(), request{Op: "ack", Ack: []int64{seq}}); err == nil {
		t.Fatal("sender acknowledged recipient's mail")
	}
	if items, err := call(ctx, alice, server.ID(), request{Op: "pull"}); err != nil || len(items) > 0 {
		t.Fatal("sender read recipient's mail")
	}
	count(1)

	// Simulate a lost ACK after Bob commits the first copy.
	check(t, bob.Connect(ctx, info))
	items, err := call(ctx, bob, server.ID(), request{Op: "pull"})
	check(t, err)
	if len(items) != 1 {
		t.Fatal("mail missing")
	}
	if fresh, err := b.Receive(items[0].Envelope); err != nil || !fresh {
		t.Fatal("could not decrypt first delivery")
	}
	count(1)
	n, err := Pull(ctx, bob, server.ID(), b.Receive)
	check(t, err)
	if n != 0 {
		t.Fatal("double delivery after lost ACK")
	}
	count(0)

	// Keep failed deliveries for retry, without blocking a good envelope.
	bad = makeMail()
	bad.Cipher = []byte("malformed")
	check(t, put(bad))
	check(t, put(makeMail()))
	n, err = Pull(ctx, bob, server.ID(), b.Receive)
	if n != 1 || err == nil {
		t.Fatal("invalid mail blocked valid delivery or was acknowledged")
	}
	count(1)
	history, err := b.History()
	check(t, err)
	if len(history) != 2 {
		t.Fatal("unexpected number of received messages")
	}

	_, err = db.Exec("UPDATE mailbox SET expires=?", time.Now().Unix())
	check(t, err)
	n, err = Pull(ctx, bob, server.ID(), b.Receive)
	check(t, err)
	if n != 0 {
		t.Fatal("expired mail delivered")
	}
	check(t, purge(db))
	count(0)
}
