package pgtest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// spare is a database a test used and left emptied, for the next test to take instead of a copy of the template. conn is
// the connection that emptied it, which the next emptying reuses. Nothing else in the process holds it.
type spare struct {
	name string
	conn *pgx.Conn
}

// spares are the spares on each server. using counts the databases tests hold on a server: when the last is given back
// the spares are dropped, so a test binary ends with none left.
var spares struct {
	sync.Mutex
	free  map[string][]*spare
	using map[string]int
	refs  map[string]*reference
}

func takeSpare(base string) (*spare, bool) {
	spares.Lock()
	defer spares.Unlock()
	if spares.using == nil {
		spares.using, spares.free = map[string]int{}, map[string][]*spare{}
	}
	spares.using[base]++
	list := spares.free[base]
	if len(list) == 0 {
		return nil, false
	}
	s := list[len(list)-1]
	spares.free[base] = list[:len(list)-1]
	return s, true
}

// release ends a test's hold on its database. With others still running, it empties the database and keeps it for the
// next test, and it drops the database when it cannot be proven to hold what the template holds.
func release(ctx context.Context, base, template string, held *spare, reusable bool) {
	spares.Lock()
	spares.using[base]--
	last := spares.using[base] == 0
	spares.Unlock()
	if reusable && !last && emptied(ctx, base, template, held) == nil {
		spares.Lock()
		spares.free[base] = append(spares.free[base], held)
		spares.Unlock()
		return
	}
	dispose(ctx, base, held)
	if last {
		spares.Lock()
		rest := spares.free[base]
		spares.free[base] = nil
		spares.Unlock()
		for _, s := range rest {
			dispose(ctx, base, s)
		}
	}
}

func dispose(ctx context.Context, base string, s *spare) {
	if s.conn != nil {
		_ = s.conn.Close(ctx)
	}
	dropDatabase(ctx, base, s.name)
}

// reference is what a database copied from the template holds, to put a used one back to it.
type reference struct {
	shape     string
	seeds     map[string]string
	sequences map[string]*int64
	// rank orders the tables a row of one can reference, the referencing first, so deleting in rank order breaks no
	// foreign key. It is nil when the keys run in a circle.
	rank map[string]int
}

// shapeSQL reads a mark of the tables, columns, keys, indexes, triggers, functions and types of the database. A test that
// changes any of them changes the mark, and a database whose mark is not the template's is not given on.
const shapeSQL = `SELECT concat_ws(' ',
	(SELECT md5(string_agg(concat_ws(' ', oid, relname, relnamespace, relkind, relpersistence, relnatts, relhasindex, relchecks, relhastriggers, relispartition), ',' ORDER BY oid)) FROM pg_class WHERE oid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_attribute WHERE attrelid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_attrdef WHERE adrelid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_constraint WHERE oid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_index WHERE indexrelid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_trigger WHERE oid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_proc WHERE oid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_type WHERE oid >= 16384),
	(SELECT count(*) || '/' || coalesce(max(xmin::text::bigint), 0) FROM pg_namespace WHERE oid >= 16384),
	(SELECT count(*) FROM pg_extension))`

const tablesSQL = `SELECT format('%I.%I', n.nspname, c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p') AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema' ORDER BY 1`

// writtenSQL names the tables that hold or held a row. A table nothing was ever written to has no page, so it needs no
// look, and a table a delete emptied still has its pages and is deleted from again, which costs nothing.
const writtenSQL = `SELECT format('%I.%I', n.nspname, c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind = 'r' AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema' AND pg_relation_size(c.oid) > 0`

const referencesSQL = `SELECT format('%I.%I', cn.nspname, c.relname), format('%I.%I', pn.nspname, p.relname) FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid JOIN pg_namespace cn ON cn.oid = c.relnamespace JOIN pg_class p ON p.oid = k.confrelid JOIN pg_namespace pn ON pn.oid = p.relnamespace WHERE k.contype = 'f' AND k.conrelid <> k.confrelid`

const sequencesSQL = `SELECT format('%I.%I', schemaname, sequencename), last_value FROM pg_sequences ORDER BY 1`

func seedSQL(table string) string {
	return "SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text), '[]')::text FROM " + table + " t"
}

// referenceOf reads what the template holds: its shape, its tables, the rows it seeds and where each sequence stands.
func referenceOf(ctx context.Context, base, template string) (*reference, error) {
	spares.Lock()
	ref := spares.refs[base]
	spares.Unlock()
	if ref != nil {
		return ref, nil
	}
	dsn, err := inDatabase(base, template)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect to the template: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if ref, err = readReference(ctx, conn); err != nil {
		return nil, err
	}
	spares.Lock()
	defer spares.Unlock()
	if spares.refs == nil {
		spares.refs = map[string]*reference{}
	}
	spares.refs[base] = ref
	return ref, nil
}

