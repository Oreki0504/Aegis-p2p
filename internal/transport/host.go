package transport

import (
	"context"
	"time"

	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/discovery/mdns"
	quic "github.com/libp2p/go-libp2p/p2p/transport/quic"
)

func New(addr string, key crypto.PrivKey, opts ...libp2p.Option) (host.Host, error) {
	base := []libp2p.Option{libp2p.NoTransports, libp2p.Transport(quic.NewTransport), libp2p.ListenAddrStrings(addr)}
	if key != nil {
		base = append(base, libp2p.Identity(key))
	}
	return libp2p.New(append(base, opts...)...)
}

type discovery struct {
	ctx   context.Context
	h     host.Host
	found func(peer.ID)
}

func (d discovery) HandlePeerFound(info peer.AddrInfo) {
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()
	if d.h.Connect(ctx, info) == nil {
		d.found(info.ID)
	}
}

func Discover(ctx context.Context, h host.Host, found func(peer.ID)) (mdns.Service, error) {
	s := mdns.NewMdnsService(h, "_aegis-chat._udp", discovery{ctx, h, found})
	return s, s.Start()
}
