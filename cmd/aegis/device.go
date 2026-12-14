package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/libp2p/go-libp2p/core/crypto"
	_ "github.com/mattn/go-sqlite3"
)

func device(path string) (*sql.DB, crypto.PrivKey, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, nil, err
	}
	err = file.Chmod(0600)
	file.Close()
	if err != nil {
		return nil, nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000&_journal_mode=WAL&_synchronous=FULL&_txlock=immediate"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	key, err := identity(db)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, key, nil
}

func identity(db *sql.DB) (crypto.PrivKey, error) {
	_, err := db.Exec("CREATE TABLE IF NOT EXISTS device (id INTEGER PRIMARY KEY CHECK(id=1), private BLOB NOT NULL)")
	if err != nil {
		return nil, err
	}
	var buf []byte
	err = db.QueryRow("SELECT private FROM device WHERE id=1").Scan(&buf)
	if errors.Is(err, sql.ErrNoRows) {
		key, _, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return nil, err
		}
		buf, err = crypto.MarshalPrivateKey(key)
		if err != nil {
			return nil, err
		}
		_, err = db.Exec("INSERT INTO device VALUES(1,?)", buf)
		return key, err
	}
	if err != nil {
		return nil, err
	}
	return crypto.UnmarshalPrivateKey(buf)
}