func readReference(ctx context.Context, conn *pgx.Conn) (*reference, error) {
	ref := &reference{}
	if err := conn.QueryRow(ctx, shapeSQL).Scan(&ref.shape); err != nil {
		return nil, fmt.Errorf("shape of the template: %w", err)
	}
	tables, err := column(ctx, conn, tablesSQL)
	if err != nil {
		return nil, err
	}
	if ref.rank, err = rankOf(ctx, conn, tables); err != nil {
		return nil, err
	}
	if ref.seeds, err = seedsOf(ctx, conn); err != nil {
		return nil, err
	}
	rows, err := conn.Query(ctx, sequencesSQL)
	if err != nil {
		return nil, fmt.Errorf("sequences: %w", err)
	}
	ref.sequences, err = sequenceMap(rows)
	return ref, err
}

// seedsOf is the rows, as JSON, of each table the template holds rows in.
func seedsOf(ctx context.Context, conn *pgx.Conn) (map[string]string, error) {
	written, err := column(ctx, conn, writtenSQL)
	if err != nil {
		return nil, err
	}
	seeds := map[string]string{}
	for _, table := range written {
		var rows string
		if err := conn.QueryRow(ctx, seedSQL(table)).Scan(&rows); err != nil {
			return nil, fmt.Errorf("rows of %s in the template: %w", table, err)
		}
		if rows != "[]" {
			seeds[table] = rows
		}
	}
	return seeds, nil
}

type sequenceRow struct {
	Name string
	Last *int64
}

// sequenceMap is where each sequence of rows stands, nil for one nothing has taken a number from.
func sequenceMap(rows pgx.Rows) (map[string]*int64, error) {
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sequenceRow])
	if err != nil {
		return nil, fmt.Errorf("sequences: %w", err)
	}
	out := make(map[string]*int64, len(list))
	for _, s := range list {
		out[s.Name] = s.Last
	}
	return out, nil
}

type foreignKey struct{ Child, Parent string }

// rankOf orders the tables so that each comes before the tables it refers to, or says nil when the keys run in a circle.
func rankOf(ctx context.Context, conn *pgx.Conn, tables []string) (map[string]int, error) {
	rows, err := conn.Query(ctx, referencesSQL)
	if err != nil {
		return nil, fmt.Errorf("foreign keys: %w", err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[foreignKey])
	if err != nil {
		return nil, fmt.Errorf("foreign keys: %w", err)
	}
	return ordered(tables, keys), nil
}

func ordered(tables []string, keys []foreignKey) map[string]int {
	parents := map[string][]string{}
	children := map[string]int{}
	for _, k := range keys {
		parents[k.Child] = append(parents[k.Child], k.Parent)
		children[k.Parent]++
	}
	var ready []string
	for _, table := range tables {
		if children[table] == 0 {
			ready = append(ready, table)
		}
	}
	rank := make(map[string]int, len(tables))
	for ; len(ready) > 0; ready = ready[1:] {
		rank[ready[0]] = len(rank)
		ready = append(ready, freed(parents[ready[0]], children)...)
	}
	if len(rank) != len(tables) {
		return nil
	}
	return rank
}

// freed counts one table fewer that refers to each of parents, and gives those that no table is left to refer to.
func freed(parents []string, children map[string]int) []string {
	var out []string
	for _, parent := range parents {
		if children[parent]--; children[parent] == 0 {
			out = append(out, parent)
		}
	}
	return out
}

func column(ctx context.Context, conn *pgx.Conn, sql string) ([]string, error) {
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("query %.40s: %w", sql, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("query %.40s: %w", sql, err)
	}
	return out, nil
}

var errNotReusable = errors.New("not reusable")

// emptied puts a database a test used back to what the template holds, or says why it cannot: a connection is still
// open to it, a test changed its shape, or a statement failed.
func emptied(ctx context.Context, base, template string, s *spare) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ref, err := referenceOf(ctx, base, template)
	if err != nil {
		return err
	}
	conn, err := s.connection(ctx, base)
	if err != nil {
		return err
	}
	if err := alone(ctx, conn); err != nil {
		return err
	}
	found, err := look(ctx, conn, ref)
	if err != nil {
		return err
	}
	if found.shape != ref.shape {
		return fmt.Errorf("%w: the shape of %s changed", errNotReusable, s.name)
	}
	return put(ctx, conn, ref, found)
}

// connection is the connection that empties the spare, opened when it has none that is open.
func (s *spare) connection(ctx context.Context, base string) (*pgx.Conn, error) {
	if s.conn != nil && !s.conn.IsClosed() {
		return s.conn, nil
	}
	dsn, err := inDatabase(base, s.name)
	if err != nil {
		return nil, err
	}
	if s.conn, err = pgx.Connect(ctx, dsn); err != nil {
		return nil, fmt.Errorf("connect to %s: %w", s.name, err)
	}
	return s.conn, nil
}

