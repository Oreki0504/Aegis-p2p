package transport

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
)

func TestRendezvousAndRelay(t *testing.T) {
	local := func() host.Host {
		h, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { h.Close() })
		return h
	}
	server := local()
	Serve(server)
	r, err := relay.New(server)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	w, err := Join(ctx, local(), info)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"direct", "relay"} {
		t.Run(mode, func(t *testing.T) {
			dst := local()
			const proto = "/aegis/test/1.0.0"
			dst.SetStreamHandler(proto, func(s network.Stream) {
				defer s.Close()
				s.SetDeadline(time.Now().Add(3 * time.Second))
				io.WriteString(s, "ok")
			})
			if mode == "direct" {
				joinCtx, stop := context.WithCancel(ctx)
				defer stop()
				if _, err := Join(joinCtx, dst, info); err != nil {
					t.Fatal(err)
				}
				addr, err := w.query(ctx, dst.ID().String())
				if err != nil {
					t.Fatal(err)
				}
				if !addr.Equal(server.Network().ConnsToPeer(dst.ID())[0].RemoteMultiaddr()) {
					t.Fatalf("wrong observed address %v", addr)
				}
			} else {
				// A reservation without a registration leaves only the circuit path.
				if _, err := client.Reserve(ctx, dst, info); err != nil {
					t.Fatal(err)
				}
				if _, err := w.query(ctx, dst.ID().String()); err == nil {
					t.Fatal("unexpected registration")
				}
			}
			for range 2 {
				s, err := w.Open(ctx, dst.ID(), proto)
				if err != nil {
					t.Fatal(err)
				}
				s.SetDeadline(time.Now().Add(3 * time.Second))
				data, err := io.ReadAll(s)
				s.Close()
				if err != nil || string(data) != "ok" || s.Conn().Stat().Limited != (mode == "relay") {
					t.Fatalf("stream %s: %q, %v", s.Conn().RemoteMultiaddr(), data, err)
				}
			}
		})
	}
}
