package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"aegis/internal/transport"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/makiuchi-d/gozxing"
	decoder "github.com/makiuchi-d/gozxing/qrcode"
	"github.com/multiformats/go-multistream"
	qr "github.com/skip2/go-qrcode"
)

const pairProtocol = "/aegis/pair/2"

// Only these fixed codes reach the web UI. Dial errors can include addresses
// and peer IDs, and malformed input must never be echoed back.
type pairError struct{ code, message string }

func (e *pairError) Error() string { return e.message }

var (
	errInvalidInvite  = &pairError{"invalid_invite", "invalid invitation"}
	errOwnInvite      = &pairError{"own_invite", "own invitation"}
	errPairBusy       = &pairError{"busy", "another pairing is in progress"}
	errAlreadyPaired  = &pairError{"already_paired", "already paired"}
	errIncompatible   = &pairError{"incompatible", "incompatible pairing protocol"}
	errLANOnly        = &pairError{"lan_only", "peer not found in LAN-only mode"}
	errNoRelay        = &pairError{"relay_unavailable", "cannot reach rendezvous or relay"}
	errNotRegistered  = &pairError{"peer_unregistered", "peer is not registered at rendezvous"}
	errUnreachable    = &pairError{"unreachable", "cannot connect to peer"}
	errInviteRejected = &pairError{"rejected", "invitation rejected or expired"}
)

// Either party can hold the previous confirmation, depending on who
// generated the new invitation. Never replace an established session.
type pairRequest struct {
	Token        string
	Confirmation []byte `json:",omitempty"`
}

type pairResponse struct {
	Error        string `json:",omitempty"`
	Offer        []byte `json:",omitempty"`
	Confirmation []byte `json:",omitempty"`
	Recovered    bool   `json:",omitempty"`
}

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
	_, err = n.writeInvitation(f)
	return err
}

func (n *node) writeInvitation(f io.Writer) (string, error) {
	token := base64.RawURLEncoding.EncodeToString(randomCode())
	code := "aegis:1:" + n.h.ID().String() + ":" + token
	data, err := qr.Encode(code, qr.Medium, 512)
	if err != nil {
		return "", err
	}
	n.inv.Lock()
	defer n.inv.Unlock()
	if _, err = f.Write(data); err != nil {
		return "", err
	}
	n.inv.token = token
	n.inv.until = time.Now().Add(5 * time.Minute)
	return code, nil
}

func randomCode() []byte { b := make([]byte, 32); rand.Read(b); return b }

const maxQRSize = 4 << 20

func parseInvitation(raw string) (peer.ID, string, error) {
	fields := strings.Split(strings.TrimSpace(raw), ":")
	if len(fields) != 4 || fields[0] != "aegis" || fields[1] != "1" || len(fields[3]) != 43 {
		return "", "", errInvalidInvite
	}
	id, err := peer.Decode(fields[2])
	if err != nil {
		return "", "", errInvalidInvite
	}
	if raw, err := base64.RawURLEncoding.Strict().DecodeString(fields[3]); err != nil || len(raw) != 32 {
		return "", "", errInvalidInvite
	}
	return id, fields[3], nil
}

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
	return parseInvitation(result.GetText())
}

