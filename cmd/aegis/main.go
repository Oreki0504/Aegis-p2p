package main

import (
	"aegis/internal/transport"
	"bufio"
	"context"
	"fmt"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"log"
	"os"
	"time"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	h, e := transport.New(os.Args[1], nil)
	if e != nil {
		log.Fatal(e)
	}
	defer h.Close()
	const proto = "/aegis/probe/1"
	got := make(chan bool, 1)
	h.SetStreamHandler(proto, func(s network.Stream) {
		defer s.Close()
		s.SetDeadline(time.Now().Add(5 * time.Second))
		line, e := bufio.NewReader(s).ReadString('\n')
		if e == nil {
			fmt.Println("received", s.Conn().RemoteMultiaddr(), line)
			fmt.Fprintln(s, "ok")
			select {
			case got <- true:
			default:
			}
		}
	})
	sent := make(chan bool, 1)
	service, e := transport.Discover(ctx, h, func(id peer.ID) {
		s, e := h.NewStream(ctx, id, proto)
		if e != nil {
			return
		}
		defer s.Close()
		fmt.Println("discovered", id, s.Conn().RemoteMultiaddr())
		fmt.Fprintln(s, os.Args[2])
		if reply, _ := bufio.NewReader(s).ReadString('\n'); reply == "ok\n" {
			select {
			case sent <- true:
			default:
			}
		}
	})
	if e != nil {
		log.Fatal(e)
	}
	defer service.Close()
	for _, c := range []chan bool{sent, got} {
		select {
		case <-c:
		case <-ctx.Done():
			log.Fatal("exchange timed out")
		}
	}
	time.Sleep(time.Second)
}
