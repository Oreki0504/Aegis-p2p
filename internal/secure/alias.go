package secure

import (
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidAlias   = errors.New("alias must be a single line of at most 32 characters")
	ErrUnknownContact = errors.New("unknown or unconfirmed contact")
)

// SetAlias changes this device's label for a contact. An empty label clears it.
func (s *Store) SetAlias(peer, alias string) error {
	// Check before trimming so leading and trailing line breaks are rejected.
	if !utf8.ValidString(alias) || strings.IndexFunc(alias, unicode.IsControl) >= 0 ||
		strings.ContainsAny(alias, "\u2028\u2029") {
		return ErrInvalidAlias
	}
	alias = strings.TrimSpace(alias)
	if utf8.RuneCountInString(alias) > 32 {
		return ErrInvalidAlias
	}
	return s.update(func(tx *sql.Tx) error {
		var active bool
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM olm_contacts WHERE peer=? AND active=1)", peer).Scan(&active)
		if err != nil {
			return err
		}
		if !active {
			return ErrUnknownContact
		}
		if alias == "" {
			_, err = tx.Exec("DELETE FROM contact_aliases WHERE peer=?", peer)
		} else {
			_, err = tx.Exec(`INSERT INTO contact_aliases(peer,alias) VALUES(?,?)
				ON CONFLICT(peer) DO UPDATE SET alias=excluded.alias`, peer, alias)
		}
		return err
	})
}

// Aliases returns local labels keyed by the original, authenticated peer IDs.
func (s *Store) Aliases() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT peer,alias FROM contact_aliases
		JOIN olm_contacts USING(peer) WHERE active=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	aliases := make(map[string]string)
	for rows.Next() {
		var peer, alias string
		if err := rows.Scan(&peer, &alias); err != nil {
			return nil, err
		}
		aliases[peer] = alias
	}
	return aliases, rows.Err()
}