// The libp2p connection authenticates the Ed25519 device at each end.
// Only the holder of this locally displayed QR may enroll its device.
func (n *node) accept(s network.Stream) {
	defer s.Close()
	s.SetDeadline(time.Now().Add(15 * time.Second))
	r, w := json.NewDecoder(io.LimitReader(s, 65536)), json.NewEncoder(s)
	var request pairRequest
	if r.Decode(&request) != nil {
		return
	}
	n.inv.Lock()
	if time.Now().After(n.inv.until) || n.inv.token == "" || subtle.ConstantTimeCompare([]byte(request.Token), []byte(n.inv.token)) != 1 {
		n.inv.Unlock()
		w.Encode(pairResponse{Error: errInviteRejected.code})
		return
	}
	// Only a valid invitation can learn that we are busy. Never wait on
	// simultaneous scans or consume the invitation on a busy response.
	if !n.pairing.TryLock() {
		n.inv.Unlock()
		w.Encode(pairResponse{Error: errPairBusy.code})
		return
	}
	defer n.pairing.Unlock()
	n.inv.token = ""
	n.inv.Unlock()
	remote := s.Conn().RemotePeer().String()
	if len(request.Confirmation) > 0 {
		if n.store.Confirm(remote, request.Confirmation) == nil {
			w.Encode(pairResponse{Recovered: true})
		} else if active, _ := n.store.Paired(remote); active {
			w.Encode(pairResponse{Error: errAlreadyPaired.code})
		}
		return
	}
	confirmation, err := n.store.PairingReply(remote)
	if err != nil {
		return
	}
	if len(confirmation) > 0 {
		w.Encode(pairResponse{Confirmation: confirmation})
		return
	}
	if active, err := n.store.Paired(remote); err != nil || active {
		if active {
			w.Encode(pairResponse{Error: errAlreadyPaired.code})
		}
		return
	}
	offer, err := n.store.Offer()
	if err != nil || w.Encode(pairResponse{Offer: offer}) != nil {
		return
	}
	var first []byte
	if r.Decode(&first) != nil {
		return
	}
	reply, err := n.store.Accept(remote, first)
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
		return "", errInvalidInvite
	}
	return n.pairWithToken(ctx, id, token)
}

func (n *node) pairCode(ctx context.Context, code string) (string, error) {
	id, token, err := parseInvitation(code)
	if err != nil {
		return "", err
	}
	return n.pairWithToken(ctx, id, token)
}

func (n *node) pairWithToken(ctx context.Context, id peer.ID, token string) (string, error) {
	if id == n.h.ID() {
		return "", errOwnInvite
	}
	if !n.pairing.TryLock() {
		return "", errPairBusy
	}
	defer n.pairing.Unlock()
	confirmation, err := n.store.PairingReply(id.String())
	if err != nil {
		return "", err
	}
	// The inviter may have committed while the scanner lost the last
	// frame. Preserve recovery in either direction when a proof exists.
	if len(confirmation) == 0 {
		active, err := n.store.Paired(id.String())
		if err != nil {
			return "", err
		}
		if active {
			return "", errAlreadyPaired
		}
	}
	s, err := n.open(ctx, id, pairProtocol)
	if err != nil {
		reason := errUnreachable
		switch {
		case errors.Is(err, multistream.ErrNotSupported[protocol.ID]{}):
			reason = errIncompatible
		case n.wan == nil:
			reason = errLANOnly
		case errors.Is(err, transport.ErrPeerUnregistered):
			reason = errNotRegistered
		case errors.Is(err, transport.ErrRelayUnavailable):
			reason = errNoRelay
		}
		return "", fmt.Errorf("%w: %w", reason, err)
	}
	defer s.Close()
	if s.Conn().RemotePeer() != id {
		return "", errors.New("unexpected remote identity")
	}
	r, w := json.NewDecoder(io.LimitReader(s, 65536)), json.NewEncoder(s)
	if err = w.Encode(pairRequest{Token: token, Confirmation: confirmation}); err != nil {
		return "", err
	}
	var response pairResponse
	if err = r.Decode(&response); err != nil {
		// Older /pair/2 peers close the stream without a rejection frame.
		if errors.Is(err, io.EOF) {
			return "", errInviteRejected
		}
		return "", err
	}
	switch response.Error {
	case "":
	case errPairBusy.code:
		return "", errPairBusy
	case errInviteRejected.code:
		return "", errInviteRejected
	case errAlreadyPaired.code:
		return "", errAlreadyPaired
	default:
		return "", errors.New("unexpected pairing response")
	}
	if len(confirmation) > 0 {
		if !response.Recovered {
			return "", errors.New("pairing recovery failed")
		}
		return id.String(), nil
	}
	if len(response.Confirmation) > 0 {
		return id.String(), n.store.Confirm(id.String(), response.Confirmation)
	}
	first, err := n.store.Initiate(id.String(), response.Offer)
	if err != nil {
		return "", err
	}
	if err = w.Encode(first); err != nil {
		return "", err
	}
	var reply []byte
	if err = r.Decode(&reply); err != nil {
		return "", errors.New("pairing failed")
	}
	return id.String(), n.store.Confirm(id.String(), reply)
}
