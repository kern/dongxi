package cmd

import (
	"encoding/json"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

// destinationAfter applies a commit to an item's fields and returns the list
// that the result appears in.
func destinationAfter(t *testing.T, fields map[string]any, commits ...dongxi.CommitItem) string {
	t.Helper()
	result := copyMap(fields)
	for _, commit := range commits {
		// Go through JSON, as a real commit does.
		data, err := json.Marshal(commit.P)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
	}
	return taskDestination(result, nowFunc())
}

func TestAnytimeIsNotToday(t *testing.T) {
	task := makeTask("task-1", "Task", withToday, func(p map[string]any) {
		p[dongxi.FieldDestination] = float64(dongxi.TaskDestinationAnytime)
		p[dongxi.FieldScheduledDate] = p[dongxi.FieldTodayIndexRef]
		p[dongxi.FieldStartBucket] = float64(1)
	})
	fields := task["task-1"].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any)
	if got := destinationAfter(t, fields); got != "today" {
		t.Fatalf("task starts in %s, want today", got)
	}

	for _, want := range []string{"anytime", "today"} {
		t.Run("move to "+want, func(t *testing.T) {
			mock := setupMockState(t, []map[string]any{task})
			if err := runWithFlags(t, moveCmd, []string{"task-1"}, map[string]string{"destination": want}); err != nil {
				t.Fatal(err)
			}
			commit := mock.lastCommit["task-1"]
			if got := destinationAfter(t, fields, commit); got != want || commit.P[dongxi.FieldStartBucket] != 0 {
				t.Errorf("moved to %s with payload %v", got, commit.P)
			}
		})
		t.Run("batch move to "+want, func(t *testing.T) {
			mock := setupMockState(t, []map[string]any{task})
			setStdin(t, `[{"op":"move","uuid":"task-1","destination":"`+want+`"}]`)
			if err := runBatch(batchCmd, nil); err != nil {
				t.Fatal(err)
			}
			if got := destinationAfter(t, fields, mock.lastCommit["task-1"]); got != want {
				t.Errorf("moved to %s", got)
			}
		})
		t.Run("create in "+want, func(t *testing.T) {
			client := &recordingClient{mockClient: setupMockState(t, nil)}
			orig := stateLoader
			stateLoader = clientLoader{orig, client}
			t.Cleanup(func() { stateLoader = orig })
			if err := runWithFlags(t, createCmd, nil, map[string]string{"title": "New", "destination": want}); err != nil {
				t.Fatal(err)
			}
			if got := destinationAfter(t, map[string]any{}, client.commits...); got != want {
				t.Errorf("created in %s", got)
			}
		})
	}
}

// recordingClient keeps every commit, since create makes two.
type recordingClient struct {
	*mockClient
	commits []dongxi.CommitItem
}

func (c *recordingClient) Commit(key string, index int, items map[string]dongxi.CommitItem) (*dongxi.CommitResponse, error) {
	for _, item := range items {
		c.commits = append(c.commits, item)
	}
	return c.mockClient.Commit(key, index, items)
}

type clientLoader struct {
	StateLoader
	client CloudClient
}

func (l clientLoader) LoadState(want scope) (*thingsState, CloudClient, string, error) {
	s, _, key, err := l.StateLoader.LoadState(want)
	return s, l.client, key, err
}
