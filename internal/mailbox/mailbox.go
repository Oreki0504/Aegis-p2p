// Package mailbox stores opaque encrypted envelopes for offline peers.
// The stream, never a caller-supplied address, identifies the requester.
package mailbox

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"time"

	"aegis/internal/secure"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	protocolID = "/aegis/mailbox/1.0.0"
	maxRequest = 256 << 10
	batchSize  = 16
)

type request struct {
	Op   string
	Item *secure.Envelope
	Ack  []int64
}

type delivery struct {
	Seq      int64
	Envelope secure.Envelope
}

type response struct {
	OK    bool
	Items []delivery
}

func Serve(ctx context.Context, h host.Host, db *sql.DB) error {
	db.SetMaxOpenConns(1)
	_, err := db.ExecContext(ctx, `
        CREATE TABLE IF NOT EXISTS mailbox (
            seq INTEGER PRIMARY KEY AUTOINCREMENT,
            sender TEXT NOT NULL,recipient TEXT NOT NULL,id TEXT NOT NULL,
            expires INTEGER NOT NULL,cipher BLOB NOT NULL,attempted INTEGER NOT NULL DEFAULT 0,
            UNIQUE(sender,id)
        );
        CREATE INDEX IF NOT EXISTS mailbox_queue ON mailbox(recipient,attempted,seq);
        CREATE INDEX IF NOT EXISTS mailbox_expiry ON mailbox(expires);`)
	if err != nil {
		return err
	}
	if err = purge(db); err != nil {
		return err
	}
	h.SetStreamHandler(protocolID, func(s network.Stream) {
		defer s.Close()
		s.SetDeadline(time.Now().Add(10 * time.Second))
		var req request
		if json.NewDecoder(io.LimitReader(s, maxRequest)).Decode(&req) != nil {
			s.Reset()
			return
		}
		items, err := handle(db, s.Conn().RemotePeer().String(), req)
		json.NewEncoder(s).Encode(response{OK: err == nil, Items: items})
	})
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		defer h.RemoveStreamHandler(protocolID)
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := purge(db); err != nil {
					log.Printf("mailbox expiration: %v", err)
				}
			}
		}
	}()
	return nil
}

func purge(db *sql.DB) error {
	_, err := db.Exec("DELETE FROM mailbox WHERE expires<=?", time.Now().Unix())
	return err
}

var rejected = errors.New("mailbox request rejected")

func handle(db *sql.DB, remote string, req request) ([]delivery, error) {
	switch req.Op {
	case "put":
		e := req.Item
		now := time.Now().Unix()
		if e == nil || remote != e.From || len(e.ID) != 32 || len(e.To) > 128 || e.To == remote ||
			len(e.Cipher) == 0 || len(e.Cipher) > 160<<10 || e.Expires <= now || e.Expires > now+7*86400 {
			return nil, rejected
		}
		if _, err := hex.DecodeString(e.ID); err != nil {
			return nil, rejected
		}
		if dst, err := peer.Decode(e.To); err != nil || dst.String() != e.To {
			return nil, rejected
		}
		// A lost PUT reply can be retried, but cannot replace stored mail.
		r, err := db.Exec(`INSERT INTO mailbox(sender,recipient,id,expires,cipher) VALUES(?,?,?,?,?)
            ON CONFLICT(sender,id) DO UPDATE SET id=excluded.id
            WHERE recipient=excluded.recipient AND expires=excluded.expires AND cipher=excluded.cipher`,
			remote, e.To, e.ID, e.Expires, e.Cipher)
		if err != nil {
			return nil, err
		}
		if n, err := r.RowsAffected(); err != nil || n != 1 {
			return nil, rejected
		}
		return nil, nil
	case "pull":
		return next(db, remote)
	case "ack":
		if len(req.Ack) == 0 || len(req.Ack) > batchSize {
			return nil, rejected
		}
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		for _, seq := range req.Ack {
			r, err := tx.Exec("DELETE FROM mailbox WHERE seq=? AND recipient=?", seq, remote)
			if err != nil {
				return nil, err
			}
			if n, err := r.RowsAffected(); err != nil || n != 1 {
				return nil, rejected
			}
		}
		return nil, tx.Commit()
	}
	return nil, rejected
}

// Rotate unacknowledged items to the back, including undecryptable mail.
// Finish the transaction before waiting for a client or touching the network.
func next(db *sql.DB, remote string) ([]delivery, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT seq,sender,recipient,id,expires,cipher FROM mailbox
        WHERE recipient=? AND expires>? ORDER BY attempted,seq LIMIT ?`, remote, time.Now().Unix(), batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []delivery
	for rows.Next() {
		var d delivery
		e := &d.Envelope
		if err := rows.Scan(&d.Seq, &e.From, &e.To, &e.ID, &e.Expires, &e.Cipher); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UnixNano()
	for _, d := range items {
		if _, err = tx.Exec("UPDATE mailbox SET attempted=? WHERE seq=?", now, d.Seq); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

func call(ctx context.Context, h host.Host, server peer.ID, req request) ([]delivery, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s, err := h.NewStream(ctx, server, protocolID)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	if s.Conn().RemotePeer() != server {
		return nil, rejected
	}
	if err = json.NewEncoder(s).Encode(req); err != nil {
		return nil, err
	}
	var reply response
	if err = json.NewDecoder(io.LimitReader(s, maxRequest*batchSize)).Decode(&reply); err != nil {
		return nil, err
	}
	if !reply.OK || len(reply.Items) > batchSize {
		return nil, rejected
	}
	return reply.Items, nil
}

// Put succeeds once the remote mailbox has committed the envelope.
func Put(ctx context.Context, h host.Host, server peer.ID, env secure.Envelope) error {
	_, err := call(ctx, h, server, request{Op: "put", Item: &env})
	return err
}

// Pull acknowledges only messages durably processed by receive. An exact
// duplicate is safe to acknowledge even when the previous ACK was lost.
func Pull(ctx context.Context, h host.Host, server peer.ID, receive func(secure.Envelope) (bool, error)) (int, error) {
	items, err := call(ctx, h, server, request{Op: "pull"})
	if err != nil {
		return 0, err
	}
	var ack []int64
	var firstErr error
	count := 0
	for _, d := range items {
		if d.Envelope.To != h.ID().String() || d.Envelope.Expires <= time.Now().Unix() {
			firstErr = rejected
			continue
		}
		fresh, err := receive(d.Envelope)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ack = append(ack, d.Seq)
		if fresh {
			count++
		}
	}
	if len(ack) > 0 {
		_, err = call(ctx, h, server, request{Op: "ack", Ack: ack})
	}
	return count, errors.Join(firstErr, err)
}
