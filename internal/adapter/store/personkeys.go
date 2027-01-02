package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// personColumn is a column that holds a person, with the statements that read its values and rewrite one.
type personColumn struct{ name, read, write string }

func columnOf(table, column string) personColumn {
	return personColumn{
		name:  table + "." + column,
		read:  "SELECT DISTINCT " + column + " FROM " + table,
		write: "UPDATE " + table + " SET " + column + " = $2 WHERE " + column + " = $1",
	}
}

// keyedColumnOf is columnOf for a column that forms its table's key with other: a row whose new key another row holds
// already goes, and that row stays.
func keyedColumnOf(table, column, other string) personColumn {
	c := columnOf(table, column)
	taken := other + " IN (SELECT " + other + " FROM " + table + " WHERE " + column + " = $2)"
	c.write = "WITH dropped AS (DELETE FROM " + table + " WHERE " + column + " = $1 AND " + taken + ") UPDATE " + table +
		" SET " + column + " = $2 WHERE " + column + " = $1 AND NOT " + taken
	return c
}

var personColumns = []personColumn{
	columnOf("tasks", "started_by"), columnOf("tasks", "token_owner"), columnOf("machines", "enrolled_by"),
	columnOf("settings_documents", "saved_by"), keyedColumnOf("person_secrets", "person", "connection"),
	keyedColumnOf("notify_levels", "person", "scope"), keyedColumnOf("task_seen", "person", "task_id"),
	columnOf("push_subscriptions", "person"), columnOf("boxes", "owner"), columnOf("box_commands", "person"),
}

// Logins reads the logins of the forge accounts among keys that signed in here.
func (s *Store) Logins(ctx context.Context, keys []domain.Person) (map[domain.Person]string, error) {
	var hosts, ids []string
	for _, k := range keys {
		if host, id, ok := k.Forge(); ok {
			hosts, ids = append(hosts, host), append(ids, id)
		}
	}
	out := map[domain.Person]string{}
	if len(hosts) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT forge_host, forge_user_id, login FROM people
		WHERE (forge_host, forge_user_id) IN (SELECT * FROM unnest($1::text[], $2::text[]))`, hosts, ids)
	if err != nil {
		return nil, fmt.Errorf("read logins: %w", err)
	}
	var a domain.ForgeAccount
	_, err = pgx.ForEachRow(rows, []any{&a.Host, &a.ID, &a.Login}, func() error {
		out[a.Key()] = a.Login
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read logins: %w", err)
	}
	return out, nil
}

// ByLogin reads the accounts that signed in here by their logins, keyed by the login as asked, ignoring case. A portal
// has one sign-in forge, so a login names one account.
func (s *Store) ByLogin(ctx context.Context, logins []string) (map[string]domain.Person, error) {
	out := map[string]domain.Person{}
	if len(logins) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT forge_host, forge_user_id, login FROM people
		WHERE lower(login) = ANY (SELECT lower(l) FROM unnest($1::text[]) AS l)`, logins)
	if err != nil {
		return nil, fmt.Errorf("read people by login: %w", err)
	}
	byLower := map[string]domain.Person{}
	var a domain.ForgeAccount
	_, err = pgx.ForEachRow(rows, []any{&a.Host, &a.ID, &a.Login}, func() error {
		byLower[strings.ToLower(a.Login)] = a.Key()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read people by login: %w", err)
	}
	for _, l := range logins {
		if p, ok := byLower[strings.ToLower(l)]; ok {
			out[l] = p
		}
	}
	return out, nil
}

// RewritePeople replaces every stored person p with to(p), in one transaction, and counts the rows it changed per
// table.column. An error from to changes nothing.
func (s *Store) RewritePeople(ctx context.Context, to func(domain.Person) (domain.Person, error)) (map[string]int64, error) {
	counts := map[string]int64{}
	err := s.InTx(ctx, func(tx *Store) error {
		for _, c := range personColumns {
			n, err := tx.rewriteColumn(ctx, c, to)
			if err != nil {
				return err
			}
			counts[c.name] = n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

func (s *Store) rewriteColumn(ctx context.Context, c personColumn, to func(domain.Person) (domain.Person, error)) (int64, error) {
	rows, err := s.db.Query(ctx, c.read)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", c.name, err)
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[domain.Person])
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", c.name, err)
	}
	var changed int64
	for _, p := range old {
		next, err := to(p)
		if err != nil {
			return 0, err
		}
		if next == p {
			continue
		}
		tag, err := s.db.Exec(ctx, c.write, string(p), string(next))
		if err != nil {
			return 0, fmt.Errorf("rewrite %s: %w", c.name, err)
		}
		changed += tag.RowsAffected()
	}
	return changed, nil
}
