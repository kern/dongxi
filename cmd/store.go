package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"github.com/kern/dongxi/dongxi"
)

const (
	historyFile = "history.jsonl" // Source of truth: a header line, then one line per commit.
	legacyFile  = "history.json"  // Written by older versions. Imported once, never changed.

	// keyCheckInterval limits how long a sync trusts the saved history key.
	// After a reset, the old key might keep answering without new changes.
	keyCheckInterval = time.Hour
)

// lockTimeout is how long to wait for another dongxi process.
var lockTimeout = 30 * time.Second

var errHistoryReplaced = errors.New("the Things Cloud history was replaced during this sync: run the command again")

// store keeps the Things Cloud history on disk. The history file only grows,
// and the index holds the current state of each item. The index can always be
// rebuilt from the history file.
//
// Any number of processes can use the store. Everything that writes holds the
// history lock, which the system releases if the process dies. Readers do not
// lock: they read one snapshot of the index.
type store struct {
	dir   string
	index *stateIndex
	meta  indexMeta // As of the last time this process checked the index.
}

// historyHeader is the first line of the history file.
type historyHeader struct {
	HistoryKey string `json:"history-key"`
}

// openStore opens the store and brings the index up to date with the history.
func openStore() (*store, error) {
	dir, err := dongxi.ConfigDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create config directory: %w", err)
	}
	st := &store{dir: dir, index: openIndex(dir)}
	if st.indexed() {
		return st, nil
	}
	if err := st.locked(func() error { return nil }); err != nil {
		st.close()
		return nil, err
	}
	return st, nil
}

func (st *store) close() { st.index.close() }

func (st *store) path(name string) string { return filepath.Join(st.dir, name) }

// indexed reports whether the index covers the whole history file.
func (st *store) indexed() bool {
	meta, err := st.index.meta()
	if err != nil {
		return false
	}
	st.meta = meta
	header, size, err := st.readHeader()
	if errors.Is(err, os.ErrNotExist) {
		_, legacyErr := os.Stat(st.path(legacyFile))
		return meta.key == "" && errors.Is(legacyErr, os.ErrNotExist)
	}
	return err == nil && header.HistoryKey == meta.key && size == meta.offset
}

// readHeader returns the first line of the history file and the file size.
func (st *store) readHeader() (historyHeader, int64, error) {
	var header historyHeader
	file, err := os.Open(st.path(historyFile))
	if err != nil {
		return header, 0, err
	}
	defer file.Close()
	size, err := file.Seek(0, io.SeekEnd)
	if err == nil {
		err = json.NewDecoder(io.NewSectionReader(file, 0, size)).Decode(&header)
	}
	return header, size, err
}

// locked runs change while no other process can write to the store. It updates
// the index before and after.
func (st *store) locked(change func() error) error {
	lock, err := acquireLock(st.path("history.lock"))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	// Another process may have replaced the index file.
	st.index.close()
	st.index = openIndex(st.dir)
	if err := st.catchUp(); err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	return st.catchUp()
}

func acquireLock(path string) (*flock.Flock, error) {
	lock := flock.New(path, flock.SetPermissions(0o600))
	ctx, cancel := context.WithTimeout(context.Background(), lockTimeout)
	defer cancel()
	if _, err := lock.TryLockContext(ctx, 10*time.Millisecond); err != nil {
		return nil, fmt.Errorf("wait for another dongxi command to finish: %w", err)
	}
	return lock, nil
}

// catchUp adds history that is missing from the index. The caller holds the lock.
func (st *store) catchUp() error {
	if st.indexed() {
		return nil
	}
	if _, err := os.Stat(st.path(historyFile)); errors.Is(err, os.ErrNotExist) {
		if err := st.importLegacy(); err != nil {
			return err
		}
	}
	err := st.indexHistory()
	if err != nil {
		// The index is disposable, so replace one that cannot be used.
		st.index.close()
		st.index = recreateIndex(st.dir)
		err = st.indexHistory()
	}
	return err
}

