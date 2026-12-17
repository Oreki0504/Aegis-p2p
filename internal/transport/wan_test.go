package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
	ma "github.com/multiformats/go-multiaddr"
)

func TestBackgroundRegistration(t *testing.T) {
	server, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	h, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}

	// No relay slots are offered. Rendezvous registration should still work,
	// and a slow response must not prevent the desktop UI from starting.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	server.SetStreamHandler(rendezvous, func(s network.Stream) {
		defer s.Close()
		s.SetDeadline(time.Now().Add(3 * time.Second))
		var target string
		if json.NewDecoder(s).Decode(&target) != nil || target != "" {
			return
		}
		started <- struct{}{}
		<-release
		json.NewEncoder(s).Encode(s.Conn().RemoteMultiaddr().String())
	})
	joined := make(chan *WAN, 1)
	go func() {
		w, _ := JoinBackground(ctx, h, info)
		joined <- w
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("registration failed without a relay slot")
	}
	select {
	case w := <-joined:
		if w.Status() != "connecting" {
			t.Fatalf("unexpected initial status: %s", w.Status())
		}
	case <-time.After(time.Second):
		t.Fatal("JoinBackground waited for the remote response")
	}
	info.Addrs = []ma.Multiaddr{ma.StringCast("/dns4/localhost/tcp/4200")}
	if _, err := JoinBackground(ctx, h, info); err == nil {
		t.Fatal("accepted an invalid server address")
	}
}

func TestWANRegistrationStatusAndMissingPeer(t *testing.T) {
	server, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	h, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	info := peer.AddrInfo{ID: server.ID(), Addrs: server.Addrs()}
	w, err := newWAN(h, info)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w.renew(ctx)
	if got := w.Status(); got != "unavailable" {
		t.Fatalf("a connection without relay or directory support reported %s", got)
	}
	Serve(server)
	w.renew(ctx)
	if got := w.Status(); got != "direct" {
		t.Fatalf("directory without relay slots reported %s", got)
	}
	r, err := relay.New(server)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w.renew(ctx)
	if got := w.Status(); got != "ready" {
		t.Fatalf("successful reservation reported %s", got)
	}
	absent, err := New("/ip4/127.0.0.1/udp/0/quic-v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer absent.Close()
	if _, err := w.Open(ctx, absent.ID(), "/test"); !errors.Is(err, ErrPeerUnregistered) {
		t.Fatalf("missing registration not distinguished from relay failure: %v", err)
	}
	if err := h.Network().ClosePeer(server.ID()); err != nil {
		t.Fatal(err)
	}
	if got := w.Status(); got != "unavailable" {
		t.Fatalf("closed circuit still reported %s", got)
	}
}

func TestServerAddresses(t *testing.T) {
	for _, tc := range []struct {
		address          string
		server, observed bool
	}{
		{"/ip4/127.0.0.1/udp/4200/quic-v1", true, true},
		{"/ip6/::1/udp/4200/quic-v1", true, true},
		{"/dns4/localhost/udp/4200/quic-v1", true, false},
		{"/dns4/localhost/tcp/4200", false, false},
		{"/dns4/localhost/udp/4200/quic-v1/p2p-circuit", false, false},
		{"/dnsaddr/localhost/udp/4200/quic-v1", false, false},
	} {
		addr := ma.StringCast(tc.address)
		if serverQUIC(addr) != tc.server || directQUIC(addr) != tc.observed {
			t.Errorf("unexpected address validation for %s", tc.address)
		}
	}
}

func TestRendezvousAndRelay(t *testing.T) {
	for _, protocol := range []string{"ip4", "dns4"} {
		t.Run(protocol, func(t *testing.T) { testRendezvousAndRelay(t, protocol) })
	}
}

func testRendezvousAndRelay(t *testing.T, protocol string) {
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
	if protocol == "dns4" {
		info.Addrs = []ma.Multiaddr{ma.StringCast(strings.Replace(info.Addrs[0].String(), "/ip4/127.0.0.1/", "/dns4/localhost/", 1))}
	}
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
