package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/makiuchi-d/gozxing"
	decoder "github.com/makiuchi-d/gozxing/qrcode"
	qr "github.com/skip2/go-qrcode"
)

const pairProtocol = "/aegis/pair/1"

type invitation struct {
	sync.Mutex
	token string
	until time.Time
}

func (n *node) invite(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return n.writeInvitation(f)
}

func (n *node) writeInvitation(f io.Writer) error {
	token := base64.RawURLEncoding.EncodeToString(randomCode())
	data, err := qr.Encode("aegis:1:"+n.h.ID().String()+":"+token, qr.Medium, 512)
	if err != nil {
		return err
	}
	n.inv.Lock()
	defer n.inv.Unlock()
	if _, err = f.Write(data); err != nil {
		return err
	}
	n.inv.token = token
	n.inv.until = time.Now().Add(5 * time.Minute)
	return nil
}

func randomCode() []byte { b := make([]byte, 32); rand.Read(b); return b }

const maxQRSize = 4 << 20

func scan(f io.ReadSeeker) (peer.ID, string, error) {
	config, err := png.DecodeConfig(io.LimitReader(f, maxQRSize))
	if err != nil || config.Width > 2048 || config.Height > 2048 {
		return "", "", errors.New("invalid or oversized QR image")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return "", "", err
	}
	img, err := png.Decode(io.LimitReader(f, maxQRSize))
	if err != nil {
		return "", "", err
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", "", err
	}
	result, err := decoder.NewQRCodeReader().Decode(bitmap, nil)
	if err != nil {
		return "", "", err
	}
	fields := strings.Split(result.GetText(), ":")
	if len(fields) != 4 || fields[0] != "aegis" || fields[1] != "1" || len(fields[3]) != 43 {
		return "", "", errors.New("invalid invitation")
	}
	id, err := peer.Decode(fields[2])
	return id, fields[3], err
}

// The libp2p connection authenticates the Ed25519 device at each end.
// Only the holder of this locally displayed QR may enroll its device.
func (n *node) accept(s network.Stream) {
	defer s.Close()
	s.SetDeadline(time.Now().Add(15 * time.Second))
	r, w := json.NewDecoder(io.LimitReader(s, 65536)), json.NewEncoder(s)
	var token string
	if r.Decode(&token) != nil {
		return
	}
	n.inv.Lock()
	if time.Now().After(n.inv.until) || n.inv.token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(n.inv.token)) != 1 {
		n.inv.Unlock()
		return
	}
	n.inv.token = ""
	defer n.inv.Unlock()
	offer, err := n.store.Offer()
	if err != nil || w.Encode(offer) != nil {
		return
	}
	var first []byte
	if r.Decode(&first) != nil {
		return
	}
	reply, err := n.store.Accept(s.Conn().RemotePeer().String(), first)
	if err != nil {
		return
	}
	w.Encode(reply)
}

func (n *node) pair(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return n.pairQR(ctx, f)
}

func (n *node) pairQR(ctx context.Context, f io.ReadSeeker) (string, error) {
	id, token, err := scan(f)
	if err != nil {
		return "", err
	}
	if id == n.h.ID() {
		return "", errors.New("own invitation")
	}
	s, err := n.open(ctx, id, pairProtocol)
	if err != nil {
		return "", err
	}
	defer s.Close()
	if s.Conn().RemotePeer() != id {
		return "", errors.New("unexpected remote identity")
	}
	r, w := json.NewDecoder(io.LimitReader(s, 65536)), json.NewEncoder(s)
	if err = w.Encode(token); err != nil {
		return "", err
	}
	var offer, reply []byte
	if err = r.Decode(&offer); err != nil {
		return "", errors.New("invitation rejected or expired")
	}
	first, err := n.store.Initiate(id.String(), offer)
	if err != nil {
		return "", err
	}
	if err = w.Encode(first); err != nil {
		return "", err
	}
	if err = r.Decode(&reply); err != nil {
		return "", errors.New("pairing failed")
	}
	return id.String(), n.store.Confirm(id.String(), reply)
}
