package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kern/dongxi/dongxi"
)

// CloudClient is the interface for Things Cloud API operations.
// *dongxi.Client satisfies this interface.
type CloudClient interface {
	GetHistory(historyKey string) (*dongxi.HistoryInfo, error)
	Commit(historyKey string, ancestorIndex int, items map[string]dongxi.CommitItem) (*dongxi.CommitResponse, error)
	ResetHistory(email string) (*dongxi.ResetResponse, error)
	GetAccount(email string) (*dongxi.Account, error)
	Email() string
}

// StateLoader loads the Things Cloud state. Tests can replace this
// with a mock implementation.
type StateLoader interface {
	LoadState(want scope) (*thingsState, CloudClient, string, error)
}

// realStateLoader is the production implementation that talks to the Things Cloud API.
type realStateLoader struct{}

func (realStateLoader) LoadState(want scope) (*thingsState, CloudClient, string, error) {
	cfg, err := dongxi.LoadConfig()
	if err != nil {
		return nil, nil, "", err
	}
	if want.write {
		if err := lockWrites(); err != nil {
			return nil, nil, "", err
		}
	}
	st, err := openStore()
	if err != nil {
		return nil, nil, "", err
	}
	defer st.close()
	client := dongxi.NewClient(cfg.Email, cfg.Password)
	stale := time.Since(time.Unix(st.meta.lastSync, 0)) >= time.Duration(cfg.SyncInterval())*time.Second
	switch {
	case flagSkipSync:
		if st.meta.commits == 0 {
			return nil, nil, "", fmt.Errorf("no cached data — run 'dongxi sync' first")
		}
	case flagSync || want.write || stale || st.meta.commits == 0:
		if _, err := st.sync(client, flagSync || want.write); err != nil {
			return nil, nil, "", err
		}
	}

	s, meta, err := st.index.load(want)
	if err != nil {
		return nil, nil, "", err
	}
	cloud := &storeClient{Client: client}
	if want.write && !flagSkipSync {
		cloud.base = &meta.commits
	}
	return s, cloud, meta.key, nil
}

// stateLoader is the active StateLoader. Tests replace this.
var stateLoader StateLoader = realStateLoader{}

// loadState loads everything.
func loadState() (*thingsState, CloudClient, string, error) {
	return loadScope(scope{})
}

// loadScope loads only the items that a command needs.
func loadScope(want scope) (*thingsState, CloudClient, string, error) {
	return stateLoader.LoadState(want)
}

// loadStateForWrite syncs first unless --skip-sync is set, so a change is never
// based on data that another device has since replaced.
func loadStateForWrite() (*thingsState, CloudClient, string, error) {
	return loadScope(scope{write: true})
}

// writeLock is held from before a change is prepared until this process exits,
// so changes from this computer are made one after another.
var writeLock *flock.Flock

func lockWrites() error {
	dir, err := dongxi.ConfigDir()
	if err != nil {
		return err
	}
	if writeLock != nil {
		_ = writeLock.Unlock()
	}
	writeLock, err = acquireLock(filepath.Join(dir, "write.lock"))
	return err
}

// storeClient keeps the store in step with changes sent to Things Cloud.
type storeClient struct {
	*dongxi.Client
	// base is the commit that the loaded state includes. A change is based on
	// this one, not on the newest, so Things Cloud can refuse it if another
	// device changed something in between. It applies to the first change only.
	base *int
}

func (c *storeClient) GetHistory(historyKey string) (*dongxi.HistoryInfo, error) {
	if c.base != nil {
		return &dongxi.HistoryInfo{LatestServerIndex: *c.base}, nil
	}
	return c.Client.GetHistory(historyKey)
}

func (c *storeClient) Commit(historyKey string, ancestorIndex int, items map[string]dongxi.CommitItem) (*dongxi.CommitResponse, error) {
	defer c.expire(false)
	return c.Client.Commit(historyKey, ancestorIndex, items)
}

