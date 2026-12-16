package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
)

func BenchmarkQUICDirectVsRelay(b *testing.B) {
	ctx, cancel := context.WithTimeout(b.Context(), 60*time.Second)
	b.Cleanup(cancel)

	for _, mode := range []string{"DirectQUIC", "CircuitRelayV2"} {
		for _, sz := range []int{256, 4096, 16384} {
			b.Run(fmt.Sprintf("%s_%dB", mode, sz), func(b *testing.B) {
				local := func() host.Host {
					h, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
					if err != nil {
						b.Fatal(err)
					}
					b.Cleanup(func() { h.Close() })
					return h
				}
				server := local()
				Serve(server)
				r, err := relay.New(server, relay.WithInfiniteLimits())
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { r.Close() })
				info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}

				src := local()
				dst := local()
				const proto = "/aegis/bench/1.0.0"
				dst.SetStreamHandler(proto, func(s network.Stream) {
					defer s.Close()
					buf := make([]byte, sz)
					if _, err := io.ReadFull(s, buf); err == nil {
						_, _ = s.Write([]byte("OK"))
					}
				})
				w, err := Join(ctx, src, info)
				if err != nil {
					b.Fatal(err)
				}
				if mode == "DirectQUIC" {
					if _, err := Join(ctx, dst, info); err != nil {
						b.Fatal(err)
					}
				} else {
					if _, err := client.Reserve(ctx, dst, info); err != nil {
						b.Fatal(err)
					}
				}
				payload := bytes.Repeat([]byte("X"), sz)
				ack := make([]byte, 2)
				// Warm up connection before timing
				s0, err := w.Open(ctx, dst.ID(), proto)
				if err != nil {
					b.Fatal(err)
				}
				_, _ = s0.Write(payload)
				_, _ = io.ReadFull(s0, ack)
				s0.Close()

				b.SetBytes(int64(sz))
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					s, err := w.Open(ctx, dst.ID(), proto)
					if err != nil {
						b.Fatal(err)
					}
					if _, err := s.Write(payload); err != nil {
						s.Close()
						b.Fatal(err)
					}
					if _, err := io.ReadFull(s, ack); err != nil {
						s.Close()
						b.Fatal(err)
					}
					s.Close()
				}
			})
		}
	}
}
