package cmd

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	_ "modernc.org/sqlite" // The "sqlite" database driver.
)

const (
	indexFile = "index.db"

	// indexVersion must change with the schema or the replay rules. An index
	// with another version is rebuilt.
	indexVersion = 1
)

const indexSchema = `
pragma journal_mode = wal;
begin;
create table meta (
	history_key text not null,
	commits     integer not null, -- commits read from the history file
	offset      integer not null, -- bytes read from the history file
	last_sync   integer not null, -- 0 makes the next command sync
	key_checked integer not null, -- when the account last confirmed the key
	writes      integer not null  -- goes up with each change sent from this computer
);
create table items (
	uuid     text primary key,
	position integer not null, -- order of creation
	entity   text not null,
	kind     integer not null, -- itemKind
	todo     integer not null, -- 1 for a to-do that is not in the Trash
	status   integer not null,
	project  text not null,    -- direct project
	heading  text not null,
	fields   text not null     -- all fields as JSON
) without rowid;
create index items_by_kind on items (kind);
create index items_by_progress on items (todo, project, heading, status);
`

// itemKind groups items so that a command can load only what it needs.
type itemKind int

const (
	// kindActive is everything a view of open items can refer to: open to-dos,
	// repeat templates, and all projects, headings, areas, and tags.
	kindActive itemKind = iota
	kindOpenChecklist
	kindClosedChecklist
	kindClosedCopy // Closed or trashed copy of a repeating to-do.
	kindClosed     // Any other closed or trashed to-do.
)

func kindOf(item *replayedItem) itemKind {
	open := dongxi.TaskStatus(toInt(item.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
	switch {
	case item.entity == string(dongxi.EntityChecklistItem) && open:
		return kindOpenChecklist
	case item.entity == string(dongxi.EntityChecklistItem):
		return kindClosedChecklist
	case !item.hasType(dongxi.TaskTypeTask) || item.fields[dongxi.FieldRepeatRule] != nil ||
		open && !toBool(item.fields[dongxi.FieldTrashed]):
		return kindActive
	case firstString(item.fields[dongxi.FieldRepeatTemplateIDs]) != "":
		return kindClosedCopy
	default:
		return kindClosed
	}
}

// scope says which part of the state a command needs.
type scope struct {
	kinds    []itemKind // Empty loads everything.
	progress bool       // Also count the to-dos of each project.
	write    bool       // Lock out other changes, and sync first.
}

// stateIndex is a SQLite database with the current state of every item.
type stateIndex struct {
	db *sql.DB
}

type indexMeta struct {
	key                          string
	commits                      int
	offset                       int64
	lastSync, keyChecked, writes int64
}

// openIndex does not touch the disk. Errors appear on first use.
func openIndex(dir string) *stateIndex {
	dsn := url.URL{Scheme: "file", Path: filepath.Join(dir, indexFile), RawQuery: "mode=rw&_pragma=busy_timeout(10000)&_pragma=synchronous(normal)"}
	// Open only fails for an unknown driver.
	db, _ := sql.Open("sqlite", dsn.String())
	db.SetMaxOpenConns(1)
	return &stateIndex{db}
}

// recreateIndex replaces the index with an empty one. The caller holds the
// history lock. Processes that are reading the old index can finish.
func recreateIndex(dir string) *stateIndex {
	path := filepath.Join(dir, indexFile)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(path + suffix)
	}
	// Create the file first so that only the user can read it.
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Close()
	}
	ix := openIndex(dir)
	// If this fails, the next use of the index reports it.
	_, _ = ix.db.Exec(indexSchema + fmt.Sprintf("insert into meta values ('', 0, 0, 0, 0, %d); pragma user_version = %d; commit;",
		time.Now().UnixNano(), indexVersion))
	return ix
}

func (ix *stateIndex) close() { ix.db.Close() }

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

func (ix *stateIndex) meta() (indexMeta, error) { return readMeta(ix.db) }

func readMeta(db rowQuerier) (indexMeta, error) {
	var m indexMeta
	err := db.QueryRow(`select history_key, commits, offset, last_sync, key_checked, writes
		from meta, pragma_user_version where user_version = ?`, indexVersion).
		Scan(&m.key, &m.commits, &m.offset, &m.lastSync, &m.keyChecked, &m.writes)
	if err != nil {
		return m, fmt.Errorf("read index: %w", err)
	}
	return m, nil
}

// transaction runs change and saves all of it or nothing.
func (ix *stateIndex) transaction(change func(tx *indexTx)) error {
	sqlTx, err := ix.db.Begin()
	if err != nil {
		return fmt.Errorf("update index: %w", err)
	}
	defer func() { _ = sqlTx.Rollback() }()
	tx := &indexTx{Tx: sqlTx}
	change(tx)
	if tx.err == nil {
		tx.err = sqlTx.Commit()
	}
	if tx.err != nil {
		return fmt.Errorf("update index: %w", tx.err)
	}
	return nil
}

