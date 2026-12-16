package main

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"aegis/internal/secure"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestRetryContinuesPastSlowPeer(t *testing.T) {
	src, slow, online := testNode(t), testNode(t), testNode(t)
	for _, dst := range []*node{slow, online} {
		if err := src.h.Connect(t.Context(), peer.AddrInfo{ID: dst.h.ID(), Addrs: dst.h.Addrs()}); err != nil {
			t.Fatal(err)
		}
		code, err := dst.writeInvitation(io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.pairCode(t.Context(), code); err != nil {
			t.Fatal(err)
		}
		if _, err := src.store.Encrypt(dst.h.ID().String(), "retry", time.Now().Unix()+120); err != nil {
			t.Fatal(err)
		}
	}

	// Model a peer that consumes the remaining time in each retry pass.
	interrupt := make(chan context.CancelFunc, 2)
	slow.h.SetStreamHandler(messageProtocol, func(s network.Stream) {
		defer s.Reset()
		var env secure.Envelope
		if json.NewDecoder(s).Decode(&env) == nil {
			select {
			case stop := <-interrupt:
				stop()
			case <-t.Context().Done():
			}
		}
	})
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		interrupt <- cancel
		_, _ = src.synchronize(ctx)
		cancel()
	}
	history, err := online.store.History()
	if err != nil || len(history) != 1 || history[0].Text != "retry" {
		t.Fatalf("a slow recipient blocked another recipient: %v, %v", history, err)
	}
	pending, err := src.store.Pending()
	if err != nil || len(pending) != 1 || pending[0].To != slow.h.ID().String() {
		t.Fatalf("expected only the unacknowledged message in the queue, got %d, %v", len(pending), err)
	}
}