// importLegacy converts the history file of older versions.
func (st *store) importLegacy() error {
	var legacy struct {
		HistoryKey string            `json:"history_key"`
		Items      []json.RawMessage `json:"items"`
	}
	data, err := os.ReadFile(st.path(legacyFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read old history: %w", err)
	}
	if json.Unmarshal(data, &legacy) != nil || legacy.HistoryKey == "" {
		return nil
	}
	return st.replaceHistory(legacy.HistoryKey, legacy.Items)
}

// indexHistory adds the part of the history file that follows the index.
func (st *store) indexHistory() error {
	meta, err := st.index.meta()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(st.path(historyFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read history: %w", err)
	}
	// A process that stopped while writing can leave part of a line behind.
	// The next sync fetches that commit again.
	if complete := bytes.LastIndexByte(data, '\n') + 1; complete < len(data) {
		data = data[:complete]
		if err := os.Truncate(st.path(historyFile), int64(complete)); err != nil {
			return fmt.Errorf("repair history: %w", err)
		}
	}
	var header historyHeader
	first, _, _ := bytes.Cut(data, []byte("\n"))
	if len(data) > 0 {
		if err := json.Unmarshal(first, &header); err != nil {
			return fmt.Errorf("read %s (delete it to download the history again): %w", historyFile, err)
		}
	}
	rebuild := header.HistoryKey != meta.key || meta.offset > int64(len(data)) || meta.offset == 0
	if rebuild {
		meta = indexMeta{key: header.HistoryKey, writes: meta.writes, offset: int64(min(len(first)+1, len(data)))}
	}
	var commits []map[string]any
	lines := bufio.NewReader(bytes.NewReader(data[meta.offset:]))
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			break
		}
		var commit map[string]any
		if err := json.Unmarshal(line, &commit); err != nil {
			return fmt.Errorf("read commit %d in %s (delete it to download the history again): %w", meta.commits+len(commits), historyFile, err)
		}
		commits = append(commits, commit)
	}
	meta.commits += len(commits)
	meta.offset = int64(len(data))
	if err := st.index.apply(commits, meta, rebuild); err != nil {
		return err
	}
	st.meta = meta
	return nil
}

// replaceHistory starts a new history file and keeps the old one.
func (st *store) replaceHistory(key string, commits []json.RawMessage) error {
	header, _ := json.Marshal(historyHeader{key})
	path := st.path(historyFile)
	temp := path + ".new"
	os.Remove(temp) // Left behind if a process stopped here.
	if err := appendLines(temp, append([]json.RawMessage{header}, commits...)); err != nil {
		return err
	}
	old := st.path(fmt.Sprintf("history-until-%d.jsonl", time.Now().UnixNano()))
	err := os.Link(path, old)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		err = os.Rename(temp, path)
	}
	return err
}

// appendLines adds one line per value, which must be valid JSON, and waits until they are on disk.
func appendLines(path string, lines []json.RawMessage) error {
	var data bytes.Buffer
	for _, line := range lines {
		_ = json.Compact(&data, line)
		data.WriteByte('\n')
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("write history: %w", err)
	}
	_, err = file.Write(data.Bytes())
	return errors.Join(err, file.Sync(), file.Close())
}

// fetched is the result of asking Things Cloud for changes after commit start.
type fetched struct {
	key      string
	verified bool // The account confirmed the key.
	start    int
	commits  []json.RawMessage
}

// sync fetches new commits. It does not hold a lock while it waits for the
// network. Set verify to confirm the history key with the account first.
func (st *store) sync(client *dongxi.Client, verify bool) (*syncResult, error) {
	meta := st.meta
	got := fetched{key: meta.key, start: meta.commits}
	got.verified = verify || meta.key == "" || time.Since(time.Unix(meta.keyChecked, 0)) >= keyCheckInterval
	if !got.verified {
		var err error
		got.commits, err = client.GetHistoryItemsFrom(got.key, got.start)
		// The key might be out of date.
		got.verified = err != nil
	}
	if got.verified {
		acct, err := client.GetAccount(client.Email())
		if err != nil {
			return nil, fmt.Errorf("fetch account: %w", err)
		}
		if acct.HistoryKey != got.key {
			got.key, got.start = acct.HistoryKey, 0
		}
		got.commits, err = client.GetHistoryItemsFrom(got.key, got.start)
		if err != nil {
			return nil, fmt.Errorf("fetch history: %w", err)
		}
	}
	return st.save(got, meta.writes)
}

// save adds fetched commits to the history. Another process may have saved some
// of them already. The data counts as fresh only if this computer sent no
// change since writes was read, because the fetch might have missed that change.
func (st *store) save(got fetched, writes int64) (*syncResult, error) {
	result := &syncResult{cachedBefore: got.start}
	for _, raw := range got.commits {
		var commit map[string]any
		if err := json.Unmarshal(raw, &commit); err != nil {
			return nil, fmt.Errorf("read new commit: %w", err)
		}
		result.newItems = append(result.newItems, commit)
	}
	err := st.locked(func() error {
		var err error
		switch {
		case got.key == st.meta.key && got.start <= st.meta.commits:
			if missing := got.commits[min(st.meta.commits-got.start, len(got.commits)):]; len(missing) > 0 {
				err = appendLines(st.path(historyFile), missing)
			}
		case got.start == 0:
			err = st.replaceHistory(got.key, got.commits)
		default:
			err = errHistoryReplaced
		}
		if err == nil {
			err = st.catchUp()
		}
		if err == nil {
			err = st.index.markSynced(time.Now(), got.verified, writes)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	result.totalItems = st.meta.commits
	return result, nil
}

// expire makes the next command sync, in this and every other process. Set
// newKey if the history key has changed.
func (st *store) expire(newKey bool) error {
	// locked opens the index again, so look it up inside.
	return st.locked(func() error { return st.index.markWritten(newKey) })
}
