package secure

import (
	"database/sql"
	"encoding/json"
	"errors"

	"maunium.net/go/mautrix/crypto/goolm/session"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/id"
)

type offer struct {
	Identity, OneTime id.Curve25519
}

// Offer rotates the one-use prekey. Call only after checking the QR invitation.
func (s *Store) Offer() ([]byte, error) {
	var bundle offer
	err := s.update(func(tx *sql.Tx) error {
		a, err := loadAccount(tx)
		if err != nil {
			return err
		}
		a.OTKeys = nil
		if err = a.GenOneTimeKeys(1); err != nil {
			return err
		}
		bundle = offer{a.IdKeys.Curve25519.PublicKey.B64Encoded(), a.OTKeys[0].Key.PublicKey.B64Encoded()}
		_, err = tx.Exec("UPDATE olm_account SET state=?", a.PickleLibOlm())
		return err
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(bundle)
}

// Both participants bind Olm to the peer identities observed on the stream.
type proof struct{ Kind, From, To string }

func (p proof) encrypt(sess olm.Session) ([]byte, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	_, cipher, err := sess.Encrypt(raw)
	return cipher, err
}

func (p proof) verify(sess olm.Session, cipher []byte, kind id.OlmMsgType) error {
	raw, err := sess.Decrypt(string(cipher), kind)
	if err != nil {
		return err
	}
	var got proof
	if json.Unmarshal(raw, &got) != nil || got != p {
		return errors.New("pairing identity mismatch")
	}
	return nil
}

// Only an unfinished pairing may be replaced after a failed connection.
func (s *Store) pair(tx *sql.Tx, remote string, active bool, sess olm.Session) error {
	if remote == "" || remote == s.self {
		return errors.New("invalid peer")
	}
	result, err := tx.Exec(`INSERT INTO olm_contacts VALUES(?,?,?)
        ON CONFLICT(peer) DO UPDATE SET active=excluded.active,state=excluded.state WHERE active=0`,
		remote, active, sess.(*session.OlmSession).PickleLibOlm())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("already paired")
	}
	return nil
}

func (s *Store) Initiate(remote string, data []byte) ([]byte, error) {
	var bundle offer
	if err := json.Unmarshal(data, &bundle); err != nil {
		return nil, err
	}
	var first []byte
	err := s.update(func(tx *sql.Tx) error {
		a, err := loadAccount(tx)
		if err != nil {
			return err
		}
		sess, err := a.NewOutboundSession(bundle.Identity, bundle.OneTime)
		if err != nil {
			return err
		}
		first, err = proof{"pair", s.self, remote}.encrypt(sess)
		if err != nil {
			return err
		}
		return s.pair(tx, remote, false, sess)
	})
	if err != nil {
		return nil, err
	}
	return first, nil
}

func (s *Store) Accept(remote string, first []byte) ([]byte, error) {
	var reply []byte
	err := s.update(func(tx *sql.Tx) error {
		a, err := loadAccount(tx)
		if err != nil {
			return err
		}
		sess, err := a.NewInboundSession(string(first))
		if err != nil {
			return err
		}
		if err = (proof{"pair", remote, s.self}).verify(sess, first, id.OlmMsgTypePreKey); err != nil {
			return err
		}
		if err = a.RemoveOneTimeKeys(sess); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE olm_account SET state=?", a.PickleLibOlm()); err != nil {
			return err
		}
		reply, err = proof{"confirm", s.self, remote}.encrypt(sess)
		if err != nil {
			return err
		}
		if err := s.pair(tx, remote, true, sess); err != nil {
			return err
		}
		// A disconnect can lose the last frame after this transaction commits.
		// Keep the exact encrypted proof so recovery never resets the session.
		_, err = tx.Exec("INSERT INTO pairing_replies(peer,reply) VALUES(?,?)", remote, reply)
		return err
	})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func (s *Store) Paired(remote string) (bool, error) {
	var active bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM olm_contacts WHERE peer=? AND active=1)", remote).Scan(&active)
	return active, err
}

// PairingReply is scoped to the authenticated peer. A retry must still
// verify this proof against its original, unconfirmed Olm session.
func (s *Store) PairingReply(remote string) ([]byte, error) {
	var reply []byte
	err := s.db.QueryRow("SELECT reply FROM pairing_replies WHERE peer=?", remote).Scan(&reply)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return reply, err
}

func (s *Store) Confirm(remote string, reply []byte) error {
	return s.update(func(tx *sql.Tx) error {
		sess, err := loadSession(tx, remote, false)
		if err != nil {
			return err
		}
		if err = (proof{"confirm", remote, s.self}).verify(sess, reply, id.OlmMsgTypeMsg); err != nil {
			return err
		}
		return advance(tx, remote, sess)
	})
}
