package cmd

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

func makeTask7(uuid, title string, opts ...func(map[string]any)) map[string]any {
	item := makeTask(uuid, title, opts...)
	item[uuid].(map[string]any)[dongxi.CommitKeyEntity] = string(dongxi.EntityTask7)
	return item
}

// runWithFlags runs a command with flags set, then restores their defaults.
func runWithFlags(t *testing.T, cmd *cobra.Command, args []string, flags map[string]string) error {
	t.Helper()
	for name, value := range flags {
		flag := cmd.Flags().Lookup(name)
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		})
	}
	return cmd.RunE(cmd, args)
}

func setStdin(t *testing.T, input string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, input); err != nil {
		t.Fatal(err)
	}
	w.Close()
	orig := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = orig; r.Close() })
}

func TestTask7Edits(t *testing.T) {
	tests := []struct {
		name  string
		cmd   *cobra.Command
		args  []string
		flags map[string]string
	}{
		{"complete", completeCmd, []string{"task-1"}, nil},
		{"cancel", cancelCmd, []string{"task-1"}, nil},
		{"reopen", reopenCmd, []string{"task-1"}, nil},
		{"trash", trashCmd, []string{"task-1"}, nil},
		{"untrash", untrashCmd, []string{"task-1"}, nil},
		{"edit", editCmd, []string{"task-1"}, map[string]string{"title": "New"}},
		{"move", moveCmd, []string{"task-1"}, map[string]string{"destination": "someday"}},
		{"convert", convertCmd, []string{"task-1"}, map[string]string{"to": "project"}},
		{"repeat", repeatCmd, []string{"task-1"}, map[string]string{"every": "1 daily"}},
		{"reorder", reorderCmd, []string{"task-1"}, map[string]string{"top": "true"}},
		{"duplicate", duplicateCmd, []string{"task-1"}, nil},
		{"tag", tagCmd, []string{"task-1", "tag-1"}, nil},
		{"untag", untagCmd, []string{"task-1", "tag-2"}, nil},
		{"checklist add", checklistAddCmd, []string{"task-1", "Step"}, nil},
		{"checklist to-tasks", checklistToTasksCmd, []string{"task-1"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := setupMockState(t, []map[string]any{
				makeTag("tag-1", "One"),
				makeTag("tag-2", "Two"),
				makeTask7("task-1", "Repeating chore", func(p map[string]any) { p[dongxi.FieldTagIDs] = []any{"tag-2"} }),
				makeChecklistItem("check-1", "Step", "task-1"),
			})
			if err := runWithFlags(t, tt.cmd, tt.args, tt.flags); err != nil {
				t.Fatal(err)
			}
			if tt.name == "duplicate" {
				for uuid, item := range mock.lastCommit {
					if item.E != dongxi.EntityTask7 && item.E != dongxi.EntityChecklistItem {
						t.Errorf("%s committed as %s", uuid, item.E)
					}
				}
				return
			}
			if got := mock.lastCommit["task-1"].E; got != dongxi.EntityTask7 {
				t.Errorf("committed as %q, want Task7", got)
			}
		})
	}
}

func TestTask7Batch(t *testing.T) {
	for _, op := range []string{
		`{"op":"complete","uuid":"task-1"}`,
		`{"op":"reopen","uuid":"task-1"}`,
		`{"op":"cancel","uuid":"task-1"}`,
		`{"op":"trash","uuid":"task-1"}`,
		`{"op":"untrash","uuid":"task-1"}`,
		`{"op":"move","uuid":"task-1","destination":"someday"}`,
		`{"op":"tag","uuid":"task-1","tag":"tag-1"}`,
		`{"op":"untag","uuid":"task-1","tag":"tag-1"}`,
		`{"op":"edit","uuid":"task-1","title":"New"}`,
		`{"op":"convert","uuid":"task-1","to":"project"}`,
	} {
		mock := setupMockState(t, []map[string]any{makeTag("tag-1", "One"), makeTask7("task-1", "Chore")})
		setStdin(t, "["+op+"]")
		if err := runBatch(batchCmd, nil); err != nil {
			t.Errorf("%s: %v", op, err)
		} else if got := mock.lastCommit["task-1"].E; got != dongxi.EntityTask7 {
			t.Errorf("%s: committed as %q, want Task7", op, got)
		}
	}
}

func TestReorderRejectsNonTask(t *testing.T) {
	setupMockState(t, []map[string]any{makeArea("area-1", "Home")})
	err := runWithFlags(t, reorderCmd, []string{"area-1"}, map[string]string{"top": "true"})
	if err == nil || !strings.Contains(err.Error(), "not a task") {
		t.Errorf("error = %v", err)
	}
}
