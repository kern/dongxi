<p align="center">
  <img src="assets/icon.svg" width="112" alt="dongxi icon: a red seal with the characters 东西">
</p>

<h1 align="center">dongxi</h1>

<p align="center">
  A fast command line and MCP server for your <a href="https://culturedcode.com/things/">Things</a> to-dos.
</p>

<p align="center">
  <a href="https://github.com/kern/dongxi/actions/workflows/ci.yml"><img src="https://github.com/kern/dongxi/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://pkg.go.dev/github.com/kern/dongxi"><img src="https://pkg.go.dev/badge/github.com/kern/dongxi.svg" alt="Go Reference"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-BSD--3--Clause-c8382b" alt="License: BSD 3-Clause"></a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#use-it-with-ai">Use it with AI</a> ·
  <a href="#commands">Commands</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="docs/things-cloud-api.md">API reference</a>
</p>

> [!IMPORTANT]
> dongxi is an unofficial, independent project. It is not made, endorsed, or
> supported by Cultured Code. It uses the undocumented Things Cloud sync API, so
> keep a backup of your data.

**dongxi** (东西, *dōngxi*) is Mandarin for "thing" or "stuff". It talks to Things
Cloud directly, so it works on computers without the Things app.

```console
$ dongxi list --filter today

# Expand the area and project previews in Anytime
dongxi list --filter anytime --expand-previews
  Water the plants  [4Yq8sVbT2mKxLw9RzNcPdE]
  Book train tickets  [Hn3kWj7uXa5QfGtB6yMvRs]

2 task(s)

$ dongxi create --title "Buy oat milk" --destination today
Created task: "Buy oat milk"  [Tz6pDc4hKr8JwYx2NqLbVm]
Server index: 1204
```

## Why dongxi

- **Fast.** Most reads take a few dozen milliseconds, even with tens of thousands
  of items. They come from a local index and work offline.
- **Complete.** Read and change to-dos, projects, headings, areas, tags, and
  checklists. Search with regular expressions, and export to JSON or CSV.
