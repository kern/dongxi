# dongxi

A comprehensive command-line interface for [Things Cloud](https://culturedcode.com/things/).

> **dongxi** (东西) means "thing" or "stuff" in Mandarin Chinese.

`dongxi` talks directly to the Things Cloud sync API, so you can read, create,
edit, and manipulate your Things data from the terminal — no Things app
required. It works offline against a local cache of your sync history and
commits changes back to the cloud.

## Features

- **Full CRUD** over tasks, projects, areas, tags, headings, and checklist items
- **Views** for inbox, today, upcoming, someday, evening, logbook, and trash
- **Tagging**, moving, reordering, repeating, and duplicating tasks
- **Search & query** across titles, notes, and metadata with regexp support
- **Export** your data as JSON or CSV
- **Batch operations** for applying multiple changes in one sync
- **Summary view** that returns a single JSON snapshot of everything — useful
  as context for LLMs
- **JSON output** on every command via the global `--json` flag
- **Agent-friendly** — every command supports `--json` and the output is
  designed for programmatic consumption by AI agents and scripts

## Using dongxi with AI agents

Every command outputs structured JSON via the `--json` flag, making `dongxi`
an ideal tool for AI agents (Claude, GPT, custom agents, etc.) that need to
read and manage your task list. The `summary` command is specifically designed
to give an LLM a complete picture of your Things database in a single call.

### Giving an agent read access to your tasks

```sh
# Feed your full task database into an LLM as context
dongxi summary --json | llm "What should I focus on today?"

# Get structured project data for planning
dongxi projects --json | llm "Which project has the most open tasks?"

# Search for relevant tasks
dongxi query --tag work --status open --json | llm "Prioritize these tasks"
```

### Letting an agent manage your tasks

```sh
# An agent can create tasks
dongxi create --title "Review Q3 report" --when today --tag work

# Complete tasks by UUID
dongxi complete BxK9mR4nTqWpYs1234

# Batch multiple operations in a single sync (great for agent tool use)
echo '[
  {"op": "complete", "uuid": "abc123"},
  {"op": "move",     "uuid": "def456", "destination": "today"},
  {"op": "tag",      "uuid": "ghi789", "tags": ["urgent"]}
]' | dongxi batch
```

### MCP server

`dongxi mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io)
server over stdio. Log in with `dongxi login` first, then register it with your
client. For Claude Code:

```sh
claude mcp add dongxi -- dongxi mcp
```

For clients configured with JSON:

```json
{
  "mcpServers": {
    "dongxi": { "command": "dongxi", "args": ["mcp"] }
  }
}
```

The server has tools for reading, creating, and editing tasks, projects, areas,
tags, and checklists. `batch_update` applies many changes in one commit and can
preview them with `dry_run`. Login, history reset, emptying the trash, tag
deletion, and file export are only available from the command line.

## Installation

### From source

```sh
go install github.com/kern/dongxi@latest
```

This will place the `dongxi` binary in `$(go env GOPATH)/bin`. Make sure that
directory is on your `PATH`.

### Build locally

```sh
git clone https://github.com/kern/dongxi.git
cd dongxi
go build -o dongxi .
./dongxi --help
```

## Getting started

### 1. Log in

```sh
dongxi login --email you@example.com --password 'your-password'
```

This saves your credentials and history key to `~/.config/dongxi/config.json`.

> **Note:** Credentials are stored in plaintext. Protect the config file with
> appropriate filesystem permissions.

### 2. Explore your data

```sh
# Account and sync status
dongxi info

# One-shot snapshot of everything (great for piping into tools)
dongxi summary --json

# View your inbox
dongxi list

# View today's tasks
dongxi list --filter today

# View a specific project's tasks (grouped by heading)
dongxi list --project "My Project"

# Reveal an area’s upcoming items, including projected repeats
dongxi list --area "My Area" --show-later
```

### 3. Create and edit

```sh
# Create a task in the inbox
dongxi create --title "Buy groceries"

# Create a task in a project with tags and notes
dongxi create --title "Design review" \
  --project "Website redesign" \
  --tag urgent --tag work \
  --notes "Review Figma link before Monday" \
  --when today

# Edit an existing task
dongxi edit <uuid> --title "New title" --notes "Updated notes"

# Complete, cancel, trash, reopen
dongxi complete <uuid>
dongxi cancel   <uuid>
dongxi trash    <uuid>
dongxi reopen   <uuid>
```

### 4. Search & query

```sh
# Simple title/notes search
dongxi search "invoice"

# Regexp query with filters
dongxi query '^Review' --field title --status open --destination today

# Find tasks with deadlines before a date
dongxi query --has-deadline --deadline-before 2026-06-01

# Count only
dongxi query --tag urgent --count
```

### 5. Export

```sh
# Everything as JSON
dongxi export --type all --format json -o backup.json

# Just open tasks as CSV
dongxi export --type tasks --filter open --format csv -o tasks.csv
```

### 6. Batch operations

`batch` takes a JSON array of operations on stdin and applies them in a single
sync commit:

```sh
cat <<EOF | dongxi batch
[
  {"op": "complete", "uuid": "abc123"},
  {"op": "tag",      "uuid": "def456", "tags": ["urgent"]},
  {"op": "move",     "uuid": "ghi789", "destination": "today"}
]
EOF
```

Supported ops: `complete`, `reopen`, `cancel`, `trash`, `untrash`, `move`,
`tag`, `untag`, `edit`, `convert`.

## Command reference

| Command | Description |
|---|---|
| `login` | Save Things Cloud credentials |
| `info` | Show account and sync state |
| `summary` | One-shot overview of everything |
| `list` | List tasks (inbox, today, evening, someday, completed, trash, all) |
| `show` | Show details of a task, project, or area |
| `search` | Title/notes substring search |
| `query` | Advanced regexp query with filters |
| `export` | Export to JSON or CSV |
| `create` | Create task, project, or heading |
| `create-area` | Create an area of responsibility |
| `create-tag` | Create a tag |
| `edit` | Edit task/project properties |
| `edit-area` | Rename an area |
| `edit-tag` | Rename or reassign a tag shortcut |
| `delete-tag` | Delete a tag and its nested tags, and take them off items |
| `complete` / `reopen` / `cancel` | Change task status |
| `trash` / `untrash` | Move to/from trash |
| `empty-trash` | Permanently delete trashed items |
| `move` | Move to area, project, or destination |
| `reorder` | Reorder within a list |
| `repeat` | Make a to-do repeat |
| `duplicate` | Duplicate a to-do, project, or heading |
| `convert` | Replace a task with a project, or an empty project with a task |
| `tag` / `untag` | Add/remove tags |
| `checklist` | Manage checklist items on a task |
| `areas` / `projects` / `tags` | List entities |
| `logbook` | Show completed tasks |
| `upcoming` | Tasks with a scheduled date, grouped by date |
| `batch` | Apply multiple operations in one sync |
| `mcp` | Run an MCP server over stdio |
| `sync` | Sync with Things Cloud and report changes |
| `reset` | Reset the Things Cloud history key |

### Repeats and projects

- `repeat <uuid> --every "2 weekly" --days mon,fri` works like Repeat in Things: a hidden template holds the rule and the to-do becomes its first copy. The Things apps create the later copies. To change, pause, or stop a repeat, use Things.
- `complete` and `cancel` refuse a project with open to-dos unless you add `--open-todos complete` or `--open-todos cancel`.
- `duplicate` copies a project or heading with its open to-dos.
- `convert` creates a new item with a new UUID. A checklist becomes the project’s to-dos.
- `delete-tag` asks for `--yes` if other tags or items are affected.

### Read-only filters and reports

- `list --filter all` returns open to-dos. Use `--filter any-status` for open, completed, and cancelled to-dos outside Trash. `projects` shows active projects, `projects --filter open` also includes Someday, `projects --filter logged` shows completed and cancelled projects, and `projects --filter all` includes all non-trashed projects.
- `list --filter repeating` shows templates and active copies in Things’ Repeating order. `query --repeating` lists active repeat templates. Use `--no-area`, `--no-project`, or `--no-tags` for unassigned to-dos. A project’s area counts as the to-do’s area. `query --tag` and `list --tag` include nested and inherited tags. `query --has-tags` and `--no-tags` check direct assignments.
- `query --overdue` selects open to-dos due before today. `query --due-soon` selects open to-dos due today or in the next seven days, including projected repeats. Use `query --deadline-view` for all open to-dos with deadlines in date order. Scheduled and deadline ranges are independent.
- Date ranges include the date supplied to `--*-after` and exclude the date supplied to `--*-before`. Closure date bounds use local time.
- `logbook --group-by year` or `--group-by area` reports completed and cancelled to-do counts separately. Both accept `--closed-after` and `--closed-before`.
- `tags` counts directly tagged to-dos by status. `tags --items` includes the underlying rows. `task_count` is the open, untrashed count.
- `summary --json` exposes both `someday_count` for open to-dos with the Someday destination and `someday_view_count` for visible Someday rows, including projects.
- Exports distinguish the stored `trashed` flag, `in_trash` display membership, and `effectively_trashed` inherited exclusion. `closed_at` is status-neutral, while `completed_at` and `cancelled_at` describe their respective statuses.


`info --skip-sync` reports account and history cache details available locally. `sync --skip-sync` reports cached record counts without fetching history. In JSON, both identify cache-only responses with `cached_only`.

### Global flags

| Flag | Description |
|---|---|
| `--json` | Output in JSON format |
| `--skip-sync` | Use cached data only, do not contact Things Cloud |
| `--sync` | Force a sync even if the throttle interval has not elapsed |

Run `dongxi <command> --help` for full flag details.

## Configuration

Config lives at `~/.config/dongxi/config.json` (or `$XDG_CONFIG_HOME/dongxi/`)
and contains:

```json
{
  "email": "you@example.com",
  "password": "your-password",
  "historyKey": "abc123...",
  "sync_interval_seconds": 60
}
```

## How sync works

When you run `dongxi login`, your credentials and a **history key** are saved
locally. `dongxi` downloads the commit history from Things Cloud once. After
that, a sync only fetches new commits. Two files in `~/.config/dongxi` hold the
result:

- `history.jsonl` is the raw history, with one commit per line exactly as Things
  Cloud sent it. A sync adds lines to the end and never rewrites the file.
- `index.db` is a SQLite database with the current state of every item, built from
  the history. Commands only read the items they need from it. You can delete it at
  any time, and the next command rebuilds it.

A `history.json` file from an older version is imported once and left in place.

You can run any number of `dongxi` commands at the same time. Changes are made one
after another, and reads don't wait. If something else changes your Things data
while a command prepares a change, the command stops with an error instead of
overwriting it.

Write commands (create, edit, complete, etc.) append a new commit to the cloud
history, which all your Things apps will pick up on their next sync.

When the history key changes (e.g. after `dongxi reset`), `dongxi` starts a new
history file and keeps the old one as `history-until-<time>.jsonl`.

By default, `dongxi` syncs at most once per minute. Rapid successive commands
reuse the cached state without hitting the network. Commands that change data
always sync first, and the next command after a change syncs too. You can
override this:

- `--sync` forces a fresh sync regardless of the throttle, and checks the history key
- `--skip-sync` uses cached data only (fully offline)
- Set `"sync_interval_seconds"` in `config.json` to change the default interval
  (e.g. `0` to sync on every command, `300` for five minutes)

The `sync` command performs a sync and reports how many new history records were
received and a summary of the changes.

The history key identifies your sync stream. If you reset it
(`dongxi reset`), all Things clients will need to re-sync from scratch.

See the [Things Cloud API reference](./docs/things-cloud-api.md) for the
endpoints, every field, and example requests.

## UUIDs

Things uses **Base58** (no `0`, `I`, `O`, `l`) for its identifiers. Do not pass
arbitrary strings as UUIDs — invalid characters can crash the Things app when
it tries to read the commit.

Most commands accept either a full UUID or a title prefix for convenience.

## Development

```sh
# Run tests
go test ./...

# Run with race detector and coverage
go test ./... -race -coverprofile=coverage.out -covermode=atomic

# Require every statement to be covered (required by CI)
./scripts/check-coverage.sh coverage.out

# Lint
golangci-lint run
```

`scripts/check-coverage.sh` requires tests to run every statement, with no
exclusions. Use the fake Things Cloud in `cmd/fake_cloud_test.go` to test code
that talks to the network.

## License

[BSD 3-Clause](./LICENSE) — Copyright (c) 2026, Alex Kern.

## Disclaimer

This project is **not affiliated with Cultured Code**. It is a third-party
client that reverse-engineers the Things Cloud sync API. Use at your own risk
and always keep backups of your Things data.