func (c *storeClient) ResetHistory(email string) (*dongxi.ResetResponse, error) {
	defer c.expire(true)
	return c.Client.ResetHistory(email)
}

// expire makes the next command sync.
func (c *storeClient) expire(newKey bool) {
	c.base = nil
	st, err := openStore()
	if err == nil {
		err = st.expire(newKey)
		st.close()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: the next command might not show this change. Use --sync: %v\n", err)
	}
}

// thingsState holds the fully replayed state from Things Cloud history.
type thingsState struct {
	items  []replayedItem
	byUUID map[string]*replayedItem

	// Convenience lookups.
	areas    map[string]*replayedItem // uuid -> Area3
	projects map[string]*replayedItem // uuid -> Task6 with tp=1

	groups []todoGroup // Closed and trashed to-dos, if they are counted instead of loaded.

	// Set on first use, or when only part of the state is loaded.
	progress     map[string]projectCount // project uuid -> to-dos outside the Trash
	hasChecklist map[string]bool         // uuids of to-dos with a checklist
}

type projectCount struct{ total, completed int }

// buildState creates a thingsState from replayed items.
func buildState(items []replayedItem) *thingsState {
	s := &thingsState{
		items:    items,
		byUUID:   make(map[string]*replayedItem, len(items)),
		areas:    make(map[string]*replayedItem),
		projects: make(map[string]*replayedItem),
	}
	for i := range s.items {
		item := &s.items[i]
		s.byUUID[item.uuid] = item
		switch {
		case item.entity == string(dongxi.EntityArea):
			s.areas[item.uuid] = item
		case item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject):
			s.projects[item.uuid] = item
		}
	}
	return s
}

// parentProjectID finds the project through a direct link or a project heading.
func (s *thingsState) parentProjectID(item *replayedItem) string {
	if projectID := firstString(item.fields[dongxi.FieldProjectIDs]); projectID != "" {
		return projectID
	}
	heading := s.byUUID[firstString(item.fields[dongxi.FieldHeadingIDs])]
	if heading != nil {
		return firstString(heading.fields[dongxi.FieldProjectIDs])
	}
	return ""
}

func (s *thingsState) itemAreaID(item *replayedItem) string {
	if area := firstString(item.fields[dongxi.FieldAreaIDs]); area != "" {
		return area
	}
	if project := s.projects[s.parentProjectID(item)]; project != nil {
		return firstString(project.fields[dongxi.FieldAreaIDs])
	}
	return ""
}

// isInProjectInSameArea reports whether the area already displays the item
// through its project. A direct assignment to another area takes precedence.
func (s *thingsState) isInProjectInSameArea(item *replayedItem) bool {
	project := s.projects[s.parentProjectID(item)]
	return project != nil && s.itemAreaID(project) == s.itemAreaID(item)
}

func taskDeadline(fields map[string]any) float64 {
	deadline := toFloat(fields[dongxi.FieldDeadline])
	if deadline == float64(dongxi.RepeatEndNever) {
		return 0
	}
	return deadline
}

// areaTitle returns the title for an area UUID, or "".
func (s *thingsState) areaTitle(uuid string) string {
	if a, ok := s.areas[uuid]; ok {
		return toStr(a.fields[dongxi.FieldTitle])
	}
	return ""
}

// projectTitle returns the title for a project UUID, or "".
func (s *thingsState) projectTitle(uuid string) string {
	if p, ok := s.projects[uuid]; ok {
		return toStr(p.fields[dongxi.FieldTitle])
	}
	return ""
}

