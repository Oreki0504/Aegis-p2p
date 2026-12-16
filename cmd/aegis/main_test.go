package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

func TestInfraSelection(t *testing.T) {
	t.Setenv("AEGIS_INFRA", "custom")
	if got := resolveInfra("", false, false); got != "custom" {
		t.Fatalf("environment override: %q", got)
	}
	if got := resolveInfra("override", true, false); got != "override" {
		t.Fatalf("flag override: %q", got)
	}
	if got := resolveInfra("", true, false); got != "" {
		t.Fatalf("explicit -infra= did not disable infrastructure: %q", got)
	}
	if got := resolveInfra("", false, true); got != "" {
		t.Fatalf("server inherited client infrastructure: %q", got)
	}
	t.Setenv("AEGIS_INFRA", "")
	if got := resolveInfra("", false, false); got != "" {
		t.Fatalf("empty environment variable did not disable infrastructure: %q", got)
	}
	if err := os.Unsetenv("AEGIS_INFRA"); err != nil {
		t.Fatal(err)
	}
	if got := resolveInfra("", false, true); got != "" {
		t.Fatalf("server tried to join built-in relay: %q", got)
	}
	addr := resolveInfra("", false, false)
	info, err := peer.AddrInfoFromString(addr)
	if err != nil || len(info.Addrs) != 1 || info.Addrs[0].String() != "/dns4/oreki0504.com/udp/4200/quic-v1" || info.ID.String() != "12D3KooWCfzWq8ZEXjAypCRrT5GDMeMV6sAwXpG1AGd8PFkuTFNR" {
		t.Fatalf("unexpected default relay: %q, %v", addr, err)
	}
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
	if err != nil || (runtime.GOOS != "windows" && file.Mode().Perm()&0077 != 0) {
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

func TestBusyPairingDoesNotConsumeInvitation(t *testing.T) {
	a, b := testNode(t), testNode(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := a.h.Connect(ctx, peer.AddrInfo{ID: b.h.ID(), Addrs: b.h.Addrs()}); err != nil {
		t.Fatal(err)
	}
	code, err := b.writeInvitation(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, busy := range []*node{a, b} {
		busy.pairing.Lock()
		_, err := a.pairCode(ctx, code)
		busy.pairing.Unlock()
		if err == nil {
			t.Fatal("allowed overlapping pairings")
		}
	}
	if _, err := a.pairCode(ctx, code); err != nil {
		t.Fatalf("retry after a busy peer: %v", err)
	}
}

func TestPairingRecoversLostConfirmation(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "original-inviter"
		if reverse {
			name = "reversed-roles"
		}
		t.Run(name, func(t *testing.T) {
			alice, bob := testNode(t), testNode(t)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			if err := alice.h.Connect(ctx, peer.AddrInfo{ID: bob.h.ID(), Addrs: bob.h.Addrs()}); err != nil {
				t.Fatal(err)
			}
			// The invitation owner committed the session, but the last frame
			// never reached the scanner. Discard it exactly at that boundary.
			offer, err := bob.store.Offer()
			if err != nil {
				t.Fatal(err)
			}
			first, err := alice.store.Initiate(bob.h.ID().String(), offer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bob.store.Accept(alice.h.ID().String(), first); err != nil {
				t.Fatal(err)
			}
			scanner, owner := alice, bob
			if reverse {
				scanner, owner = owner, scanner
			}
			code, err := owner.writeInvitation(io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := scanner.pairCode(ctx, code); err != nil {
				t.Fatalf("cannot recover missing confirmation: %v", err)
			}
			if _, err := scanner.pairCode(ctx, code); err == nil {
				t.Fatal("reused recovery invitation")
			}
			for _, ends := range [][2]*node{{alice, bob}, {bob, alice}} {
				via, err := ends[0].send(ctx, ends[1].h.ID().String(), "after recovery")
				if err != nil || via == "queued" {
					t.Fatalf("message after recovery: %q, %v", via, err)
				}
			}
		})
	}
}
