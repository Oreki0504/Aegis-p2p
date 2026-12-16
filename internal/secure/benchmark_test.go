package secure

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/crypto/goolm/account"
	"maunium.net/go/mautrix/id"
)

func openBenchDB(dir, name string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", filepath.Join(dir, name+".db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func BenchmarkOlmPairingHandshake(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		aliceAcc, err := account.NewAccount()
		if err != nil {
			b.Fatal(err)
		}
		bobAcc, err := account.NewAccount()
		if err != nil {
			b.Fatal(err)
		}
		if err := bobAcc.GenOneTimeKeys(1); err != nil {
			b.Fatal(err)
		}
		idKey := bobAcc.IdKeys.Curve25519.PublicKey.B64Encoded()
		otKey := bobAcc.OTKeys[0].Key.PublicKey.B64Encoded()

		outSess, err := aliceAcc.NewOutboundSession(idKey, otKey)
		if err != nil {
			b.Fatal(err)
		}
		first, err := (proof{"pair", "alice", "bob"}).encrypt(outSess)
		if err != nil {
			b.Fatal(err)
		}
		inSess, err := bobAcc.NewInboundSession(string(first))
		if err != nil {
			b.Fatal(err)
		}
		if err := (proof{"pair", "alice", "bob"}).verify(inSess, first, id.OlmMsgTypePreKey); err != nil {
			b.Fatal(err)
		}
		reply, err := (proof{"confirm", "bob", "alice"}).encrypt(inSess)
		if err != nil {
			b.Fatal(err)
		}
		if err := (proof{"confirm", "bob", "alice"}).verify(outSess, reply, id.OlmMsgTypeMsg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPureOlmRatchetCrypto(b *testing.B) {
	sizes := []int{64, 256, 1024, 4096, 8192, 16384}
	for _, sz := range sizes {
		b.Run(fmt.Sprintf("%dB", sz), func(b *testing.B) {
			aliceAcc, _ := account.NewAccount()
			bobAcc, _ := account.NewAccount()
			_ = bobAcc.GenOneTimeKeys(1)
			outSess, _ := aliceAcc.NewOutboundSession(
				bobAcc.IdKeys.Curve25519.PublicKey.B64Encoded(),
				bobAcc.OTKeys[0].Key.PublicKey.B64Encoded(),
			)
			_, preMsg, _ := outSess.Encrypt([]byte("init"))
			inSess, _ := bobAcc.NewInboundSession(string(preMsg))
			_, _ = inSess.Decrypt(string(preMsg), id.OlmMsgTypePreKey)

			msg := []byte(strings.Repeat("A", sz))
			b.SetBytes(int64(sz))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				msgType, cipher, err := outSess.Encrypt(msg)
				if err != nil {
					b.Fatal(err)
				}
				plain, err := inSess.Decrypt(string(cipher), msgType)
				if err != nil || len(plain) != sz {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStoreTransactionalRatchet(b *testing.B) {
	sizes := []int{64, 256, 1024, 4096, 8192, 16384}
	for _, sz := range sizes {
		b.Run(fmt.Sprintf("%dB", sz), func(b *testing.B) {
			dir := b.TempDir()
			aliceDB, err := openBenchDB(dir, "alice")
			if err != nil {
				b.Fatal(err)
			}
			defer aliceDB.Close()
			bobDB, err := openBenchDB(dir, "bob")
			if err != nil {
				b.Fatal(err)
			}
			defer bobDB.Close()

			a, err := New(aliceDB, "alice")
			if err != nil {
				b.Fatal(err)
			}
			bob, err := New(bobDB, "bob")
			if err != nil {
				b.Fatal(err)
			}
			offer, _ := bob.Offer()
			first, _ := a.Initiate("bob", offer)
			reply, _ := bob.Accept("alice", first)
			_ = a.Confirm("bob", reply)

			text := strings.Repeat("M", sz)
			deadline := time.Now().Add(time.Hour).Unix()
			b.SetBytes(int64(sz))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				env, err := a.Encrypt("bob", text, deadline)
				if err != nil {
					b.Fatal(err)
				}
				fresh, err := bob.Receive(env)
				if err != nil || !fresh {
					b.Fatal(err)
				}
			}
		})
	}
}