// looked is what a test left in a database: its shape, the tables that were ever written to, where its sequences stand
// and the seeded tables whose rows are not the template's.
type looked struct {
	shape     string
	written   []string
	sequences map[string]*int64
	changed   []string
}

// look reads all of that in one round trip.
func look(ctx context.Context, conn *pgx.Conn, ref *reference) (looked, error) {
	seeded := slices.Sorted(maps.Keys(ref.seeds))
	batch := &pgx.Batch{}
	batch.Queue(shapeSQL)
	batch.Queue(writtenSQL)
	batch.Queue(sequencesSQL)
	for _, table := range seeded {
		batch.Queue(seedSQL(table))
	}
	results := conn.SendBatch(ctx, batch)
	defer func() { _ = results.Close() }()
	var found looked
	if err := results.QueryRow().Scan(&found.shape); err != nil {
		return found, fmt.Errorf("shape: %w", err)
	}
	if err := readTables(results, &found); err != nil {
		return found, err
	}
	for _, table := range seeded {
		var have string
		if err := results.QueryRow().Scan(&have); err != nil {
			return found, fmt.Errorf("rows of %s: %w", table, err)
		}
		if have != ref.seeds[table] {
			found.changed = append(found.changed, table)
		}
	}
	return found, nil
}

func readTables(results pgx.BatchResults, found *looked) error {
	rows, err := results.Query()
	if err != nil {
		return fmt.Errorf("tables written to: %w", err)
	}
	if found.written, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return fmt.Errorf("tables written to: %w", err)
	}
	if rows, err = results.Query(); err != nil {
		return fmt.Errorf("sequences: %w", err)
	}
	found.sequences, err = sequenceMap(rows)
	return err
}

// statement is one statement and its arguments.
type statement struct {
	sql  string
	args []any
}

// put deletes what tests wrote to the tables, restores the seeded rows that changed and sets each sequence back to
// where the template left it, in one transaction.
func put(ctx context.Context, conn *pgx.Conn, ref *reference, found looked) error {
	statements := slices.Concat(deletes(ref, found), restores(ref, found), rewinds(ref, found))
	if len(statements) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, s := range statements {
		batch.Queue(s.sql, s.args...)
	}
	if err := conn.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("empty the database: %w", err)
	}
	return nil
}

// deletes empties the tables, the referencing tables first. Deleting leaves the files of the tables as they are, where a
// TRUNCATE gives each table and each of its indexes a new one, which costs more than the rows do. Keys that run in a
// circle have no order to delete in, and those tables are truncated.
func deletes(ref *reference, found looked) []statement {
	var tables []string
	for _, table := range found.written {
		if _, seeded := ref.seeds[table]; !seeded || slices.Contains(found.changed, table) {
			tables = append(tables, table)
		}
	}
	if len(tables) == 0 {
		return nil
	}
	if ref.rank == nil {
		return []statement{{sql: "TRUNCATE " + strings.Join(tables, ", ") + " CASCADE"}}
	}
	slices.SortFunc(tables, func(a, b string) int { return ref.rank[a] - ref.rank[b] })
	out := make([]statement, len(tables))
	for i, table := range tables {
		out[i] = statement{sql: "DELETE FROM " + table}
	}
	return out
}

func restores(ref *reference, found looked) []statement {
	out := make([]statement, len(found.changed))
	for i, table := range found.changed {
		out[i] = statement{sql: "INSERT INTO " + table + " OVERRIDING SYSTEM VALUE SELECT * FROM jsonb_populate_recordset(NULL::" + table + ", $1::jsonb)", args: []any{ref.seeds[table]}}
	}
	return out
}

func rewinds(ref *reference, found looked) []statement {
	var out []statement
	for name, last := range found.sequences {
		switch want := ref.sequences[name]; {
		case last == nil && want == nil, last != nil && want != nil && *last == *want:
		case want == nil:
			out = append(out, statement{sql: "ALTER SEQUENCE " + name + " RESTART"})
		default:
			out = append(out, statement{sql: "SELECT setval($1::regclass, $2, true)", args: []any{name, *want}})
		}
	}
	return out
}

// alone ends the other connections to the database and says why when any is left.
func alone(ctx context.Context, conn *pgx.Conn) error {
	for i := range 400 {
		var n int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'").Scan(&n); err != nil {
			return fmt.Errorf("look for other connections: %w", err)
		}
		if n == 0 {
			return nil
		}
		if i == 0 {
			if _, err := conn.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'"); err != nil {
				return fmt.Errorf("end other connections: %w", err)
			}
		}
		time.Sleep(500 * time.Microsecond)
	}
	return fmt.Errorf("%w: connections are still open", errNotReusable)
}
