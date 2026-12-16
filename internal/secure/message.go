package secure

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"maunium.net/go/mautrix/id"
)

type Envelope struct {
	ID, From, To string
	Expires      int64
	Cipher       []byte
}

type Message struct {
	From, To, Text, ID string
}

// Routing fields are also inside Olm's authenticated ciphertext.
type payload struct {
	Message
	Expires int64
}

func validText(text string) bool {
	return text != "" && len(text) <= 16*1024 && utf8.ValidString(text)
}

func save(tx *sql.Tx, env Envelope, text string, pending bool) error {
	_, err := tx.Exec("INSERT INTO messages(sender,recipient,id,expires,cipher,body,pending) VALUES(?,?,?,?,?,?,?)",
		env.From, env.To, env.ID, env.Expires, env.Cipher, text, pending)
	return err
}

func (s *Store) Encrypt(to, text string, expires int64) (Envelope, error) {
	if !validText(text) || expires <= time.Now().Unix() {
		return Envelope{}, errors.New("invalid text or expiration")
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	env := Envelope{ID: hex.EncodeToString(nonce[:]), From: s.self, To: to, Expires: expires}
	err := s.update(func(tx *sql.Tx) error {
		sess, err := loadSession(tx, to, true)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(payload{Message{s.self, to, text, env.ID}, expires})
		if err != nil {
			return err
		}
		_, env.Cipher, err = sess.Encrypt(raw)
		if err != nil {
			return err
		}
		if err = advance(tx, to, sess); err != nil {
			return err
		}
		return save(tx, env, text, true)
	})
	if err != nil {
		return Envelope{}, err
	}
	return env, nil
}

// An exact retransmission can be acknowledged without advancing the ratchet.
func (s *Store) Receive(env Envelope) (bool, error) {
	if env.To != s.self || env.From == s.self || env.Expires <= time.Now().Unix() || len(env.ID) != 32 {
		return false, errors.New("invalid or expired envelope")
	}
	fresh := false
	err := s.update(func(tx *sql.Tx) error {
		var expiry int64
		var cipher []byte
		err := tx.QueryRow("SELECT expires,cipher FROM messages WHERE sender=? AND id=?", env.From, env.ID).Scan(&expiry, &cipher)
		if err == nil {
			if expiry != env.Expires || !bytes.Equal(cipher, env.Cipher) {
				return errors.New("conflicting duplicate")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		sess, err := loadSession(tx, env.From, true)
		if err != nil {
			return err
		}
		raw, err := sess.Decrypt(string(env.Cipher), id.OlmMsgTypeMsg)
		if err != nil {
			return err
		}
		var p payload
		if err = json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if p.From != env.From || p.To != env.To || p.Expires != env.Expires || p.ID != env.ID || !validText(p.Text) {
			return errors.New("message does not match envelope")
		}
		if err = advance(tx, env.From, sess); err != nil {
			return err
		}
		// An authenticated incoming message proves the peer completed pairing.
		if _, err = tx.Exec("DELETE FROM pairing_replies WHERE peer=?", env.From); err != nil {
			return err
		}
		fresh = true
		return save(tx, env, p.Text, false)
	})
	return fresh && err == nil, err
}

func (s *Store) Pending() ([]Envelope, error) {
	rows, err := s.db.Query("SELECT id,sender,recipient,expires,cipher FROM messages WHERE pending=1 AND expires>? ORDER BY rowid", time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Envelope
	for rows.Next() {
		var env Envelope
		if err := rows.Scan(&env.ID, &env.From, &env.To, &env.Expires, &env.Cipher); err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, rows.Err()
}

func (s *Store) Ack(id string) error {
	_, err := s.db.Exec("UPDATE messages SET pending=0 WHERE sender=? AND id=?", s.self, id)
	return err
}

func (s *Store) History() ([]Message, error) {
	rows, err := s.db.Query("SELECT sender,recipient,body,id FROM messages ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.From, &m.To, &m.Text, &m.ID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
