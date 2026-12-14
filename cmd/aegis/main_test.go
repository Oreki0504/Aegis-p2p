package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/secure"
	"aegis/internal/transport"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

func testNode(t *testing.T) *node {
	t.Helper()
	db, key, err := device(filepath.Join(t.TempDir(), "phone.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := transport.New("/ip4/127.0.0.1/udp/0/quic-v1", key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	store, err := secure.New(db, h.ID().String())
	if err != nil {
		t.Fatal(err)
	}
	n := &node{h: h, store: store, ttl: time.Hour}
	h.SetStreamHandler(pairProtocol, n.accept)
	h.SetStreamHandler(messageProtocol, n.receive)
	return n
}

func TestDevicePairAndSend(t *testing.T) {
	alice, bob := testNode(t), testNode(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := alice.h.Connect(ctx, peer.AddrInfo{ID: bob.h.ID(), Addrs: bob.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "code.png")
	if err := bob.invite(path); err != nil {
		t.Fatal(err)
	}
	if err := bob.invite(path); err == nil {
		t.Fatal("overwrote an existing image")
	}
	file, err := os.Stat(path)
	if err != nil || file.Mode().Perm()&0077 != 0 {
		t.Fatal("QR file is not private")
	}
	if _, err := alice.command(ctx, "send "+bob.h.ID().String()+" forbidden"); err == nil {
		t.Fatal("unpaired send")
	}
	id, err := alice.pair(ctx, path)
	if err != nil || id != bob.h.ID().String() {
		t.Fatal(id, err)
	}
	if _, err = alice.pair(ctx, path); err == nil {
		t.Fatal("invitation replay")
	}
	for _, ends := range [][2]*node{{alice, bob}, {bob, alice}} {
		src, dst := ends[0], ends[1]
		via, err := src.command(ctx, "send "+dst.h.ID().String()+" 你好, peer")
		if err != nil || via == "queued" || src.h.Network().Connectedness(dst.h.ID()) != network.Connected {
			t.Fatal(via, err)
		}
		history, err := dst.store.History()
		if err != nil || len(history) == 0 {
			t.Fatal(history, err)
		}
		msg := history[len(history)-1]
		if msg.Text != "你好, peer" || msg.From != src.h.ID().String() {
			t.Fatal("wrong authenticated content")
		}
	}
}

func TestExpiredInvitation(t *testing.T) {
	alice, bob := testNode(t), testNode(t)
	path := filepath.Join(t.TempDir(), "code.png")
	if err := bob.invite(path); err != nil {
		t.Fatal(err)
	}
	bob.inv.Lock()
	bob.inv.until = time.Now().Add(-time.Minute)
	bob.inv.Unlock()
	if err := alice.h.Connect(t.Context(), peer.AddrInfo{ID: bob.h.ID(), Addrs: bob.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.pair(t.Context(), path); err == nil {
		t.Fatal("expired QR accepted")
	}
}