// indexTx keeps the first error and does nothing after it.
type indexTx struct {
	*sql.Tx
	err error
}

func (tx *indexTx) exec(query string, args ...any) {
	if tx.err == nil {
		_, tx.err = tx.Exec(query, args...)
	}
}

// item returns an indexed item, or nil.
func (tx *indexTx) item(uuid string) *replayedItem {
	if tx.err != nil {
		return nil
	}
	var fields []byte
	item := &replayedItem{uuid: uuid}
	err := tx.QueryRow("select position, entity, fields from items where uuid = ?", uuid).
		Scan(&item.position, &item.entity, &fields)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	tx.err = errors.Join(err, json.Unmarshal(fields, &item.fields))
	return item
}

func (tx *indexTx) save(item *replayedItem) {
	// Fields come from JSON, so they can always be encoded.
	fields, _ := json.Marshal(item.fields)
	todo := item.hasType(dongxi.TaskTypeTask) && !toBool(item.fields[dongxi.FieldTrashed])
	tx.exec("insert or replace into items values (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		item.uuid, item.position, item.entity, kindOf(item), boolToInt(todo),
		toInt(item.fields[dongxi.FieldStatus]), firstString(item.fields[dongxi.FieldProjectIDs]),
		firstString(item.fields[dongxi.FieldHeadingIDs]), string(fields))
}

// apply replays commits onto the index. Set rebuild to start with no items.
func (ix *stateIndex) apply(commits []map[string]any, meta indexMeta, rebuild bool) error {
	return ix.transaction(func(tx *indexTx) {
		replay := newReplayer()
		if rebuild {
			tx.exec("delete from items")
		} else {
			replay.find = tx.item
			if tx.err == nil {
				tx.err = tx.QueryRow("select coalesce(max(position) + 1, 0) from items").Scan(&replay.next)
			}
		}
		for _, commit := range commits {
			replay.apply(commit)
		}
		for uuid, item := range replay.items {
			if item == nil {
				tx.exec("delete from items where uuid = ?", uuid)
			} else {
				tx.save(item)
			}
		}
		tx.exec("update meta set history_key = ?, commits = ?, offset = ?, last_sync = ?, key_checked = ?",
			meta.key, meta.commits, meta.offset, meta.lastSync, meta.keyChecked)
	})
}

// markSynced records a sync, unless a change was sent since writes was read.
func (ix *stateIndex) markSynced(now time.Time, verified bool, writes int64) error {
	return ix.transaction(func(tx *indexTx) {
		tx.exec("update meta set last_sync = ? where writes = ?", now.Unix(), writes)
		if verified {
			tx.exec("update meta set key_checked = ?", now.Unix())
		}
	})
}

// markWritten records that this computer sent a change that is not in the index.
// Set newKey if the change replaced the history key.
func (ix *stateIndex) markWritten(newKey bool) error {
	return ix.transaction(func(tx *indexTx) {
		tx.exec("update meta set last_sync = 0, writes = writes + 1")
		if newKey {
			tx.exec("update meta set key_checked = 0")
		}
	})
}

// load reads the requested items from one snapshot of the index.
func (ix *stateIndex) load(want scope) (*thingsState, indexMeta, error) {
	fail := func(err error) (*thingsState, indexMeta, error) {
		return nil, indexMeta{}, fmt.Errorf("read index: %w", err)
	}
	tx, err := ix.db.Begin()
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()
	meta, metaErr := readMeta(tx)

	query := "select uuid, position, entity, fields from items"
	var args []any
	if len(want.kinds) > 0 {
		for _, kind := range want.kinds {
			args = append(args, kind)
		}
		query += " where kind in (?" + strings.Repeat(", ?", len(args)-1) + ")"
	}
	var items []replayedItem
	itemsErr := eachRow(tx, query, args, func(rows *sql.Rows) error {
		var item replayedItem
		var fields []byte
		err := rows.Scan(&item.uuid, &item.position, &item.entity, &fields)
		err = errors.Join(err, json.Unmarshal(fields, &item.fields))
		items = append(items, item)
		return err
	})
	sortByPosition(items)
	s := buildState(items)

	var progressErr error
	if want.progress {
		s.progress = make(map[string]projectCount)
		progressErr = eachRow(tx, `select coalesce(nullif(todo.project, ''), heading.project, ''), count(*), sum(todo.status = ?)
			from items todo left join items heading on heading.uuid = todo.heading
			where todo.todo = 1 group by 1`, []any{int(dongxi.TaskStatusCompleted)}, func(rows *sql.Rows) error {
			var project string
			var count projectCount
			err := rows.Scan(&project, &count.total, &count.completed)
			s.progress[project] = count
			return err
		})
	}
	if err := errors.Join(metaErr, itemsErr, progressErr); err != nil {
		return fail(err)
	}
	return s, meta, nil
}

func eachRow(tx *sql.Tx, query string, args []any, read func(*sql.Rows) error) error {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() && err == nil {
		err = read(rows)
	}
	return errors.Join(err, rows.Err())
}
