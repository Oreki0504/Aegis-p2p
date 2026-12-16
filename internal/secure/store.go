// Package secure runs Olm over a peer-authenticated pairing stream. The
// SQLite file contains private keys and local history and must be protected
// by the device owner. Only Envelopes leave the device after pairing.
package secure

import (
	"database/sql"
	"errors"

	"maunium.net/go/mautrix/crypto/goolm/account"
	"maunium.net/go/mautrix/crypto/goolm/session"
)

type Store struct {
	db   *sql.DB
	self string
}

func New(db *sql.DB, self string) (*Store, error) {
	if self == "" {
		return nil, errors.New("missing device identity")
	}
	db.SetMaxOpenConns(1)
	_, err := db.Exec(`
        CREATE TABLE IF NOT EXISTS olm_account (singleton INTEGER PRIMARY KEY CHECK(singleton=1), owner TEXT NOT NULL, state BLOB NOT NULL);
        CREATE TABLE IF NOT EXISTS olm_contacts (peer TEXT PRIMARY KEY, active BOOLEAN NOT NULL, state BLOB NOT NULL);
        CREATE TABLE IF NOT EXISTS contact_aliases (peer TEXT PRIMARY KEY, alias TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS pairing_replies (peer TEXT PRIMARY KEY, reply BLOB NOT NULL);
        CREATE TABLE IF NOT EXISTS messages (
            sender TEXT NOT NULL, recipient TEXT NOT NULL, id TEXT NOT NULL,
            expires INTEGER NOT NULL, cipher BLOB NOT NULL, body TEXT NOT NULL, pending BOOLEAN NOT NULL,
            PRIMARY KEY(sender,id)
        );`)
	if err != nil {
		return nil, err
	}
	var owner string
	err = db.QueryRow("SELECT owner FROM olm_account").Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		a, err := account.NewAccount()
		if err != nil {
			return nil, err
		}
		if _, err = db.Exec("INSERT INTO olm_account VALUES(1,?,?)", self, a.PickleLibOlm()); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if owner != self {
		return nil, errors.New("database belongs to another device")
	}
	return &Store{db, self}, nil
}

// Always deserialize a fresh private ratchet in the transaction. On failure
// both its changes and any queued/delivered message are discarded together.
func (s *Store) update(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func loadAccount(tx *sql.Tx) (*account.Account, error) {
	var data []byte
	if err := tx.QueryRow("SELECT state FROM olm_account").Scan(&data); err != nil {
		return nil, err
	}
	a := new(account.Account)
	return a, a.UnpickleLibOlm(data)
}

func loadSession(tx *sql.Tx, peer string, active bool) (*session.OlmSession, error) {
	var data []byte
	err := tx.QueryRow("SELECT state FROM olm_contacts WHERE peer=? AND active=?", peer, active).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("no matching pairing")
	}
	if err != nil {
		return nil, err
	}
	sess := session.NewOlmSession()
	return sess, sess.UnpickleLibOlm(data)
}

func advance(tx *sql.Tx, peer string, sess *session.OlmSession) error {
	_, err := tx.Exec("UPDATE olm_contacts SET active=1,state=? WHERE peer=?", sess.PickleLibOlm(), peer)
	return err
}

func (s *Store) Contacts() ([]string, error) {
	rows, err := s.db.Query("SELECT peer FROM olm_contacts WHERE active=1 ORDER BY peer")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var contacts []string
	for rows.Next() {
		var peer string
		if err := rows.Scan(&peer); err != nil {
			return nil, err
		}
		contacts = append(contacts, peer)
	}
	return contacts, rows.Err()
}
