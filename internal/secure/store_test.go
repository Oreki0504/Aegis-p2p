package secure

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func device(t *testing.T, dir, name string) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, name+".db"))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	s, err := New(db, name)
	check(t, err)
	return s
}

func paired(t *testing.T, dir string) (*Store, *Store) {
	t.Helper()
	a, b := device(t, dir, "alice"), device(t, dir, "bob")
	offer, err := b.Offer()
	check(t, err)
	first, err := a.Initiate("bob", offer)
	check(t, err)
	reply, err := b.Accept("alice", first)
	check(t, err)
	check(t, a.Confirm("bob", reply))
	return a, b
}

func TestPairingBindsPeerAndConsumesOffer(t *testing.T) {
	dir := t.TempDir()
	a, b := device(t, dir, "alice"), device(t, dir, "bob")
	if _, err := New(a.db, "eve"); err == nil {
		t.Fatal("database opened with wrong identity")
	}
	offer, err := b.Offer()
	check(t, err)
	first, err := a.Initiate("bob", offer)
	check(t, err)
	if peers, err := a.Contacts(); err != nil || len(peers) != 0 {
		t.Fatal("unconfirmed contact")
	}
	if _, err := a.Encrypt("bob", "early", time.Now().Unix()+120); err == nil {
		t.Fatal("sent before confirmation")
	}
	if _, err := b.Accept("eve", first); err == nil {
		t.Fatal("accepted wrong peer")
	}
	reply, err := b.Accept("alice", first)
	check(t, err)
	eve := device(t, dir, "eve")
	reuse, err := eve.Initiate("bob", offer)
	check(t, err)
	if _, err = b.Accept("eve", reuse); err == nil {
		t.Fatal("reused one-time key")
	}
	if err = a.Confirm("bob", first); err == nil {
		t.Fatal("accepted reflection")
	}
	check(t, a.Confirm("bob", reply))
	if peers, err := a.Contacts(); err != nil || len(peers) != 1 || peers[0] != "bob" {
		t.Fatal("missing confirmed peer")
	}
	offer, err = b.Offer()
	check(t, err)
	if _, err = a.Initiate("bob", offer); err == nil {
		t.Fatal("reset an established ratchet")
	}
}

func deliver(t *testing.T, s *Store, env Envelope, want bool) {
	t.Helper()
	got, err := s.Receive(env)
	check(t, err)
	if got != want {
		t.Fatalf("fresh=%v, want %v", got, want)
	}
}

func TestLostPairingReplyAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	a, b := device(t, dir, "alice"), device(t, dir, "bob")
	offer, err := b.Offer()
	check(t, err)
	first, err := a.Initiate("bob", offer)
	check(t, err)
	reply, err := b.Accept("alice", first)
	check(t, err)
	deadline := time.Now().Unix() + 120
	queued, err := b.Encrypt("alice", "before retry", deadline)
	check(t, err)
	check(t, a.db.Close())
	check(t, b.db.Close())

	a, b = device(t, dir, "alice"), device(t, dir, "bob")
	other, err := b.PairingReply("eve")
	check(t, err)
	if other != nil {
		t.Fatal("returned a different peer's confirmation")
	}
	saved, err := b.PairingReply("alice")
	check(t, err)
	if !bytes.Equal(saved, reply) {
		t.Fatal("missing original confirmation after restart")
	}
	bad := bytes.Clone(saved)
	bad[len(bad)/2] ^= 1
	if err := a.Confirm("bob", bad); err == nil {
		t.Fatal("accepted an invalid confirmation")
	}
	check(t, a.Confirm("bob", saved))
	if err := a.Confirm("bob", saved); err == nil {
		t.Fatal("restarted an active session")
	}
	deliver(t, a, queued, true)
	response, err := a.Encrypt("bob", "after retry", deadline)
	check(t, err)
	deliver(t, b, response, true)
	saved, err = b.PairingReply("alice")
	check(t, err)
	if saved != nil {
		t.Fatal("retained the proof after authenticated communication")
	}
}

func TestQueueRatchetAndReplayAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	a, b := paired(t, dir)
	deadline := time.Now().Unix() + 120
	first, err := a.Encrypt("bob", "first secret", deadline)
	check(t, err)
	second, err := a.Encrypt("bob", "second secret", deadline)
	check(t, err)
	check(t, a.db.Close())
	a = device(t, dir, "alice")
	out, err := a.Pending()
	check(t, err)
	if len(out) != 2 || out[0].ID != first.ID || !bytes.Equal(first.Cipher, out[0].Cipher) {
		t.Fatal("outbox lost after restart")
	}
	deliver(t, b, second, true)
	check(t, b.db.Close())
	b = device(t, dir, "bob")
	deliver(t, b, second, false)
	deliver(t, b, first, true)
	check(t, a.Ack(first.ID))
	out, err = a.Pending()
	check(t, err)
	if len(out) != 1 || out[0].ID != second.ID {
		t.Fatal("ack removed wrong envelope")
	}
	reply, err := b.Encrypt("alice", "reply", deadline)
	check(t, err)
	deliver(t, a, reply, true)
	history, err := b.History()
	check(t, err)
	if len(history) != 3 || history[0].Text != "second secret" || history[1].Text != "first secret" || history[2].Text != "reply" {
		t.Fatal("history mismatch")
	}
}

func TestUnauthenticatedOrFailedWriteDoesNotAdvance(t *testing.T) {
	a, b := paired(t, t.TempDir())
	deadline := time.Now().Unix() + 120
	env, err := a.Encrypt("bob", "sensitive", deadline)
	check(t, err)
	for _, mutate := range []func(*Envelope){
		func(e *Envelope) { e.ID = "00000000000000000000000000000000" },
		func(e *Envelope) { e.To = "eve" },
		func(e *Envelope) { e.From = "eve" },
		func(e *Envelope) { e.Expires++ },
		func(e *Envelope) { e.Expires = 0 },
		func(e *Envelope) { e.Cipher = bytes.Clone(e.Cipher); e.Cipher[len(e.Cipher)-5] ^= 1 },
	} {
		bad := env
		mutate(&bad)
		if _, err := b.Receive(bad); err == nil {
			t.Fatal("accepted tampered envelope")
		}
	}
	_, err = b.db.Exec("CREATE TRIGGER fail BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT,'simulated error'); END")
	check(t, err)
	if fresh, err := b.Receive(env); fresh || err == nil {
		t.Fatal("acknowledged failed delivery")
	}
	_, err = b.db.Exec("DROP TRIGGER fail")
	check(t, err)
	deliver(t, b, env, true)
	env.Expires++
	if _, err = b.Receive(env); err == nil {
		t.Fatal("accepted conflicting duplicate")
	}
}
