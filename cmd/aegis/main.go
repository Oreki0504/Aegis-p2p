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
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"aegis/internal/mailbox"
	"aegis/internal/secure"
	"aegis/internal/transport"

	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/libp2p/go-libp2p/p2p/protocol/holepunch"
)

const messageProtocol = "/aegis/message/1"

// DNS can change without changing the authenticated identity of the service.
const defaultInfra = "/dns4/oreki0504.com/udp/4200/quic-v1/p2p/12D3KooWCfzWq8ZEXjAypCRrT5GDMeMV6sAwXpG1AGd8PFkuTFNR"

type node struct {
	delivery  sync.Mutex
	syncPass  sync.Mutex
	nextRetry string
	pairing   sync.Mutex
	h         host.Host
	wan       *transport.WAN
	server    peer.AddrInfo
	store     *secure.Store
	inv       invitation
	ttl       time.Duration
}

func (n *node) open(ctx context.Context, id peer.ID, proto protocol.ID) (network.Stream, error) {
	var s network.Stream
	var err error
	if n.wan != nil && proto == pairProtocol {
		s, err = n.wan.OpenWithDiscovery(ctx, id, proto)
	} else if n.wan != nil {
		s, err = n.wan.Open(ctx, id, proto)
	} else {
		s, err = n.h.NewStream(ctx, id, proto)
	}
	if err == nil {
		deadline := time.Now().Add(15 * time.Second)
		if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
			deadline = end
		}
		s.SetDeadline(deadline)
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
		to, text, ok := strings.Cut(arg, " ")
		if !ok {
			return nil, errors.New("use send PEER_ID TEXT")
		}
		return n.send(ctx, to, text)
	default:
		return nil, errors.New("commands: id, peers, invite FILE.png, pair FILE.png, contacts, send PEER_ID TEXT, history, sync, quit")
	}
}

func (n *node) send(ctx context.Context, to, text string) (string, error) {
	n.delivery.Lock()
	defer n.delivery.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id, err := peer.Decode(to)
	if err != nil {
		return "", err
	}
	env, err := n.store.Encrypt(id.String(), text, time.Now().Add(n.ttl).Unix())
	if err != nil {
		return "", err
	}
	return n.dispatch(ctx, env)
}

type traversalLog struct{}

func (traversalLog) Trace(event *holepunch.Event) {
	log.Printf("DCUtR %s remote=%s %+v", event.Type, event.Remote, event.Evt)
}

var errDatabaseInUse = errors.New("database is already in use")

func lockDB(path string) (func(), error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// SQLite treats the part following '?' as DSN options, so a lock
	// derived from the full path would protect a different database.
	if strings.Contains(path, "?") {
		return nil, errors.New("database path cannot contain '?'")
	}
	// Existing symlinks must share the target database's lock.
	if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	unlock, err := tryLockFile(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("cannot lock %q: %w", path, err)
	}
	return unlock, nil
}

func selectAutoDB(dir string) (string, func(), int, error) {
	for i := 1; i <= 16; i++ {
		name := "aegis.db"
		if i > 1 {
			name = fmt.Sprintf("aegis-%d.db", i)
		}
		full := filepath.Join(dir, name)
		unlock, err := lockDB(full)
		if err == nil {
			return full, unlock, i, nil
		}
		if !errors.Is(err, errDatabaseInUse) {
			return "", nil, 0, err
		}
	}
	return "", nil, 0, errors.New("too many local Aegis instances running")
}

func isInteractiveLaunch() bool {
	if len(os.Args) != 1 {
		return false
	}
	fi, err := os.Stdin.Stat()
	if err != nil {
		// Explorer starts a Windows GUI executable without standard handles.
		return runtime.GOOS == "windows"
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func resolveInfra(value string, explicit, serve bool) string {
	if explicit || serve {
		return value
	}
	if addr, ok := os.LookupEnv("AEGIS_INFRA"); ok {
		return addr
	}
	return defaultInfra
}

func run() error {
	infra := flag.String("infra", "", "override AEGIS_INFRA or the built-in relay at oreki0504.com with a multiaddress ending in /p2p/ID; use -infra= for LAN only")
	web := flag.Bool("web", false, "serve a local browser interface instead of the terminal client")
	desktop := flag.Bool("desktop", false, "launch desktop app window with automatic multi-instance database and LAN discovery")
	noOpen := flag.Bool("no-open", false, "do not automatically launch a browser window in -web mode")
	cli := flag.Bool("cli", false, "force terminal JSON CLI mode when started without flags")
	serve := flag.Bool("serve", false, "run rendezvous, circuit relay and mailbox services")
	listen := flag.String("listen", "/ip4/0.0.0.0/udp/0/quic-v1", "QUIC listen multiaddress")
	path := flag.String("db", "aegis.db", "private SQLite device file")
	lan := flag.Bool("mdns", false, "discover devices on a trusted LAN")
	ttl := flag.Duration("ttl", 24*time.Hour, "outgoing message lifetime")
	flag.Parse()

	desktopMode := *desktop || (isInteractiveLaunch() && !*cli && hasDesktopGUI())
	if (*web || desktopMode) && *serve {
		return errors.New("-web and -desktop are only available in client mode")
	}
	if *ttl < time.Second || *ttl > 7*24*time.Hour {
		return errors.New("ttl must be between 1s and 168h")
	}

	explicitDB, explicitInfra := false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "db":
			explicitDB = true
		case "infra":
			explicitInfra = true
		}
	})
	*infra = resolveInfra(*infra, explicitInfra, *serve)
	autoSlot := 1
	var unlock func()
	var err error
	if desktopMode && !explicitDB {
		dataDir := "."
		if *desktop {
			dataDir = defaultDesktopDataDir()
		}
		*path, unlock, autoSlot, err = selectAutoDB(dataDir)
	} else {
		unlock, err = lockDB(*path)
	}
	if err != nil {
		return err
	}
	defer unlock()

	autoQuitOnClose := false
	if desktopMode {
		*web = true
		*lan = true
		autoQuitOnClose = *desktop || desktopOwnsProcess()
		if !autoQuitOnClose {
			log.Printf("Aegis desktop node #%d starting (database: %s, LAN mDNS enabled)", autoSlot, *path)
		}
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
		// Desktop and browser clients can begin LAN discovery immediately.
		// CLI scripts expect the first registration attempt before the ID.
		join := transport.Join
		if *web {
			join = transport.JoinBackground
		}
		n.wan, err = join(ctx, h, *server)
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
	stopped := make(chan struct{})
	go n.retry(ctx, stopped)
	defer func() { cancel(); <-stopped }()
	if *web {
		stop, done := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer done()
		return n.serveWeb(stop, !*noOpen, autoSlot, autoQuitOnClose)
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
	if !isInteractiveLaunch() {
		attachParentConsole()
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
