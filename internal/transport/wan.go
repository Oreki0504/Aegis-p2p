package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	ma "github.com/multiformats/go-multiaddr"
)

const rendezvous protocol.ID = "/aegis/rendezvous/1.0.0"

func directQUIC(a ma.Multiaddr) bool {
	return len(a) == 3 && (a[0].Protocol().Code == ma.P_IP4 || a[0].Protocol().Code == ma.P_IP6) &&
		a[1].Protocol().Code == ma.P_UDP && a[2].Protocol().Code == ma.P_QUIC_V1
}

// Only locally configured infrastructure may use DNS. A rendezvous reply
// must be an observed IP endpoint, never a hostname chosen by a remote peer.
func serverQUIC(a ma.Multiaddr) bool {
	return directQUIC(a) || (len(a) == 3 && a[0].Protocol().Code == ma.P_DNS4 &&
		a[1].Protocol().Code == ma.P_UDP && a[2].Protocol().Code == ma.P_QUIC_V1)
}

// Serve accepts an empty string to register, or a peer ID to look up.
// Only the authenticated connection provides a registration's identity and address.
func Serve(h host.Host) {
	type entry struct {
		address string
		expires time.Time
	}
	var mu sync.Mutex
	peers := make(map[peer.ID]entry)
	h.SetStreamHandler(rendezvous, func(s network.Stream) {
		defer s.Close()
		s.SetDeadline(time.Now().Add(5 * time.Second))
		var target string
		c := s.Conn()
		if !directQUIC(c.RemoteMultiaddr()) || json.NewDecoder(io.LimitReader(s, 512)).Decode(&target) != nil {
			s.Reset()
			return
		}
		var address string
		mu.Lock()
		now := time.Now()
		if target == "" {
			for id, p := range peers {
				if !p.expires.After(now) {
					delete(peers, id)
				}
			}
			address = c.RemoteMultiaddr().String()
			peers[c.RemotePeer()] = entry{address, now.Add(time.Minute)}
		} else if id, err := peer.Decode(target); err == nil {
			if p := peers[id]; p.expires.After(now) {
				address = p.address
			}
		}
		mu.Unlock()
		json.NewEncoder(s).Encode(address)
	})
}

type WAN struct {
	h       host.Host
	server  peer.AddrInfo
	circuit ma.Multiaddr
}

// Join waits for the first registration attempt, then retries in the background.
func Join(ctx context.Context, h host.Host, server peer.AddrInfo) (*WAN, error) {
	w, err := newWAN(h, server)
	if err != nil {
		return nil, err
	}
	next := w.renew(ctx)
	go w.maintain(ctx, next)
	return w, nil
}

// JoinBackground validates the configuration synchronously but never waits for
// the network. Cancel ctx before closing h to stop the renewal loop.
func JoinBackground(ctx context.Context, h host.Host, server peer.AddrInfo) (*WAN, error) {
	w, err := newWAN(h, server)
	if err != nil {
		return nil, err
	}
	go func() { w.maintain(ctx, w.renew(ctx)) }()
	return w, nil
}

func newWAN(h host.Host, server peer.AddrInfo) (*WAN, error) {
	if server.ID == "" || server.ID == h.ID() || len(server.Addrs) == 0 {
		return nil, errors.New("expected a remote rendezvous address")
	}
	for _, addr := range server.Addrs {
		if !serverQUIC(addr) {
			return nil, errors.New("expected an IP or DNS4 address over UDP/QUIC-v1")
		}
	}
	suffix, err := ma.NewMultiaddr("/p2p/" + server.ID.String() + "/p2p-circuit")
	if err != nil {
		return nil, err
	}
	return &WAN{h, server, server.Addrs[0].Encapsulate(suffix)}, nil
}

func (w *WAN) maintain(ctx context.Context, next time.Time) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if !now.Before(next) || w.h.Network().Connectedness(w.server.ID) != network.Connected {
				next = w.renew(ctx)
			}
		}
	}
}

func (w *WAN) renew(ctx context.Context) time.Time {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reservation, err := client.Reserve(ctx, w.h, w.server)
	// A full relay may still provide rendezvous for direct QUIC.
	if err == nil || w.h.Network().Connectedness(w.server.ID) == network.Connected {
		_, registerErr := w.query(ctx, "")
		if registerErr == nil && err != nil {
			log.Printf("relay unavailable, registered for direct connections: %v", err)
			return time.Now().Add(20 * time.Second)
		}
		err = registerErr
	}
	if err != nil {
		log.Printf("rendezvous/relay unavailable, retrying: %v", err)
		return time.Time{}
	}
	return time.Now().Add(min(20*time.Second, time.Until(reservation.Expiration)/2))
}

func (w *WAN) query(ctx context.Context, target string) (ma.Multiaddr, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	s, err := w.h.NewStream(ctx, w.server.ID, rendezvous)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	if err := json.NewEncoder(s).Encode(target); err != nil {
		return nil, err
	}
	var address string
	if err := json.NewDecoder(io.LimitReader(s, 512)).Decode(&address); err != nil {
		return nil, err
	}
	a, err := ma.NewMultiaddr(address)
	if err != nil || !directQUIC(a) {
		return nil, errors.New("no registered QUIC address")
	}
	return a, nil
}

// Open prefers existing direct connections, then a live circuit (libp2p
// handles upgrades). On a fresh dial, give direct QUIC a head start.
func (w *WAN) Open(ctx context.Context, id peer.ID, proto protocol.ID) (network.Stream, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	allow := network.WithAllowLimitedConn(ctx, "Aegis relay fallback")
	if s, err := w.h.NewStream(network.WithNoDial(allow, "reuse"), id, proto); err == nil {
		return s, nil
	}
	if addr, err := w.query(ctx, id.String()); err == nil {
		direct, stop := context.WithTimeout(network.WithForceDirectDial(ctx, "try observed QUIC endpoint"), 2*time.Second)
		err = w.h.Connect(direct, peer.AddrInfo{ID: id, Addrs: []ma.Multiaddr{addr}})
		stop()
		if err == nil {
			return w.h.NewStream(network.WithNoDial(ctx, "direct"), id, proto)
		}
	}
	if err := w.h.Connect(allow, peer.AddrInfo{ID: id, Addrs: []ma.Multiaddr{w.circuit}}); err != nil {
		return nil, err
	}
	return w.h.NewStream(network.WithNoDial(allow, "connected"), id, proto)
}
