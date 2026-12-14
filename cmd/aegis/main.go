package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"aegis/internal/secure"
	"aegis/internal/transport"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

const messageProtocol = "/aegis/message/1"

type node struct {
	h     host.Host
	store *secure.Store
	inv   invitation
	ttl   time.Duration
}

func (n *node) open(ctx context.Context, id peer.ID, proto protocol.ID) (network.Stream, error) {
	s, err := n.h.NewStream(ctx, id, proto)
	if err == nil {
		s.SetDeadline(time.Now().Add(15 * time.Second))
	}
	return s, err
}

func (n *node) receive(s network.Stream) {
	defer s.Close()
	s.SetDeadline(time.Now().Add(15 * time.Second))
	var env secure.Envelope
	if json.NewDecoder(io.LimitReader(s, 256<<10)).Decode(&env) != nil || env.From != s.Conn().RemotePeer().String() || env.To != n.h.ID().String() {
		return
	}
	if _, err := n.store.Receive(env); err == nil {
		json.NewEncoder(s).Encode(env.ID)
	}
}

func (n *node) deliver(ctx context.Context, env secure.Envelope) (string, error) {
	id, err := peer.Decode(env.To)
	if err != nil {
		return "", err
	}
	s, err := n.open(ctx, id, messageProtocol)
	if err != nil {
		return "", err
	}
	defer s.Close()
	if err = json.NewEncoder(s).Encode(env); err != nil {
		return "", err
	}
	var ack string
	if json.NewDecoder(io.LimitReader(s, 256)).Decode(&ack) != nil || ack != env.ID {
		return "", errors.New("missing recipient acknowledgment")
	}
	return s.Conn().RemoteMultiaddr().String(), n.store.Ack(env.ID)
}

func (n *node) command(ctx context.Context, line string) (any, error) {
	op, arg, _ := strings.Cut(line, " ")
	switch op {
	case "id":
		return n.h.ID().String(), nil
	case "peers":
		return n.h.Network().Peers(), nil
	case "invite":
		return "QR valid for five minutes", n.invite(arg)
	case "pair":
		return n.pair(ctx, arg)
	case "contacts":
		return n.store.Contacts()
	case "history":
		return n.store.History()
	case "send":
		to, text, ok := strings.Cut(arg, " ")
		if !ok {
			return nil, errors.New("use send PEER_ID TEXT")
		}
		id, err := peer.Decode(to)
		if err != nil {
			return nil, err
		}
		env, err := n.store.Encrypt(id.String(), text, time.Now().Add(n.ttl).Unix())
		if err != nil {
			return nil, err
		}
		return n.deliver(ctx, env)
	default:
		return nil, errors.New("commands: id, peers, invite FILE.png, pair FILE.png, contacts, send PEER_ID TEXT, history, quit")
	}
}

func run() error {
	listen := flag.String("listen", "/ip4/0.0.0.0/udp/0/quic-v1", "QUIC listen multiaddress")
	path := flag.String("db", "aegis.db", "private SQLite device file")
	lan := flag.Bool("mdns", false, "discover devices on a trusted LAN")
	ttl := flag.Duration("ttl", 24*time.Hour, "outgoing message lifetime")
	flag.Parse()
	if *ttl < time.Second || *ttl > 7*24*time.Hour {
		return errors.New("ttl must be between 1s and 168h")
	}
	db, key, err := device(*path)
	if err != nil {
		return err
	}
	defer db.Close()
	h, err := transport.New(*listen, key)
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := secure.New(db, h.ID().String())
	if err != nil {
		return err
	}
	n := &node{h: h, store: store, ttl: *ttl}
	h.SetStreamHandler(pairProtocol, n.accept)
	h.SetStreamHandler(messageProtocol, n.receive)
	if *lan {
		service, err := transport.Discover(ctx, h, func(id peer.ID) { log.Println("mDNS connected", id) })
		if err != nil {
			return err
		}
		defer service.Close()
	}
	fmt.Println(h.ID())
	input := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for input.Scan() {
		line := strings.TrimSpace(input.Text())
		if line == "quit" {
			return nil
		}
		op, done := context.WithTimeout(ctx, 30*time.Second)
		data, err := n.command(op, line)
		done()
		if err != nil {
			out.Encode(map[string]string{"error": err.Error()})
		} else {
			out.Encode(map[string]any{"result": data})
		}
	}
	return input.Err()
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
