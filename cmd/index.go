package cmd

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kern/dongxi/dongxi"
	_ "modernc.org/sqlite" // The "sqlite" database driver.
)

const (
	indexFile = "index.db"

	// indexVersion must change with the schema or the replay rules. An index
	// with another version is rebuilt.
	indexVersion = 2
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
	type     integer not null, -- type of a task entity, otherwise -1
	status   integer not null,
	trashed  integer not null,
	tagged   integer not null, -- 1 for a task entity with tags of its own
	project  text not null,    -- direct project
	heading  text not null,
	area     text not null,    -- direct area
	template text not null,    -- repeat template of a copy
	task     text not null,    -- to-do of a checklist item
	stopped  real not null,
	fields   text not null     -- all fields as JSON
) without rowid;
create index items_by_kind on items (kind, status);
create index items_by_group on items (status, trashed, project, heading, template, area, stopped, kind) where kind >= 3;
create index items_by_stop on items (stopped desc, uuid) where kind >= 3;
create index items_by_task on items (task, status) where task <> '';
create index items_by_project on items (project) where project <> '';
create index items_by_heading on items (heading) where heading <> '';
create index items_with_tags on items (tagged) where tagged = 1;
create table texts (
	uuid   text primary key,
	title  text not null,
	notes  text not null,
	folded text not null -- title and notes in lower case
) without rowid;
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
	f := item.fields
	kind := -1
	if item.isTaskEntity() {
		kind = toInt(f[dongxi.FieldType])
	}
	task := ""
	if item.entity == string(dongxi.EntityChecklistItem) {
		task = firstString(f[dongxi.FieldTaskIDs])
	}
	tagged := item.isTaskEntity() && len(toStringSlice(f[dongxi.FieldTagIDs])) > 0
	// Fields come from JSON, so they can always be encoded.
	fields, _ := json.Marshal(f)
	tx.exec("insert or replace into items values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		item.uuid, item.position, item.entity, kindOf(item), kind,
		toInt(f[dongxi.FieldStatus]), boolToInt(toBool(f[dongxi.FieldTrashed])), boolToInt(tagged),
		firstString(f[dongxi.FieldProjectIDs]), firstString(f[dongxi.FieldHeadingIDs]),
		firstString(f[dongxi.FieldAreaIDs]), firstString(f[dongxi.FieldRepeatTemplateIDs]),
		task, toFloat(f[dongxi.FieldStopDate]), string(fields))
	title, notes := toStr(f[dongxi.FieldTitle]), dongxi.NoteText(f[dongxi.FieldNote])
	tx.exec("insert or replace into texts values (?, ?, ?, ?)", item.uuid, title, notes, strings.ToLower(title+"\n"+notes))
}

// apply replays commits onto the index. Set rebuild to start with no items.
func (ix *stateIndex) apply(commits []map[string]any, meta indexMeta, rebuild bool) error {
	return ix.transaction(func(tx *indexTx) {
		replay := newReplayer()
		if rebuild {
			tx.exec("delete from items")
			tx.exec("delete from texts")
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
				tx.exec("delete from texts where uuid = ?", uuid)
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
	if want.partial {
		query += " where uuid in (select uuid from items where kind = 0"
		for _, filter := range want.rows {
			query += " union select uuid from items where " + filter.where
			args = append(args, filter.args...)
		}
		query += ")"
	}
	var items []replayedItem
	var fields [][]byte
	itemsErr := eachRow(tx, query, args, func(rows *sql.Rows) error {
		var item replayedItem
		var data []byte
		err := rows.Scan(&item.uuid, &item.position, &item.entity, &data)
		items, fields = append(items, item), append(fields, data)
		return err
	})
	decodeErr := decodeFields(items, fields)
	sortByPosition(items)
	s := buildState(items)

	var groupsErr, checklistsErr error
	if want.groups != noGroups {
		s.groups = []todoGroup{}
		groupsErr = eachRow(tx, want.groups.query(), nil, func(rows *sql.Rows) error {
			var status, trashed, period, count int
			var project, heading, template, area string
			var lastStop float64
			err := rows.Scan(&status, &trashed, &project, &heading, &template, &area, &period, &count, &lastStop)
			s.groups = append(s.groups, newTodoGroup(status, trashed, count, project, heading, template, area, lastStop))
			return err
		})
	}
	if want.checklists {
		s.hasChecklist = make(map[string]bool)
		checklistsErr = eachRow(tx, "select distinct task from items where task <> ''", nil, func(rows *sql.Rows) error {
			var task string
			err := rows.Scan(&task)
			s.hasChecklist[task] = true
			return err
		})
	}
	if err := errors.Join(metaErr, itemsErr, decodeErr, groupsErr, checklistsErr); err != nil {
		return fail(err)
	}
	return s, meta, nil
}

// decodeFields decodes the fields of each item, on several CPUs if there are many.
func decodeFields(items []replayedItem, fields [][]byte) error {
	const chunk = 500
	errs := make([]error, len(items)/chunk+1)
	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	for start := 0; start < len(items); start += chunk {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			for i := start; i < min(start+chunk, len(items)); i++ {
				errs[start/chunk] = errors.Join(errs[start/chunk], json.Unmarshal(fields[i], &items[i].fields))
			}
			<-slots
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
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