// projectProgress returns (total, completed) task counts for a project.
func (s *thingsState) projectProgress(projectUUID string) (int, int) {
	if s.progress == nil {
		s.progress = make(map[string]projectCount)
		s.eachItem(func(item *replayedItem, n int) {
			if !item.hasType(dongxi.TaskTypeTask) || toBool(item.fields[dongxi.FieldTrashed]) {
				return
			}
			project := s.parentProjectID(item)
			count := s.progress[project]
			count.total += n
			if toInt(item.fields[dongxi.FieldStatus]) == int(dongxi.TaskStatusCompleted) {
				count.completed += n
			}
			s.progress[project] = count
		})
	}
	count := s.progress[projectUUID]
	return count.total, count.completed
}

// headingsForProject returns all headings within a project, in order.
func (s *thingsState) headingsForProject(projectUUID string) []replayedItem {
	var result []replayedItem
	for _, item := range s.items {
		if !item.isTaskEntity() {
			continue
		}
		if toInt(item.fields[dongxi.FieldType]) != int(dongxi.TaskTypeHeading) {
			continue
		}
		if firstString(item.fields[dongxi.FieldProjectIDs]) != projectUUID {
			continue
		}
		result = append(result, item)
	}
	return result
}

// isOrphanedByTrashedParent returns true if a task's action group or heading
// belongs to a trashed or deleted project, which causes Things to hide the task.
func (s *thingsState) isOrphanedByTrashedParent(item *replayedItem) bool {
	// Check action group: if the agr heading's parent project is trashed, the task is effectively trashed.
	for _, agrUUID := range toStringSlice(item.fields[dongxi.FieldHeadingIDs]) {
		if heading, ok := s.byUUID[agrUUID]; ok {
			if projUUID := firstString(heading.fields[dongxi.FieldProjectIDs]); projUUID != "" {
				if proj, ok := s.byUUID[projUUID]; ok {
					if toBool(proj.fields[dongxi.FieldTrashed]) {
						return true
					}
				}
			}
		}
	}
	// Check direct project: if the task's project is trashed, the task is effectively trashed.
	if projUUID := firstString(item.fields[dongxi.FieldProjectIDs]); projUUID != "" {
		if proj, ok := s.byUUID[projUUID]; ok {
			if toBool(proj.fields[dongxi.FieldTrashed]) {
				return true
			}
		}
	}
	return false
}

// firstString returns the first string from a []any field, or "".
func firstString(v any) string {
	if arr, ok := v.([]any); ok && len(arr) > 0 {
		if s, ok := arr[0].(string); ok {
			return s
		}
	}
	return ""
}

// printJSON encodes v as indented JSON to stdout.
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// isToday returns true if an open Anytime task belongs in the Today view.
// Things shows a task in Today when it has a todayIndex set, or when its
// scheduled date is today or earlier.
func isToday(fields map[string]any, now time.Time) bool {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tomorrow := todayStart.AddDate(0, 0, 1)

	// Has todayIndex set — but only counts if todayIndexRef is today.
	if ti := toFloat(fields[dongxi.FieldTodayIndex]); ti != 0 {
		if tir := toFloat(fields[dongxi.FieldTodayIndexRef]); tir > 0 {
			ref := time.Unix(int64(tir), 0).UTC()
			if !ref.Before(todayStart) && ref.Before(tomorrow) {
				return true
			}
		}
	}
	// Scheduled date is today or earlier.
	if sr := toFloat(fields[dongxi.FieldScheduledDate]); sr > 0 {
		scheduled := time.Unix(int64(sr), 0).UTC()
		if scheduled.Before(tomorrow) {
			return true
		}
	}
	return false
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// resolveUUID finds an item by full or partial UUID prefix.
func (s *thingsState) resolveUUID(query string) (*replayedItem, error) {
	if item, ok := s.byUUID[query]; ok {
		return item, nil
	}
	// Try prefix match.
	var matches []*replayedItem
	for uuid, item := range s.byUUID {
		if strings.HasPrefix(uuid, query) {
			matches = append(matches, item)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no item found matching %q", query)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("ambiguous UUID prefix %q: matches %d items", query, len(matches))
	}
}
