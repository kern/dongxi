# Things Cloud API reference

Things Cloud is the sync service behind the [Things](https://culturedcode.com/things/)
apps. Cultured Code does not document or support this API, and it can change
without notice. This reference describes schema `301`.

**Contents**

- [How it works](#how-it-works)
- [Conventions](#conventions)
- [Authentication and headers](#authentication-and-headers)
- [Endpoints](#endpoints)
- [Errors](#errors)
- [The history model](#the-history-model)
- [Tasks, projects, and headings](#tasks-projects-and-headings-task6-task7)
- [Checklist items](#checklist-items-checklistitem3)
- [Areas](#areas-area3)
- [Tags](#tags-tag4)
- [Tombstones](#tombstones-tombstone2)
- [Settings](#settings-settings5)
- [Notes](#notes)
- [Repeat rules](#repeat-rules)
- [Recipes](#recipes)
- [Writing safely](#writing-safely)
- [Open questions](#open-questions)

## How it works

There are no endpoints for individual tasks. An account has one **history**: an
append-only list of commits. Each commit creates, changes, or deletes one or
more items.

- **To read**, download the commits and replay them in order.
- **To write**, append a commit.
- **To sync**, download the commits after the last one you have.

A typical session:

1. `GET /account/{email}` checks the password and returns the history key.
2. `GET /history/{key}/items?start-index=0` returns the first page of commits.
   Repeat with a higher `start-index` until you have them all.
3. `POST /history/{key}/commit?ancestor-index={n}` appends a change, where `n`
   is the number of commits you have seen.

## Conventions

### Sources

The **Source** columns say how each fact is known:

| Mark | Meaning |
|---|---|
| **O** | Observed in responses from the live service or in commits written by the Things apps |
| **D** | Used by dongxi, but not separately checked for this document |
| **S** | Reported by the open source [things-cloud-sdk](https://github.com/nicolai86/things-cloud-sdk) or its [maintained fork](https://github.com/arthursoares/things-cloud-sdk) |
| **C** | Seen in [commits captured from the apps](https://github.com/pachamaker/things-cloud-mcp/tree/main/testdata/captures) by another project |
| **I** | Inferred from the name, the values, or the Things database columns |

### Data types

| Type | Format | Example |
|---|---|---|
| `id` | 16 random bytes in Base58, 21 or 22 characters. See [Identifiers](#identifiers) | `"Q9sihFX2SsvGaz6vv4J2Hf"` |
| `id[]` | Array of `id`. Often holds at most one, even for a single parent | `["Q9sihFX2SsvGaz6vv4J2Hf"]` |
| `time` | Unix time in seconds, with a fraction. Integers also occur | `1773144000.482913` |
| `day` | A calendar date, as the Unix time of midnight **UTC** on that date | `1773100800` (2026-03-10) |
| `seconds` | Seconds after local midnight | `43200` (12:00) |
| `int`, `bool`, `string` | The JSON types | `0`, `false`, `"Buy milk"` |

A `day` has no time zone. Take the user's local date, then encode midnight UTC
of that same date. Encoding local midnight can give the wrong day.

### Identifiers

An `id` is a 16-byte value in Base58 with the Bitcoin alphabet, which leaves out
`0`, `O`, `I`, and `l`:

```text
123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz
```

Write one leading `1` for each leading zero byte. The server accepts any string,
but the Things apps crash on an invalid identifier, and that commit stays in the
history (S).

## Authentication and headers

The base URL is `https://cloud.culturedcode.com/version/1`.

There is no login endpoint, session, or token. Send the account password with
each account request:

```http
Authorization: Password correct-horse-battery-staple
```

The password is sent as is, not Base64-encoded.

> **Treat the history key like a password.** `GET /history/{key}` and
> `GET /history/{key}/items` return data without an `Authorization` header (O).
> Anyone with the key can read the whole account. Don't log it or paste it into
> bug reports.

| Header | Example | Notes | Source |
|---|---|---|---|
| `Authorization` | `Password …` | Required for `/account` requests | O |
| `User-Agent` | `ThingsMac/31516502` | App name and build. Account reads work without it | O |
| `Content-Type` | `application/json; charset=UTF-8` | For requests with a body | D |
| `Accept` | `application/json` | | D |
| `Accept-Charset` | `UTF-8` | | D |
| `Accept-Language` | `en-gb` | | D |
| `Schema` | `301` | Schema version of the data you write | D |
| `App-Id` | `com.culturedcode.ThingsMac` | Bundle ID of the client | D |
| `App-Instance-Id` | `-com.culturedcode.ThingsMac` | The apps send `{hash}-{bundle id}-{hash}` (S). dongxi leaves the hashes out | D |
| `Push-Priority` | `5` | Probably the priority of the push sent to other devices | D |
| `Things-Client-Info` | Base64 of a JSON object | Device details, below. Optional | S |

It is not known which headers a commit requires. dongxi sends all of them except
`Things-Client-Info`.

<details>
<summary><code>Things-Client-Info</code> fields (S)</summary>

| Key | Type | Meaning | Example |
|---|---|---|---|
| `dm` | string | Device model | `"MacBookPro18,3"` |
| `lr` | string | Region | `"US"` |
| `nf` | bool | Unknown | `true` |
| `nk` | bool | Unknown | `true` |
| `nn` | string | App name | `"ThingsMac"` |
| `nv` | string | App build | `"32209501"` |
| `on` | string | Operating system | `"macOS"` |
| `ov` | string | Operating system version | `"15.7.3"` |
| `pl` | string | Primary language | `"en-US"` |
| `ul` | string | Locale | `"en-Latn-US"` |

</details>

## Endpoints

| Method and path | Purpose | Source |
|---|---|---|
| [`GET /account/{email}`](#get-accountemail) | Log in and get the history key | O |
| [`PUT /account/{email}`](#put-accountemail) | Sign up, confirm, change the password, accept the terms | S |
| [`DELETE /account/{email}`](#delete-accountemail) | Delete the account | S |
| [`POST /account/{email}/own-history-key/reset`](#post-accountemailown-history-keyreset) | Replace the history with an empty one | D |
| [`GET /history/{key}`](#get-historykey) | Get the size of the history | O |
| [`GET /history/{key}/items`](#get-historykeyitems) | Read commits | O |
| [`POST /history/{key}/commit`](#post-historykeycommit) | Write a commit | D |
| [`PUT /app-instance/{id}`](#put-app-instanceid) | Register for push notifications | S |

Percent-encode the email address in paths.

### GET /account/{email}

Checks the password and returns the account. This is the login request.

```sh
curl -H 'Authorization: Password correct-horse-battery-staple' \
  'https://cloud.culturedcode.com/version/1/account/me%40example.com'
```

```json
{
  "SLA-version-accepted": "4",
  "email": "me@example.com",
  "history-key": "1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed",
  "issues": [],
  "maildrop-email": "add-to-things-example@things.email",
  "status": "SYAccountStatusActive"
}
```

| Field | Type | Meaning |
|---|---|---|
| `SLA-version-accepted` | string | Version of the terms the user accepted |
| `email` | string | Account email address |
| `history-key` | string | Key of the current history, 36 characters. It changes after a reset |
| `issues` | array | Account problems. Only seen empty |
| `maildrop-email` | string | Address that turns email into Inbox to-dos |
| `status` | string | `SYAccountStatusActive` for a working account |

A wrong or missing password returns `401`.

### PUT /account/{email}

Creates or changes an account, depending on the fields in the body. None of
these calls were tested for this document (S).

| Action | Body | Authorization | Success |
|---|---|---|---|
| Sign up | `{"password": "new-password"}` | None | `201` |
| Confirm the email address | `{"confirmation-code": "123456"}` | Password | `200` |
| Change the password | `{"password": "new-password"}` | Current password | `200` |
| Accept the terms | `{"SLA-version-accepted": "4"}` | Password | `200` |

| Field | Type | Meaning |
|---|---|---|
| `password` | string | New password |
| `confirmation-code` | string | Code from the confirmation email |
| `SLA-version-accepted` | string | Terms version. The SDK sends a URL here, but the service returns a short version such as `"4"` |

### DELETE /account/{email}

Permanently deletes the account and its data. Needs the password. Returns `202`
(S, not tested).

### POST /account/{email}/own-history-key/reset

Replaces the history with a new, empty one. Needs the password. No body.

```json
{"new-history-key": "6ec0bd7f-11c0-43da-975e-2a8ad9ebae0b"}
```

**This removes all data from the cloud.** Every device must sync again from
scratch. dongxi uses this for `dongxi reset`.

Older clients used `/account/{email}/own-history-keys` to list, create, and
delete histories. It now returns `404` (O, for `GET`).

### GET /history/{key}

Returns the size of the history without its content. Use it to check for changes
and to get the `ancestor-index` for a commit.

```json
{
  "is-empty": false,
  "latest-schema-version": 301,
  "latest-server-index": 250,
  "latest-total-content-size": 184320
}
```

| Field | Type | Meaning |
|---|---|---|
| `is-empty` | bool | Whether the history has no commits |
| `latest-schema-version` | int | Newest schema used in the history |
| `latest-server-index` | int | Number of commits |
| `latest-total-content-size` | int | Total size of the commits, in the server's own measure. It is smaller than the JSON download |

### GET /history/{key}/items

Returns commits in order, starting at `start-index`.

| Query parameter | Type | Meaning |
|---|---|---|
| `start-index` | int, required | Number of commits to skip. `0` starts at the beginning. Leaving it out returns `400` |

```sh
curl 'https://cloud.culturedcode.com/version/1/history/1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed/items?start-index=249'
```

```json
{
  "current-item-index": 250,
  "schema": 301,
  "start-total-content-size": 184029,
  "end-total-content-size": 184320,
  "latest-total-content-size": 184320,
  "items": [
    {
      "Q9sihFX2SsvGaz6vv4J2Hf": {
        "t": 1,
        "e": "Task6",
        "p": {"ss": 3, "sp": 1773144000.482913, "md": 1773144000.482913}
      }
    }
  ]
}
```

| Field | Type | Meaning |
|---|---|---|
| `items` | array | [Commits](#commits), oldest first |
| `current-item-index` | int | Number of commits in the whole history, not the end of this page |
| `schema` | int | Schema version |
| `start-total-content-size` | int | Content size before this page |
| `end-total-content-size` | int | Content size after this page |
| `latest-total-content-size` | int | Content size of the whole history |

**Paging.** The server chooses the page size by content, so a page can hold a few
commits or many. Add the number of entries in `items` to `start-index`, and stop
when it reaches `current-item-index`. Count commits, not the items inside them:
one commit can hold hundreds of items.

`start-index` equal to `current-item-index` returns an empty page. A higher value
returns `400`.

### POST /history/{key}/commit

Appends one commit.

| Query parameter | Type | Meaning |
|---|---|---|
| `ancestor-index` | int | Number of commits your change is based on, from `latest-server-index` or the last `server-head-index` |
| `_cnt` | int | dongxi sends the number of items in the body. The SDK always sends `1`. Both work |

The body is one [commit](#commits):

```sh
curl -X POST \
  -H 'Authorization: Password correct-horse-battery-staple' \
  -H 'Content-Type: application/json; charset=UTF-8' \
  -H 'Schema: 301' \
  -H 'App-Id: com.culturedcode.ThingsMac' \
  -H 'App-Instance-Id: -com.culturedcode.ThingsMac' \
  -H 'Push-Priority: 5' \
  'https://cloud.culturedcode.com/version/1/history/1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed/commit?ancestor-index=250&_cnt=1' \
  -d '{"Q9sihFX2SsvGaz6vv4J2Hf":{"t":1,"e":"Task6","p":{"tt":"Buy oat milk","md":1773144000.482913}}}'
```

```json
{"server-head-index": 251}
```

| Field | Type | Meaning |
|---|---|---|
| `server-head-index` | int | Number of commits after this one. Use it as the next `ancestor-index` |

If another device has written since `ancestor-index`, the server returns `409`
and saves nothing (S). Sync, check that the change still makes sense, and send it
again.

The server does not check field names, types, or references. It accepts data the
apps cannot read. See [Writing safely](#writing-safely).

### PUT /app-instance/{id}

Registers a device for a push notification when the history changes (S, not
tested). `{id}` is the `App-Instance-Id`.

```json
{
  "history-key": "1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed",
  "apns-token": "0f1e2d3c4b5a69788796a5b4c3d2e1f0",
  "app-id": "com.culturedcode.ThingsMac",
  "dev": false
}
```

| Field | Type | Meaning |
|---|---|---|
| `history-key` | string | History to watch |
| `apns-token` | string | Apple Push Notification service token |
| `app-id` | string | Bundle ID |
| `dev` | bool | Whether the token is for Apple's development environment |

Only apps signed by Cultured Code can receive these. Other clients have to poll
`GET /history/{key}`.

## Errors

Errors usually have an empty body. Use the status code.

| Status | Cause | Source |
|---|---|---|
| `400` | `start-index` is missing or past the end of the history | O |
| `401` | Wrong or missing password. The body is `{"IsSyncronyErrorResponse": true}`, with that spelling | O |
| `401` | Unknown history key. The body is empty | O |
| `404` | Unknown path | O |
| `409` | `ancestor-index` is out of date | S |
| `500` | Also reported for a `start-index` past the end | S |

A history key that stops working usually means the history was reset. Get the new
key from `GET /account/{email}`, discard the local copy, and sync from `0`.

## The history model

### Commits

A commit is an object that maps item IDs to changes:

```json
{
  "Q9sihFX2SsvGaz6vv4J2Hf": {"t": 1, "e": "Task6", "p": {"ix": 12}},
  "VJ1edXTP9q3PmFDUuy8EQh": {"t": 1, "e": "Task6", "p": {"ix": 24}}
}
```

| Key | Type | Meaning |
|---|---|---|
| `t` | int | Operation: `0` create, `1` modify, `2` delete |
| `e` | string | [Entity type](#entity-types) |
| `p` | object | Fields to set. `{}` for a delete |

An item can appear only once in a commit, and the whole commit is saved or
rejected together.

### Entity types

The number is a format version.

| Entity | Contains | Older versions (S) |
|---|---|---|
| `Task6`, `Task7` | To-dos, projects, and headings | `Task`, `Task3`, `Task4` |
| `ChecklistItem3` | Checklist items | `ChecklistItem`, `ChecklistItem2` |
| `Area3` | Areas | `Area`, `Area2` |
| `Tag4` | Tags | `Tag`, `Tag3` |
| `Tombstone2` | Records of deleted items | `Tombstone` |
| `Settings5` | App settings | `Settings3` |

`Task6` and `Task7` have the same fields. Newer apps write `Task7`, and one item
can have changes of both types. Match items by ID, never by ID and type. Don't
write `Area2`: the apps ignore it and create a duplicate area (S).

### Replaying

Start with an empty map and apply each commit in order:

- **Create** (`t: 0`): store the fields in `p`.
- **Modify** (`t: 1`): replace each field present in `p`. Leave the others
  alone. A field set to `null` is cleared; a missing field is unchanged.
- **Delete** (`t: 2`): remove the item.
- **Tombstone2**: remove the item named in `dloid`.

Notes are the exception. A modify can hold a [patch](#patches) instead of the
full text, which must be applied to the current note.

Parents can be missing. Deleting a project does not remove its ID from `pr` on
its to-dos.

## Tasks, projects, and headings (`Task6`, `Task7`)

To-dos, projects, and headings share one entity. `tp` tells them apart. The apps
send all 34 fields when they create an item.

### Main fields

| Key | Type | Meaning | Values and examples | Source |
|---|---|---|---|---|
| `tt` | string | Title | `"Buy milk"` | O |
| `nt` | object | Notes. See [Notes](#notes) | `{"_t":"tx","t":1,"ch":0,"v":""}` | O |
| `tp` | int | Type | `0` to-do, `1` project, `2` heading | O |
| `ss` | int | Status | `0` open, `2` canceled, `3` completed | O |
| `sp` | time or null | When it was completed or canceled. `null` while open | `1773144000.482913` | O |
| `tr` | bool | In the Trash | `false` | O |
| `cd` | time | Created | `1773140400.120045` | O |
| `md` | time or null | Last changed by the user. Can be `null` on a new item | `1773144000.482913` | O |

### Scheduling fields

| Key | Type | Meaning | Values and examples | Source |
|---|---|---|---|---|
| `st` | int | Start state. See [Lists](#lists) | `0` Inbox, `1` started, `2` not started | O |
| `sr` | day or null | Start date, "When" in the apps | `1773100800` | O |
| `tir` | day or null | Date that `ti` applies to. Set it with `sr`. The apps later move it on its own | `1773100800` | O |
| `sb` | int | Part of Today | `0` Today, `1` This Evening | O |
| `dd` | day or null | Deadline. `64092211200` on a repeating template is a placeholder, not a date | `1773360000` | O |
| `dds` | day or null | Hides an overdue deadline from Today, after the user dismisses it. Only seen `null` | `null` | I |
| `do` | int | Offset in days between start and deadline, from older versions. Now `0` | `0`, `-3` | I |
| `ato` | seconds or null | Reminder time on the start date | `43200` (12:00), `72000` (20:00) | O |
| `lai` | time or null | When the user last responded to a reminder | `1773144000.482913` | I |

### Relationship fields

These are all arrays. Every one except `tg` holds at most one ID.

| Key | Type | Meaning | Source |
|---|---|---|---|
| `ar` | id[] | Area. Empty when the item is in a project | O |
| `pr` | id[] | Project. Always set on a heading | O |
| `agr` | id[] | Heading the to-do is under ("action group") | O |
| `tg` | id[] | Tags | O |
| `rt` | id[] | Repeating template that created this to-do | O |
| `dl` | id[] | Delegate, from an old feature. Send `[]`. This is **not** the heading | S |

**A to-do under a heading has `agr` set and `pr` empty.** To find its project,
read `pr` on the heading. Code that looks only at `pr` misses these to-dos. An
item never has both `ar` and `pr`.

### Order fields

| Key | Type | Meaning | Examples | Source |
|---|---|---|---|---|
| `ix` | int | Position in its list. Lower is higher up. Can be negative | `-373`, `0`, `4712` | O |
| `ti` | int | Position in Today | `-485`, `0` | O |

Values have gaps and are not unique. To put an item first, use a number below the
lowest one.

### Repeating fields

See [Repeat rules](#repeat-rules).

| Key | Type | Meaning | Examples | Source |
|---|---|---|---|---|
| `rr` | object or null | Repeat rule. If set, the item is a template | `null` | O |
| `icc` | int or null | On a template, the number of copies created so far. **Not** a checklist count | `0`, `42` | O |
| `icp` | bool or null | On a template, whether repeating is paused | `false` | O |
| `icsd` | day or null | On a template, the date from which to look for the next copy | `1773187200` | O |
| `acrd` | day or null | On a template that repeats after completion, the last completion date | `1773100800` | O |
| `rp` | any | A newer form of the repeat rule. Only seen `null` | `null` | I |
| `rmd` | any | When the rule moved to the newer form. Only seen `null` | `null` | S |

### Internal fields

| Key | Type | Meaning | Examples | Source |
|---|---|---|---|---|
| `lt` | bool | Whether deleting the item should leave a [tombstone](#tombstones-tombstone2). **Not** "late" | `false` | I |
| `xx` | object | Extension data. Always this value | `{"sn":{},"_t":"oo"}` | O |

### Lists

The lists in the apps are calculated. This covers open items (`ss: 0`) that are
not in the Trash (`tr: false`):

| List | `st` | `sr` and `tir` |
|---|---|---|
| Inbox | `0` | `null` |
| Today | `1` | Today or earlier |
| This Evening | `1` | Today, with `sb: 1` |
| Anytime | `1` | `null`. The app also shows Today's items here |
| Upcoming | `2` | A future date |
| Someday | `2` | `null` |

- An item whose date has arrived can still have `st: 2` until an app updates it.
  Treat it as Today.
- **Logbook** has items with `ss` of `2` or `3`, by `sp`.
- **Trash** has items with `tr: true`. To-dos in a trashed project keep
  `tr: false`, so check the parents too.
- Projects and headings use `st: 1` or `2`, never `0`.
- Leave repeating templates (`rr` set) out of the normal lists.

## Checklist items (`ChecklistItem3`)

| Key | Type | Meaning | Values and examples | Source |
|---|---|---|---|---|
| `tt` | string | Title | `"Passport"` | O |
| `ts` | id[] | To-do it belongs to. One ID | `["Q9sihFX2SsvGaz6vv4J2Hf"]` | O |
| `ss` | int | Status | `0` open, `2` canceled, `3` completed | O |
| `sp` | time or null | When it was completed or canceled | `null` | O |
| `ix` | int | Position in the checklist | `0`, `1` | O |
| `cd` | time | Created | `1773140400.120045` | O |
| `md` | time or null | Last changed | `null` | O |
| `lt` | bool | As for tasks | `false` | I |
| `xx` | object | As for tasks | `{"sn":{},"_t":"oo"}` | O |

The to-do does not list its checklist items. Find them by `ts`.

## Areas (`Area3`)

| Key | Type | Meaning | Values and examples | Source |
|---|---|---|---|---|
| `tt` | string | Title | `"Home"` | O |
| `tg` | id[] | Tags | `[]` | O |
| `ix` | int | Position in the sidebar | `0`, `-120` | O |
| `xx` | object | As for tasks | `{"sn":{},"_t":"oo"}` | O |

Areas have no status, dates, or Trash.

## Tags (`Tag4`)

| Key | Type | Meaning | Values and examples | Source |
|---|---|---|---|---|
| `tt` | string | Title | `"Errand"` | O |
| `sh` | string or null | Keyboard shortcut | `"e"` | O |
| `pn` | id[] | Parent tag. Empty at the top level | `[]` | O |
| `ix` | int | Position in the tag list | `-120`, `0` | O |
| `xx` | object | As for tasks | `{"sn":{},"_t":"oo"}` | O |

## Tombstones (`Tombstone2`)

Records that an item was deleted for good, for example by emptying the Trash. The
tombstone has its own ID and is written with `t: 0`.

| Key | Type | Meaning | Example | Source |
|---|---|---|---|---|
| `dloid` | id | Deleted item | `"Q9sihFX2SsvGaz6vv4J2Hf"` | O |
| `dld` | time | When it was deleted | `1773144000.482913` | O |

## Settings (`Settings5`)

One item per account.

| Key | Type | Meaning | Example | Source |
|---|---|---|---|---|
| `grpt` | bool | Group Today by project or area | `true` | I |
| `li` | int | When completed items move to the Logbook. `0` is probably immediately | `0` | I |
| `ld` | time | When completed items were last moved by hand | `1773144000.482913` | I |
| `usat` | any | Unknown. Only seen `null` | `null` | O |
| `xx` | object | As for tasks | `{"sn":{},"_t":"oo"}` | O |

## Notes

`nt` holds either the full text or a patch.

### Full text

```json
{"_t": "tx", "t": 1, "ch": 515813530, "v": "Whole milk"}
```

| Key | Type | Meaning |
|---|---|---|
| `_t` | string | Always `"tx"` |
| `t` | int | `1` for full text |
| `v` | string | The note. Markdown-style formatting is plain text |
| `ch` | int | CRC-32 (IEEE) of `v` in UTF-8. `0` for an empty note. **Not** the length |

### Patches

The apps send only the changed part of an existing note:

```json
{"_t": "tx", "t": 2, "ps": [{"p": 0, "l": 5, "r": "Oat", "ch": 1951296416}]}
```

| Key | Type | Meaning |
|---|---|---|
| `t` | int | `2` for a patch |
| `ps` | array | Replacements, applied in order. Can be empty |
| `ps[].p` | int | Start position, in **UTF-8 bytes** |
| `ps[].l` | int | Number of bytes to remove |
| `ps[].r` | string | Text to insert |
| `ps[].ch` | int | CRC-32 of the whole note after this replacement |

This patch turns "Whole milk" into "Oat milk". Use `ch` to check the result. If
it does not match, you have missed a change. When you write, sending the full text
is simpler and always valid.

### Other forms

- `t: 0` with a string in `diag` instead of text: diagnostic data written by an
  app. Ignore it and keep the current note (O, meaning inferred).
- Very old histories hold XML in a plain string:
  `<note xml:space="preserve">text</note>` (S).

## Repeat rules

A repeating to-do is a **template**: an item with `rr` set, `st: 2`, and no `sr`.
The apps create a normal to-do from it for each date, with the template's ID in
`rt`. The server does not create these. It happens when an app runs.

**Never set `rr` on the to-do that the user sees.** The apps never do.

```json
{
  "rrv": 4,
  "tp": 0,
  "fu": 256,
  "fa": 2,
  "of": [{"wd": 1}],
  "ia": 1773014400,
  "sr": 1773014400,
  "ed": 64092211200,
  "rc": 0,
  "ts": 0
}
```

This repeats every two weeks on Monday, from 2026-03-09.

| Key | Type | Meaning | Values | Source |
|---|---|---|---|---|
| `rrv` | int | Rule version | `4` | O |
| `tp` | int | What the next date is based on | `0` fixed schedule, `1` after completion | O |
| `fu` | int | Unit | `16` day, `256` week, `8` month, `4` year (S) | O |
| `fa` | int | Repeat every this many units | `1` or more | O |
| `of` | array | Days within the unit, below | `[{"wd":1}]` | O |
| `ia` | day | First date. The schedule counts from here. `0` in new rules that repeat after completion (C) | `1773014400` | O |
| `sr` | day | Reference date for the start of the rule. Often equal to `ia` | `1773014400` | O |
| `ed` | day | Last date. `64092211200` (4001-01-01) means never | `64092211200` | O |
| `rc` | int | Number of times to repeat. `0` means no limit | `0` | O |
| `ts` | int | Days to move the start from the date. If negative, the date is the deadline and the to-do starts earlier | `0`, `-7` | O |

### Days (`of`)

| Key | Type | Meaning | Values | Source |
|---|---|---|---|---|
| `dy` | int | Day of the month, **counted from zero** | `0` the 1st, `22` the 23rd, `-1` the last day | O |
| `wd` | int | Day of the week | `0` Sunday to `6` Saturday | O |
| `wdo` | int | With `wd`: which one in the month | `1` first, `2` second, `-1` last | S |
| `mo` | int | Month, counted from zero | `0` January to `11` December | S |

| Repeats | `fu` | `of` |
|---|---|---|
| Every day | `16` | `[{"dy":0}]` |
| Monday and Thursday | `256` | `[{"wd":1},{"wd":4}]` |
| The 15th of the month | `8` | `[{"dy":14}]` |
| The last day of the month | `8` | `[{"dy":-1}]` |
| The second Monday of the month | `8` | `[{"wd":1,"wdo":2}]` |
| March 1 | `4` | `[{"mo":2,"dy":0}]` |

A rule that repeats after completion has an empty `of` (C). Older ones have a day
there, which the apps ignore.

### Making a to-do repeat

One commit does both of these (C):

1. Create the template: a copy of the to-do with `rr`, `st: 2`, `sr: null`,
   `rt: []`, and `icc: 1`. Copy the checklist too (I).
2. Turn the to-do into the first copy:
   `{"rt": ["<template>"], "sr": <first date>, "tir": <first date>, "st": 1, "md": <now>}`.

| Template field | Fixed schedule | After completion |
|---|---|---|
| `tir` | Second date | `null` |
| `icsd` | Second date | Day after the first date |

A to-do in a repeating project can't have its own rule, and a copy can't repeat.

### Creating the next copy

On the day in `tir`, an app creates the copy and changes the template in the same
commit (O):

| Template field | Fixed schedule | After completion |
|---|---|---|
| `icc` | One more | One more |
| `icsd` | Day after the copy's date | Day after the copy's date |
| `tir` | Next date | `null` |
| `acrd` | Unchanged | `null` |

The copy has `lt: true`, `sr` and `tir` set to its date, and `cd` set to local
midnight of that date. It starts with `st: 2`, which becomes `1` later.

### Completing a repeating to-do

1. The to-do gets `ss`, `sp`, and `md`, like any other.
2. If the rule has `tp: 1`, the same commit changes the template (O):
   `{"acrd": <today>, "tir": <next start>}`. The next start is today plus `fa` units,
   plus `ts` days.

Step 2 is required. Without a date in `tir`, no app creates the next copy and the
repeat ends. Reopening the to-do sets both fields to `null`. An app has to be
running for the next to-do to appear.

What the apps write to pause or stop a repeat has not been seen.

## Recipes

Each example is the body of a [commit](#post-historykeycommit). Set `md` to the
current time on every change the user makes.

### Create a to-do

Send every field. The simplest is an Inbox item:

```json
{
  "Q9sihFX2SsvGaz6vv4J2Hf": {
    "t": 0,
    "e": "Task6",
    "p": {
      "tt": "Buy milk",
      "nt": {"_t": "tx", "t": 1, "ch": 0, "v": ""},
      "tp": 0,
      "ss": 0,
      "sp": null,
      "tr": false,
      "cd": 1773140400.120045,
      "md": null,
      "st": 0,
      "sr": null,
      "tir": null,
      "sb": 0,
      "dd": null,
      "dds": null,
      "do": 0,
      "ato": null,
      "lai": null,
      "ar": [],
      "pr": [],
      "agr": [],
      "tg": [],
      "rt": [],
      "dl": [],
      "ix": 0,
      "ti": 0,
      "rr": null,
      "rp": null,
      "rmd": null,
      "icc": 0,
      "icp": false,
      "icsd": null,
      "acrd": null,
      "lt": false,
      "xx": {"sn": {}, "_t": "oo"}
    }
  }
}
```

Change these for other kinds of item:

| To create | Set |
|---|---|
| A to-do for today | `st: 1`, `sr` and `tir` to today |
| A to-do for a later date | `st: 2`, `sr` and `tir` to the date |
| A to-do in a project | `pr: [project]`, `st: 1` |
| A to-do under a heading | `agr: [heading]`, `pr: []`, `st: 1` |
| A to-do in an area | `ar: [area]`, `st: 1` |
| A project | `tp: 1`, `st: 1`, and `ar` for an area |
| A heading | `tp: 2`, `st: 1`, `pr: [project]` |

### Read a to-do

There is no request for one item. [Replay](#replaying) the history, then look it
up by ID.

### Change a to-do

Each row is the `p` of a modify (`"t": 1`). Send only the fields that change, plus
`md`.

| Change | Fields |
|---|---|
| Rename | `{"tt": "Buy oat milk"}` |
| Replace the notes | `{"nt": {"_t":"tx","t":1,"ch":515813530,"v":"Whole milk"}}` |
| Complete | `{"ss": 3, "sp": 1773144000.482913}` |
| Cancel | `{"ss": 2, "sp": 1773144000.482913}` |
| Reopen | `{"ss": 0, "sp": null}` |
| Move to the Trash | `{"tr": true}` |
| Restore | `{"tr": false}` |
| Move to Today | `{"st": 1, "sr": 1773100800, "tir": 1773100800, "sb": 0}` |
| Move to This Evening | `{"st": 1, "sr": 1773100800, "tir": 1773100800, "sb": 1}` |
| Schedule for later | `{"st": 2, "sr": 1773360000, "tir": 1773360000, "sb": 0}` |
| Move to Anytime | `{"st": 1, "sr": null, "tir": null, "sb": 0}` |
| Move to Someday | `{"st": 2, "sr": null, "tir": null, "sb": 0}` |
| Set the deadline | `{"dd": 1773360000}` |
| Remove the deadline | `{"dd": null}` |
| Add a reminder at 12:00 | `{"ato": 43200}`, with `sr` set |
| Replace the tags | `{"tg": ["FQxaqvLBkbR5q2Q5oRoknc"]}` |
| Move to a project | `{"pr": ["BVU8qZ9dNjrdxLvDHPvfDS"], "ar": [], "agr": []}`, and `st: 1` from the Inbox |
| Move under a heading | `{"agr": ["VJ1edXTP9q3PmFDUuy8EQh"], "pr": [], "ar": []}` |
| Move to an area | `{"ar": ["BVU8qZ9dNjrdxLvDHPvfDS"], "pr": [], "agr": []}` |

Arrays are replaced, not merged. To add a tag, send all the tags the item should
have. When you move an item, clear the old parents.

### Complete a project

The app asks what to do with open to-dos. One commit then completes or cancels
them (`ss` of `3` or `2`), completes the open headings, and completes the project
(O). To-dos in the Trash stay as they are.

### Convert a to-do to a project

The apps never change `tp`. One commit creates a new project with the same details,
creates a to-do in it for each checklist item, and deletes the old to-do and its
checklist items (O).

### Delete a to-do

Move it to the Trash with `tr: true` unless the user asked for permanent deletion.
To delete for good:

```json
{"Q9sihFX2SsvGaz6vv4J2Hf": {"t": 2, "e": "Task6", "p": {}}}
```

The apps have also written a [tombstone](#tombstones-tombstone2):

```json
{
  "FQxaqvLBkbR5q2Q5oRoknc": {
    "t": 0,
    "e": "Tombstone2",
    "p": {"dloid": "Q9sihFX2SsvGaz6vv4J2Hf", "dld": 1773144000.482913}
  }
}
```

Delete the item's checklist items as well.

### Checklist items

| Operation | `t` | `p` |
|---|---|---|
| Create | `0` | `{"tt":"Passport","ts":["Q9sihFX2SsvGaz6vv4J2Hf"],"ss":0,"sp":null,"ix":0,"cd":1773140400.120045,"md":null,"lt":false,"xx":{"sn":{},"_t":"oo"}}` |
| Rename | `1` | `{"tt":"Passports","md":1773144000.482913}` |
| Complete | `1` | `{"ss":3,"sp":1773144000.482913,"md":1773144000.482913}` |
| Reorder | `1` | `{"ix":3,"md":1773144000.482913}` |
| Delete | `2` | `{}` |

### Areas

| Operation | `t` | `p` |
|---|---|---|
| Create | `0` | `{"tt":"Home","tg":[],"ix":0,"xx":{"sn":{},"_t":"oo"}}` |
| Rename | `1` | `{"tt":"House"}` |
| Delete | `2` | `{}` |

### Tags

| Operation | `t` | `p` |
|---|---|---|
| Create | `0` | `{"tt":"Errand","sh":null,"pn":[],"ix":0,"xx":{"sn":{},"_t":"oo"}}` |
| Rename | `1` | `{"tt":"Errands"}` |
| Set the shortcut | `1` | `{"sh":"e"}` |
| Move under another tag | `1` | `{"pn":["FQxaqvLBkbR5q2Q5oRoknc"]}` |
| Delete | `2` | `{}` |

Before you delete an area or tag, remove its ID from the items that use it. The
server does not do this. Deleting a tag in the apps also deletes the tags nested
under it.

## Writing safely

The server stores whatever it receives, and every device then replays it. A bad
commit can only be removed by resetting the history.

- **Generate real identifiers.** An invalid ID crashes the apps on every sync (S).
- **Send every field on create.** Include `xx`.
- **Keep `st` and `sr` consistent.** `st: 2` with today's date has been reported
  to crash the Mac app (S).
- **Never create a heading with `st: 0`.** It has been reported to crash the app
  too (S).
- **Encode dates as midnight UTC.**
- **Use the CRC-32 for `ch`.**
- **Be careful with repeating items.** Follow [Repeat rules](#repeat-rules). Don't
  give a template a start date or deadline.
- **Handle `409`** by syncing and checking the change again. Don't resend it
  blindly.
- **Ignore unknown fields** when you read, and don't send them back.
- **Test with a separate account.**

## Open questions

- What the apps write to pause or stop a repeat, to trash a copy that repeats after
  completion, and to repeat a project.
- Whether a commit is accepted without `Authorization`, as reads are.
- Which headers a commit requires.
- What `_cnt` does.
- The contents of `rp` and `rmd`, and what `usat` means.
- Values of `status` and `issues` for accounts with problems.
- Rate limits. None were seen.
