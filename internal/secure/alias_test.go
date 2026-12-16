package secure

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"
)

func checkAliases(t *testing.T, store *Store, want map[string]string) {
	t.Helper()
	got, err := store.Aliases()
	check(t, err)
	if got == nil || !maps.Equal(got, want) {
		t.Fatalf("aliases = %#v, want %#v", got, want)
	}
}

func TestAliasesUpgradeAndRestart(t *testing.T) {
	dir := t.TempDir()
	a, b := paired(t, dir)
	// Recreate a pre-alias database with a real, active Olm session.
	_, err := a.db.Exec("DROP TABLE contact_aliases")
	check(t, err)
	check(t, a.db.Close())
	a = device(t, dir, "alice")
	checkAliases(t, a, map[string]string{})
	check(t, a.SetAlias("bob", "Bob"))
	check(t, a.SetAlias("bob", "  小鲍 🐟\u3000"))
	check(t, a.db.Close())

	a = device(t, dir, "alice")
	checkAliases(t, a, map[string]string{"bob": "小鲍 🐟"})
	peers, err := a.Contacts()
	check(t, err)
	if len(peers) != 1 || peers[0] != "bob" {
		t.Fatalf("alias changed contact IDs: %v", peers)
	}
	env, err := a.Encrypt("bob", "hello", time.Now().Unix()+120)
	check(t, err)
	deliver(t, b, env, true)
	checkAliases(t, b, map[string]string{})
	check(t, a.SetAlias("bob", " \u3000 "))
	check(t, a.db.Close())
	a = device(t, dir, "alice")
	checkAliases(t, a, map[string]string{})
	check(t, a.SetAlias("bob", ""))
}

func TestAliasesOnlyForActiveContacts(t *testing.T) {
	dir := t.TempDir()
	a, b := device(t, dir, "alice"), device(t, dir, "bob")
	offer, err := b.Offer()
	check(t, err)
	_, err = a.Initiate("bob", offer)
	check(t, err)
	for _, peer := range []string{"", "alice", "bob", "unknown"} {
		for _, alias := range []string{"friend", ""} {
			if err := a.SetAlias(peer, alias); !errors.Is(err, ErrUnknownContact) {
				t.Fatalf("SetAlias(%q, %q) = %v, want ErrUnknownContact", peer, alias, err)
			}
		}
	}
	// Ignore stale rows for unconfirmed and missing peers.
	_, err = a.db.Exec("INSERT INTO contact_aliases VALUES ('bob','pending'),('unknown','stale')")
	check(t, err)
	checkAliases(t, a, map[string]string{})
}

func TestAliasValidation(t *testing.T) {
	a, _ := paired(t, t.TempDir())
	limit := strings.Repeat("猫🐾", 16)
	check(t, a.SetAlias("bob", " "+limit+" "))
	for _, bad := range []string{
		limit + "x", "\xff", "a\x00b", "Bob\n", "\rBob", "a\tb",
		"a\u0085b", "a\u2028b", "a\u2029b",
	} {
		if err := a.SetAlias("bob", bad); !errors.Is(err, ErrInvalidAlias) {
			t.Fatalf("SetAlias(bob, %q) = %v, want ErrInvalidAlias", bad, err)
		}
	}
	checkAliases(t, a, map[string]string{"bob": limit})
	check(t, a.SetAlias("bob", ""))
	checkAliases(t, a, map[string]string{})
}