- **Made for scripts and AI.** Every command has `--json`, and there is a built-in
  [MCP server](#use-it-with-ai).
- **Careful with your data.** Commands can run at the same time, and local history
  is only ever added to. A change based on outdated data is stopped, not forced.

## Install

You need [Go](https://go.dev/dl/) 1.25 or newer.

```sh
go install github.com/kern/dongxi@latest
```

Make sure that `$(go env GOPATH)/bin` is on your `PATH`.

<details>
<summary>Build from a clone</summary>

```sh
git clone https://github.com/kern/dongxi.git
cd dongxi
go build -o dongxi .
./dongxi --help
```

</details>

## Quick start

**1. Log in** with your Things Cloud account.

```sh
dongxi login --email you@example.com --password 'your-password'
```

> [!WARNING]
> The password is saved as plain text in `~/.config/dongxi/config.json`, which only
> your user can read. Your shell may also keep the command in its history.

**2. Look around.**

```sh
dongxi summary                               # Everything at a glance
dongxi list                                  # Inbox
dongxi list --filter today                   # Also: anytime, someday, evening, trash, …
dongxi list --project "Kitchen remodel"      # One project, grouped by heading
dongxi upcoming                              # By date
dongxi show <uuid>                           # One item in detail
```

**3. Make changes.**

```sh
dongxi create --title "Buy groceries" --checklist "Milk,Eggs,Bread"
dongxi create --title "Call the dentist" --scheduled 2026-04-01 --deadline 2026-04-15
dongxi edit <uuid> --title "New title" --note "More detail"
dongxi move <uuid> --destination today
dongxi repeat <uuid> --every "2 weekly" --days mon,fri
dongxi complete <uuid>
```

Commands that change something take UUIDs, which every list shows in brackets. The
first few characters are enough if they are unique.

**4. Find things.**

```sh
dongxi search invoice                        # Open items, by title
dongxi search --all invoice                  # Also notes, checklists, and closed items
dongxi query '^Review' --field title         # Regular expression
dongxi query --tag Errand --due-soon         # Filters can be combined
dongxi query --has-checklist --status any --count
```

**5. Take your data with you.**

```sh
dongxi export --type all --filter all -o backup.json
dongxi export --format csv -o open-tasks.csv
```

## Use it with AI

### MCP server

`dongxi mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server
with 25 tools for reading and changing your to-dos. Log in first, then add it to
your app. For Claude Code:

```sh
claude mcp add dongxi -- dongxi mcp
```

For apps that use a JSON file:

```json
{
  "mcpServers": {
    "dongxi": { "command": "dongxi", "args": ["mcp"] }
  }
}
```

`batch_update` makes many changes in one commit and can preview them with `dry_run`.
Login, history reset, emptying the Trash, tag deletion, and file export are only
available on the command line.

### ChatGPT (optional, macOS)

ChatGPT can't start programs on your Mac, so it needs OpenAI's
[Secure MCP Tunnel](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels).
`dongxi tunnel` runs it in the background and starts it each time you log in.

> [!WARNING]
> While the tunnel runs, ChatGPT can use all of dongxi's tools, including the ones
> that change your to-dos. OpenAI receives the to-dos and notes that the tools return.

<details>
<summary><b>Set up the tunnel</b></summary>

**1. Check that your account can use it.** In ChatGPT on the web, open
[Plugins](https://chatgpt.com/plugins) and select **+**, then **Add custom MCP
server**. You need the **Tunnel** option under Connection. Not every plan has it.

**2. Create a tunnel and a key** on the OpenAI Platform:

- Create a tunnel in [Tunnels](https://platform.openai.com/settings/organization/tunnels),
  link it to your ChatGPT workspace, and copy its ID.
- Create a **Restricted** key in
  [API keys](https://platform.openai.com/settings/organization/api-keys) with only the
  Tunnels permissions **Read** and **Use**.

**3. Install the tunnel** on your Mac, after `dongxi login`:

```sh
brew install openai/tools/tunnel-client
dongxi tunnel install --tunnel-id tunnel_...
```

It asks for the API key without showing it, then checks the connection, which can
take up to 45 seconds. The key is saved as plain text in `~/.config/dongxi/tunnel.key`, which only your user can read.

**4. Add it to ChatGPT.** Back in **Add custom MCP server**:

- Choose **Tunnel** and select your tunnel, or paste its ID.
- Choose **No authentication**, then **Create as a plugin**, and install it.
- Turn off the tools you don't want ChatGPT to use. For read-only access, keep
  `query_items` and the ones that start with `get_` or `list_`.

**5. Try it.** In a new chat, type `@`, select the plugin, and ask "What's on my
Things list today?"

</details>

```sh
dongxi tunnel status       # Is it running and connected?
dongxi tunnel uninstall    # Stop it, and remove the login item and saved key
```

The tunnel only works while your Mac is awake and online. To replace the key, run
`dongxi tunnel install` again. If you move or reinstall `dongxi` somewhere else, run
it again too.

### Scripts and shell

```sh
dongxi summary --json                        # One snapshot of everything
dongxi query --overdue --json | jq -r '.[].title'
```

`batch` applies a list of changes in one commit. Try it with `--dry-run` first:

```sh
dongxi batch --dry-run <<'EOF'
[
  {"op": "complete", "uuid": "<uuid>"},
  {"op": "tag",      "uuid": "<uuid>", "tags": ["<tag-uuid>"]},
  {"op": "move",     "uuid": "<uuid>", "destination": "today"}
]
EOF
```

It supports `complete`, `reopen`, `cancel`, `trash`, `untrash`, `move`, `tag`,
`untag`, `edit`, and `convert`.

## Commands

Run `dongxi <command> --help` for all options.

| Read | |
|---|---|
| `summary` | Overview of everything |
| `list` | To-dos in a list, project, area, or tag |
| `upcoming` / `logbook` | Scheduled to-dos / closed to-dos and projects |
| `show` | One item in detail |
| `search` / `query` | Find by text / by pattern and filters |
| `projects` / `areas` / `tags` | Your projects, areas, and tags |
| `export` | JSON or CSV |

| Change | |
|---|---|
| `create` / `edit` | To-dos, projects, and headings |
| `complete` / `cancel` / `reopen` | Status |
| `move` / `reorder` | Where an item is |
| `tag` / `untag` | Tags of an item |
| `checklist` | Add, edit, complete, or remove checklist items, or turn them into to-dos |
| `repeat` | Make a to-do repeat |
| `duplicate` | Copy a to-do, project, or heading |
| `convert` | Replace a to-do with a project, or an empty project with a to-do |
| `trash` / `untrash` / `empty-trash` | Trash. Emptying it is permanent |
| `create-area` / `edit-area` | Areas |
| `create-tag` / `edit-tag` / `delete-tag` | Tags |
| `batch` | Many changes at once |

| Account and server | |
|---|---|
| `login` / `info` | Save your login / show the account and sync state |
| `sync` | Get changes from Things Cloud now |
| `mcp` | Run the MCP server |
| `tunnel` | Connect the MCP server to ChatGPT (macOS) |
| `reset` | Replace the Things Cloud history. Every device has to sync again |

These work with every command:

| Option | |
|---|---|
| `--json` | JSON output |
| `--sync` | Sync first, even if the last sync was recent |
| `--skip-sync` | Use only local data |

<details>
<summary><b>Details: repeats, projects, and tags</b></summary>

- `repeat <uuid> --every "2 weekly" --days mon,fri` works like Repeat in Things: a hidden template holds the rule and the to-do becomes its first copy. The Things apps create the later copies. To change, pause, or stop a repeat, use Things.
- `complete` and `cancel` refuse a project with open to-dos unless you add `--open-todos complete` or `--open-todos cancel`.
- `duplicate` copies a project or heading with its open to-dos.
- `convert` creates a new item with a new UUID. A checklist becomes the project’s to-dos.
- `delete-tag` asks for `--yes` if other tags or items are affected.

</details>

<details>
<summary><b>Details: filters and reports</b></summary>

- `list --filter all` returns open to-dos. Use `--filter any-status` for open, completed, and cancelled to-dos outside Trash. `projects` shows active projects, `projects --filter open` also includes Someday, `projects --filter logged` shows completed and cancelled projects, and `projects --filter all` includes all non-trashed projects.
- `list --filter repeating` shows templates and active copies in Things’ Repeating order. `query --repeating` lists active repeat templates. Use `--no-area`, `--no-project`, or `--no-tags` for unassigned to-dos. A project’s area counts as the to-do’s area. `query --tag` and `list --tag` include nested and inherited tags. `query --has-tags` and `--no-tags` check direct assignments.
- `query --overdue` selects open to-dos due before today. `query --due-soon` selects open to-dos due today or in the next seven days, including projected repeats. Use `query --deadline-view` for all open to-dos with deadlines in date order. Scheduled and deadline ranges are independent.
- Date ranges include the date supplied to `--*-after` and exclude the date supplied to `--*-before`. Closure date bounds use local time.
- `logbook` shows logged projects as single rows. Add `--include-project-tasks` to include their individual to-dos in the list.
- `logbook --group-by year` or `--group-by area` reports completed and cancelled to-do counts separately. Both accept `--closed-after` and `--closed-before`.
- `tags` counts directly tagged to-dos by status. `tags --items` includes the underlying rows. `task_count` is the open, untrashed count.
- `summary --json` exposes both `someday_count` for open to-dos with the Someday destination and `someday_view_count` for visible Someday rows, including projects.
- Exports distinguish the stored `trashed` flag, `in_trash` display membership, and `effectively_trashed` inherited exclusion. `closed_at` is status-neutral, while `completed_at` and `cancelled_at` describe their respective statuses.
- `info --skip-sync` reports account and history cache details available locally. `sync --skip-sync` reports cached record counts without fetching history. In JSON, both identify cache-only responses with `cached_only`.

</details>

## How it works

Things Cloud stores your data as a list of changes. dongxi downloads that list once,
then only fetches what is new. Everything is in `~/.config/dongxi`:

| File | |
|---|---|
| `history.jsonl` | Every change, exactly as Things Cloud sent it. Syncs only add lines |
| `index.db` | SQLite database with the current state. Safe to delete, because dongxi rebuilds it |
| `config.json` | Your login and settings |
| `tunnel.*` | Settings, key, and log of the optional [ChatGPT tunnel](#chatgpt-optional-macos) |

- **Syncing:** reads sync at most once a minute. Changes always sync first. To use
  another interval, set `"sync_interval_seconds"` in `config.json`. `0` syncs every
  time.
- **Running several at once:** changes are made one after another, and reads don't
  wait. If something else changes your data while a command prepares a change, the
  command stops and asks you to run it again.
- **After a reset:** dongxi starts a new history file and keeps the old one as
  `history-until-<time>.jsonl`. A `history.json` file from an older version is
  imported once and left in place.

The [Things Cloud API reference](docs/things-cloud-api.md) covers the endpoints,
every field, and example requests. If you write to the API yourself, read
[Writing safely](docs/things-cloud-api.md#writing-safely) first: an invalid UUID can
crash the Things app.

## Development

```sh
go test ./... -race -coverprofile=coverage.out -covermode=atomic
./scripts/check-coverage.sh coverage.out   # Every statement must be covered
golangci-lint run
```

Tests use the fake Things Cloud in `cmd/fake_cloud_test.go`, so they never touch a
real account.

## License and trademarks

[BSD 3-Clause](LICENSE), © 2026 Alex Kern.

Things, Things Cloud, and Cultured Code are names and trademarks of their owner,
Cultured Code GmbH & Co. KG. They are used here only to say what dongxi works with.
The dongxi icon is original artwork and is not based on any Cultured Code design.
