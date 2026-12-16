package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/libp2p/go-libp2p/core/crypto"
	_ "modernc.org/sqlite"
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
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;"); err != nil {
		db.Close()
		return nil, nil, err
	}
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
