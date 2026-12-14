package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/p2p/protocol/holepunch"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"aegis/internal/mailbox"
	"aegis/internal/secure"
	"aegis/internal/transport"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

const messageProtocol = "/aegis/message/1"

type node struct {
	delivery sync.Mutex
	h        host.Host
	wan      *transport.WAN
	server   peer.AddrInfo
	store    *secure.Store
	inv      invitation
	ttl      time.Duration
}

func (n *node) open(ctx context.Context, id peer.ID, proto protocol.ID) (network.Stream, error) {
	var s network.Stream
	var err error
	if n.wan != nil {
		s, err = n.wan.Open(ctx, id, proto)
	} else {
		s, err = n.h.NewStream(ctx, id, proto)
	}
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
	case "sync":
		return n.synchronize(ctx)
	case "send":
		n.delivery.Lock()
		defer n.delivery.Unlock()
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
		return n.dispatch(ctx, env)
	default:
		return nil, errors.New("commands: id, peers, invite FILE.png, pair FILE.png, contacts, send PEER_ID TEXT, history, sync, quit")
	}
}

type traversalLog struct{}

func (traversalLog) Trace(event *holepunch.Event) {
	log.Printf("DCUtR %s remote=%s %+v", event.Type, event.Remote, event.Evt)
}

func run() error {
	infra := flag.String("infra", os.Getenv("AEGIS_INFRA"), "self-hosted server multiaddress ending in /p2p/ID")
	serve := flag.Bool("serve", false, "run rendezvous, circuit relay and mailbox services")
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
	var opts []libp2p.Option
	if *serve {
		if *infra != "" || *lan {
			return errors.New("server mode cannot join another server or use mDNS")
		}
		opts = append(opts, libp2p.ForceReachabilityPublic(), libp2p.EnableRelayService())
	} else if *infra != "" {
		opts = append(opts, libp2p.EnableHolePunching(holepunch.WithTracer(traversalLog{})))
	}
	h, err := transport.New(*listen, key, opts...)
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if *serve {
		transport.Serve(h)
		if err := mailbox.Serve(ctx, h, db); err != nil {
			return err
		}
		fmt.Println(h.ID())
		for _, addr := range h.Addrs() {
			log.Printf("infrastructure %s/p2p/%s", addr, h.ID())
		}
		stop, done := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer done()
		<-stop.Done()
		return nil
	}
	store, err := secure.New(db, h.ID().String())
	if err != nil {
		return err
	}
	n := &node{h: h, store: store, ttl: *ttl}
	h.SetStreamHandler(pairProtocol, n.accept)
	h.SetStreamHandler(messageProtocol, n.receive)
	if *infra != "" {
		server, err := peer.AddrInfoFromString(*infra)
		if err != nil {
			return err
		}
		n.server = *server
		n.wan, err = transport.Join(ctx, h, *server)
		if err != nil {
			return err
		}
	}
	if *lan {
		service, err := transport.Discover(ctx, h, func(id peer.ID) { log.Println("mDNS connected", id) })
		if err != nil {
			return err
		}
		defer service.Close()
	}
	fmt.Println(h.ID())
	stopped := make(chan struct{})
	go n.retry(ctx, stopped)
	defer func() { cancel(); <-stopped }()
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
