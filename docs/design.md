# English

**Updated:** 2026-12-02 (maillens version 0.1.4). This describes the current code of `internal/source/outlook`, `internal/engine`, `internal/attach`, `internal/store/pg`, `internal/web`, `internal/auth`, `internal/access`, `internal/accounts`, `internal/dashapi` and `cmd/maillens`. The sign-in and the access rules are described in more detail in [web.md](web.md).

## 1. Goal

The mailbox is large (50 GB) and Outlook's own search is slow. maillens copies the *text* of the mail into PostgreSQL, where a full text index answers in milliseconds, and keeps the copy equal to the mailbox. The mail itself stays in Outlook, and "Open in Outlook" goes back to the original. The attachments are saved as files in a folder of your choice (`attachments.dir`), once per distinct content, and linked from the database; without that setting only their names are indexed. One schema holds one mailbox.

## 2. Components

```text
Outlook (COM, classic Outlook)             PostgreSQL                        attachment folder
        |                                       ^                                   ^
        v                                       |                                   |
internal/source/outlook  -->  internal/engine --> internal/store/pg  <--  internal/web  <--  browser
   (source.Source)            (compare, read,       (store.Writer,         (store.Reader)
                               apply, safeguards,    store.Reader,
                               attachments)          store.AttachmentIndex)    internal/attach (files, clean up)
                    cmd/maillens: check, migrate, sync, serve (run), gc, search, status
```

- `internal/source` defines `Source` (stores, folders, bulk scan, item count, read one item, read the recipients of one item, save the attachments of one item). `internal/source/outlook` implements it with COM; `internal/source/outlook/convert.go` holds what needs no COM and is unit tested.
- `internal/store` defines `Writer` (what a sync needs), `Reader` (what the page needs; every read takes the `model.Scope` of the person who asks) and `AttachmentIndex` (what the clean up needs). `internal/store/pg` implements all three.
- `internal/engine` is the synchronisation. It only knows the interfaces, so it is tested with a fake source and a fake database.
- `internal/attach` is the attachment folder: where a file goes, how it is named, how unreferenced files are removed.
- `internal/web` is the HTTP server, the pages (`html/template` files in `internal/web/templates`) and the files in `internal/web/static` (no build step, no external files).
- `internal/auth` is the sign-in: the sessions (Redis or memory), the login with an account and password or by Windows single sign-on, the limits of failed sign-ins, and the guards that put the signed-in person into the request. `internal/access` decides who may see which mail (a `model.Scope` for every request) from the table of accounts that `internal/accounts` reads. `internal/dashapi` and `internal/pyobj` talk to the Dash application (passwords, accounts) and the Windows sign-on service. `internal/i18n` holds the English and Chinese texts of the pages.
- `cmd/maillens` holds the commands, and the background thread of `serve` (`background.go`).
- `internal/config`, `internal/logx`, `internal/model`, `internal/version` are small support packages.

## 3. Data model

One schema (default `maillens`, setting `postgres.schema`) holds one mailbox and its data files:

| Table | Purpose |
|---|---|
| `schema_version` | the applied migrations |
| `message` | one row per Outlook item: where it is (`store_key`, `entry_id`, `folder_path`), who and when, the text (`body`), the attachment names, the generated `search` column, `attachments_done_at` (NULL until the attachments of the message were looked at), the addresses of the people the message is about (`people`, `bcc_addrs`, `bcc_names`) and `recipients_done_at` (NULL until the recipients were read) |
| `attachment` | one row per file in the attachment folder: `uid` (`<md5>.<type>`, also the file name), `md5`, `type`, `size_bytes`, `added_at` |
| `message_attachment` | the attachments of a message: `message_id`, `position` (in Outlook's list), `file_name`, `size_bytes`, `uid` (NULL when the data was not saved) and `state` |
| `scan_state` | per folder: the watermark, Outlook's item count, the number of messages the index held, the time of the last complete scan (section 5) |
| `mailbox` | one row at most: the mailbox the schema belongs to (section 8) |
| `sync_run` | one row per sync run with its counts, shown on the page and by `maillens status` |

`message` is unique on (`store_key`, `entry_id`). `store_key` is `mailbox:<mailbox name>` or `pst:<path of the .pst file>` in lower case. `folder_path` is Outlook's folder path without the leading `\\`, so it is unique across stores. Deleting a message deletes its `message_attachment` rows (`ON DELETE CASCADE`), not the files: an `attachment` row stays until `maillens gc` finds that no row refers to it.

The `search` column is a stored generated `tsvector` of the `english` configuration with weights: subject A, sender B, recipients and attachment names C, body D. Only the first 400,000 characters of a body are indexed because a `tsvector` is limited to 1 MB; the whole body is stored. Angle brackets are turned into spaces before the text is indexed (and before the snippet is built): the parser of PostgreSQL reads `<ABC123>` as an HTML tag and drops it, together with the part number, lot number or error code that mail often puts between brackets. Indexes: GIN on `search`, B-tree on `received_at`, on `folder_path`, and on `internet_message_id`; a GIN index on `people`; partial indexes on the messages whose attachments are pending and on those whose recipients are pending.

The tables are created by `maillens migrate` (also run by `sync`, `serve` and `gc`). Migrations are numbered and applied once, under a lock. Migration 2 (version 0.1.2) only adds: a column, four tables and indexes, and changes nothing that version 0.1.1 made. Version 0.1.1 still reads a migrated schema (checked with `status`, `search` and `migrate`) and its writes touch no new column, so a machine that has not been updated yet can share the database for a while. The messages that were stored by 0.1.1 and have attachments are pending: their attachments are saved by the first run that has `attachments.dir`.

Migration 3 (version 0.1.4) also only adds: the columns `people` (the lower case SMTP addresses of the sender and of everybody in To, Cc and Bcc, each once: the only thing a person is matched against, never a display name), `bcc_addrs`, `bcc_names` and `recipients_done_at`, and the two indexes. It sets `people` of every stored message to its sender (when the sender is an address: one `@`, no space, comma or semicolon), so the mail a person sent is theirs at once; the recipients follow from the pass of the sync (section 5). The migration runs in one transaction and holds the table while it adds the columns, fills `people` and builds the two indexes: seconds for tens of thousands of messages, so run `maillens migrate` when nobody is searching.

## 4. Reading Outlook

Outlook's object model is single threaded, so `outlook.Source` runs every COM call on one goroutine locked to one operating system thread (COM apartment); the methods hand their work to it.

- **Connection.** `GetActiveObject("Outlook.Application")` connects to the running Outlook; with `outlook.start_if_needed` it creates one when none runs. Both fail unless the program runs at the same privilege level as Outlook; the error wraps `outlook.ErrUnavailable` and says so. An Outlook that a program started has no window and is not reachable with `GetActiveObject` (it is not registered), but `CreateObject` attaches to it; `Source.StartedByUs()` tells that Outlook was reached by creating it. Such an Outlook ends with its last client.
- **Stores.** `Session.Stores`, kept when `ExchangeStoreType` is 0 (primary mailbox) or 3 with a `.pst` file path. Shared mailboxes, the online archive, public folders and IMAP caches are left out. A store that Outlook cannot open (a `.pst` on a share that another Outlook has open) is skipped with a warning; nothing is deleted from a store that was not scanned.
- **Folders.** The folder tree of each store, mail folders only (`DefaultItemType` = mail). Left out, with everything below them: Deleted Items, Junk E-mail, Drafts, Outbox, Sync Issues and its subfolders, and RSS Feeds, all found by their default folder constant and therefore in any language; hidden folders (`PR_ATTR_HIDDEN`); the names listed in `convert.go`; and the folders of `outlook.exclude_folders`. A folder that cannot be read makes the list *incomplete* (`source.ErrPartial`), which disables deletions.
- **Bulk scan.** `Folder.GetTable` with the columns of `tableColumns` returns subject, sender, times, size, Message-ID, flags and so on for every item without opening it. Only items of message class `IPM.Note*` are kept. Times come in UTC. One column name that Outlook does not know fails the scan of every folder. For a scan for changes the table is created with the filter `@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss'` (the modification time, in UTC; checked against a real Outlook: the filter is exact in UTC, strictly after, and does not depend on the time zone of the machine). The table reports whole seconds, rounded, while Outlook keeps more, so a time can be half a second off: a scan starts `timeSlack` (2 s) before its limit. A filter that Outlook refuses makes `ListMeta` return `source.ErrNoFilter`, and the engine scans the folder completely.
- **Item count.** `Folder.Items.Count` is the number of items of every kind in a folder (meeting requests and reports included) and answers at once.
- **Reading an item.** The table cuts long values (the body, and any string at 255 characters), so the body, the subject and the recipients (and the attachment names, only when the table said there are attachments) are read item by item with `GetItemFromID`. Numbered signature pictures (`image001.png`) and hidden attachments (`PR_ATTACHMENT_HIDDEN`: the pictures a mail shows inside its text) are not attachments.
- **Saving attachments.** `Source.Attachments` opens the item once, lists its attachments (`FileName`, `Size`, `Type`; hidden ones and numbered pictures left out) and, for those that the engine wants, calls `Attachment.SaveAsFile` into the staging file the engine names. A mail attached as an item (`olEmbeddeditem`) is saved as a `.msg` file; a link (`olByReference`) holds no data and is only recorded. The `Size` of an attachment is what Outlook reports and may include overhead (a 26 byte `.zip` reported 7,987): it is used for the size limit and recorded for attachments that were not saved; for a saved attachment the size of the file is recorded.
- **Release.** Every COM object is released; a long run would otherwise leak.

The program only reads Outlook. The helpers that write to Outlook (creating mail, moving, deleting) exist only in the tests against a real Outlook, and only touch a scratch store (`AGENTS.md`, 10.9).

## 5. The sync

One run takes the lock (a PostgreSQL advisory lock, so two programs cannot sync at once), connects to Outlook, checks the mailbox of the schema (section 8) and, per store, the primary mailbox first and then the `.pst` files, so that recent mail is searchable early:

1. loads what the database holds for the store (`known`, keyed by entry id) and the state of every folder (`scan_state`);
2. lists the folders and scans each one, **completely** or **for changes** (below), into `current`, keyed by entry id;
3. builds a plan (`internal/engine/plan.go`):

| Situation | Action |
|---|---|
| entry id not stored | **read** it (new) |
| size changed | **read** it again |
| failed to read last time, and `-retry-failed` | **read** it again |
| only the modification time or folder changed (reading, flagging, categorising a mail do this) | **update** the cheap fields, no read |
| stored entry id missing from Outlook, and a new item has the same Message-ID and time of delivery | **move**: the stored row follows the item (a move gives a new entry id and, in a real Outlook, a size that is a few hundred bytes larger, so the size cannot be part of the key; without a time of delivery the size is used) |
| stored entry id missing from Outlook, no such item | **gone**: delete (section 7) |

   Only a folder that was scanned completely can say that an item is gone.
4. applies moves and updates, then reads what is new **newest first** in batches (`sync.batch_size` messages, or 8 MB of text), then deletes what is gone;
5. remembers how far it saw (the scan states), when that is safe;
6. reads the recipients of the messages whose recipients were never read: the mail indexed before 0.1.4, and the mail whose item could not be opened when it was read. Who may see a message depends on them (`internal/engine/recipients.go`, [web.md](web.md) section 5);
7. saves the attachments of the messages that have none saved yet (section 6).

### Reading only what changed (the watermark)

With `sync.incremental` (default on) a folder is scanned **for changes**: only the items whose modification time is later than the **watermark** of the folder, less `sync.watermark_overlap_minutes` (30) and 2 seconds. The watermark is the newest modification time seen in the folder, never later than the time the scan began, and it is kept in the table `scan_state` of the schema, so it goes where the index goes: a database that is rebuilt starts from scratch, which a value in the configuration file could not do.

A scan for changes cannot see what has left a folder, and cannot see a moved or late-arriving item whose modification time is old (a move does not change the modification time; Outlook downloads mail that arrived while it was offline with the time of its arrival at the server). So the folder is scanned **completely** when:

- it has no state (first run, new folder), or the state has no watermark;
- `sync -full`, `-retry-failed` or `-allow-mass-delete` was given, or `sync.incremental` is off;
- its last complete scan is older than `sync.full_scan_hours` (24; 0 scans completely in every run);
- the messages the index holds for the folder are not as many as the last run left there (someone changed the table);
- `sync.check_folder_counts` is on and Outlook's item count differs from the count at the last scan by another number than the new items the scan for changes found: a deletion, a move out or in, an item of another kind, or a mail that arrived late make the count differ, and the folder is scanned again completely (one `Folders.Items.Count` per folder is the whole cost of the check);
- the source cannot filter (`ErrNoFilter`).

The states are only written when the run saw everything and applied everything: a run with `-limit`, an interrupted run, a run in which a folder could not be scanned, and a run in which a safeguard held back deletions leave the states as they were, because a watermark that moved past a message that was not read would hide it from the next run. A folder that is gone from Outlook loses its state. What a run did is in its summary (`folders: 1 scanned completely, 5 for changes only`) and in the log.

Properties:

- **Resumable without a checkpoint.** Every batch is committed; after an interruption the next run compares again and carries on with what is missing.
- **An unreadable item** is stored with what the scan knew (subject, sender, dates) and an error text, and is not read again by accident. An item that vanished between scan and read is skipped.
- **Partial runs** (`-limit`, `-folder`, `-store`) only look at what they were asked to; `-folder` also restricts the stored side, so folders outside the filter are never deleted. `-limit` counts over the whole run, not per store, for the messages whose text is read and, separately, for those whose recipients are read and for those whose attachments are saved; every selected folder is still scanned.
- Bodies longer than `sync.body_max_chars` are cut at a character boundary and flagged.
- **Recipients.** The recipients of a new or changed message are read together with its text. The SMTP address of each comes from the recipient, its property `PR_SMTP_ADDRESS` or its address entry (`AGENTS.md`, 10.17); the sender and all of them, in lower case, become `people`. A message whose recipients could not be read stays pending. A message that is read again and whose recipients cannot be read this time keeps the ones that are known, gains the sender it has now and goes back into the pass (`recipients_done_at` is cleared), which replaces the list with what Outlook says: a failed read never makes somebody lose a message. A pass of 10 failures in a row ends for this run; `serve` remembers for the life of the process which messages failed and leaves them out of the next 3 runs (`engine.RetryMemory`), so that a few messages that fail for good at the front of the queue do not keep the older mail waiting.
- `-dry-run` scans and compares but changes nothing and records no run.
- A move and a change of flags that happen between two runs of a folder that is scanned for changes can still be missed when they cancel out in the count (one mail out and one in at the same moment); the complete scan every `sync.full_scan_hours` finds them.

## 6. Attachments

With `attachments.dir` set, the attachments of every message are saved, in the same run after the text of the message (a message is searchable before its attachments are saved), newest first.

- **What is saved.** Every attachment that Outlook lists, except: numbered signature pictures and hidden attachments (not listed at all); links (`link`: the mail holds no data); file types of `attachments.skip_types` (`skipped_type`; by default programs and scripts: `exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`, which nobody should run by accident from the folder and which antivirus programs delete there; `[]` saves everything); files larger than `attachments.max_size_mb` (`skipped_size`; 0 is no limit). What was not saved is recorded with its name and its state. An attachment that Outlook cannot save is recorded as `error`; `sync -retry-failed` tries it again.
- **Where it goes.** `<attachments.dir>\<first two characters of the MD5>\<md5>.<type>`: the MD5 of the content (recognition, not security) and the type, the extension of the file name in lower case (`bin` when it has none that is usable, `msg` for a mail attached as an item). The same content with another type is another file. However many mails carry a file, one copy is kept; `message_attachment` links every message to it by `uid`, and keeps the name the mail gives it.
- **How it is written.** Outlook saves into `<attachments.dir>\.tmp\<random>.part`; the MD5 is computed from that file; it is moved to its place (on the same volume, so atomically) unless a file of the same name and size is there already, in which case it is removed. A killed run leaves staged files, which `maillens gc` removes after a day. A file of the same name but another size is a damaged copy and is replaced.
- **When it is done.** The records of a message are written in one transaction together with `attachments_done_at`. A message is pending while that is NULL and it has attachments. A message that is read again (`Upsert`) is pending again only when its attachments can have changed: another list of names, or a size that moved by more than 8 KB (reading or flagging a mail changes the size by a few hundred bytes). An interrupted run leaves the rest pending; the next run carries on. A message that vanished meanwhile stays as it is until the next scan sorts it out.
- **Slices.** A run of `serve` spends at most `attachments.slice_minutes` (10) on attachments: then it stops, the rest stays pending, and the next run starts after 15 seconds (instead of `sync.interval_minutes`) with a look for new mail. So the first run over an index that is already full (13,752 messages with attachments in the real one) does not keep new mail waiting for hours. `maillens sync` has no limit.
- **Disk space.** Saving stops with an error when the free space of the disk is below `attachments.min_free_mb` (checked every 20 messages). `maillens check` shows the folder, its free space and the number of skipped types.
- **The database holds a uid, not a path.** Each machine that serves the page sets its own `attachments.dir` (a local folder, or the share of the machine that saves them).
- **Clean up (`maillens gc`).** An `attachment` row that no `message_attachment` row refers to, and that is older than `attachments.gc_min_age_hours` (24), is an orphan; its file is removed, after the row (the row is only removed when nothing refers to it, so a file that a message refers to is never removed). Orphans appear when messages are deleted from the index. `serve` runs the clean up after a sync every `attachments.gc_interval_hours` (24; 0 leaves it to the command). The clean up takes the lock of the sync. It refuses to remove more than 100 files and more than 25 % of all files at once (`maillens gc -allow-mass-delete`): that points to messages that vanished from the index by mistake. `-dry-run` only counts.

## 7. Deletions and the safeguards

With `sync.mirror_deletions` (default on) a message that is gone from Outlook is removed from the index, so the index equals the mailbox. That is the dangerous part of a sync: if a store is missing (a detached `.pst`, Outlook still loading, a folder that failed), "gone from the scan" looks the same as "deleted". Three safeguards:

1. **Incomplete scan.** If the list of folders was incomplete or any folder scan failed, nothing is deleted from that store in this run. The run says so and records it.
2. **Mass deletion.** A run that would remove more than `sync.mass_delete_min` messages **and** more than `sync.mass_delete_percent` of the store is refused (`maillens sync -allow-mass-delete` applies it, scanning every folder completely). The defaults are 1000 messages and 10 %.
3. **Order.** Deletions come last, after everything new was stored, so an interrupted run loses nothing.

A store that Outlook cannot open is not scanned at all, so none of its messages is judged. A message that a run held back (safeguards) is looked at again by the next run, because that run does not move the watermarks. With `mirror_deletions` off, nothing is ever removed and the index becomes an archive. Deleting a message does not delete its attachment files (section 6).

## 8. One schema, one mailbox

A schema belongs to one mailbox, so that the mail of two people (or of two accounts) is never mixed on a search page, and the sync of one never deletes the mail of the other. The first sync binds the schema to the primary mailbox of the Outlook it reads (the store key `mailbox:<name>`, in the table `mailbox`). A schema from before the binding existed belongs to the mailbox whose messages it holds. Every later run checks it before it reads anything: when the primary mailbox of this Outlook is another one, the run stops with an error that names both and proposes a schema name (`mb_<name>`, for example `mb_jane_doe_example_com`); `maillens check` says the same, and `maillens status` shows the mailbox. The check does not depend on `-store`: the data files of a profile belong to the mailbox of that profile. To index another mailbox, use another schema (`postgres.schema`) in another configuration; the schemas can share a database.

Without a primary mailbox in `outlook.stores` there is no mailbox to bind: nothing then stops another mailbox from using the schema, and `check` warns. When the display name of the mailbox changes in Outlook, the store key changes with it: the messages of the old key look gone (the mass deletion safeguard refuses) and the check refuses the new name; rename the store keys in the table, or use a new schema.

## 9. The background sync of `serve`

`maillens serve` opens the page and, with `sync.background` (default on) and without `-no-sync`, starts a thread that syncs every `sync.interval_minutes` after the end of the previous run. `run` is the old name of `serve`. The port is opened first, so that a port in use is reported at once.

- **Outlook not running** (or running at another privilege level) is a normal state: the thread logs it once (again when the text changes), the page says "waiting for Outlook", and it tries again after two minutes. The same for a schema that belongs to another mailbox ("blocked").
- **The connection.** When `outlook.start_if_needed` is on and Outlook was not running, maillens starts it (without a window) and keeps the connection for as long as `serve` runs, so that the cycles cost a scan and not the start of Outlook. Outlook ends with `serve` (Ctrl+C, closing the window). An Outlook that a person started is only connected for the time of a run. A failed run drops a kept connection; the next run connects again. A `serve` that is killed leaves the headless Outlook for several minutes (8 in a test), until Windows notices that its client is gone; `go test` with `MAILLENS_TEST_OUTLOOK_QUIT=1` (`TestOutlookQuitHeadless`) asks it to quit.
- **The clean up** of the attachment folder runs after a successful sync every `attachments.gc_interval_hours`.
- **The recipients** of the mail indexed before 0.1.4 are read in slices of `attachments.slice_minutes` as well, before the attachments; while any are left the next run starts after 15 seconds. Until they are read, people other than the owner see less mail than they will. Messages that failed wait for the next 3 runs, so that a few that fail for good do not stop every run.
- **The page** shows the state (`syncing`, `idle` with the time of the last run, `waiting for Outlook` with the reason, `not syncing here`), the number of attachment files and the messages still to do, and the messages whose recipients are still to be read (to the owner of the mailbox only).
- `serve -no-sync` (or `sync.background: false`) only serves the page and needs no Outlook: for a machine that only searches. `maillens sync` runs once and can run while `serve` syncs: they take the same lock, and the one that comes second says so.

## 10. Search

The query is parsed by PostgreSQL's `websearch_to_tsquery('english', ...)`: words are combined with AND, `"a phrase"`, `a OR b`, `-excluded`. The `english` configuration stems words (attached, attaching, attach) and **drops stop words**: a query made only of words such as "the" or "after" finds nothing, and the page says so.

Three shapes (`internal/store/pg/search.go`):

- **Relevance (default with a query).** The newest `search.max_candidates` matches (default 5000) are ranked with `ts_rank_cd`, because ranking needs the whole `tsvector` of every candidate. The page and `maillens search` say when the set was cut.
- **Newest first.** Paged straight from the date index; not limited.
- **No query.** The newest messages that fit the filters.

Every query, count and folder list is limited to the **scope** of the person (section 12 and [web.md](web.md) section 4): all mail for the owner of the mailbox; for everybody else the messages whose `people` hold their address (`people && $n::text[]`, with the GIN index); nothing, without asking the database, when the person has no address. Only a text that is an address (`model.ValidAddress`: one `@` with something on both sides, no space, control character, comma, semicolon, angle bracket, quote or backslash) goes into the array, and a scope without one is `FALSE`. The candidates of the relevance ranking are taken inside the scope, so what a person cannot see never decides what they are shown. The state of the whole index (`Status`) takes the scope as well and refuses any scope but all mail (`store.ErrOwnerOnly`), so the rule that it is for the owner does not rest on the page alone.

Filters: sender (part of name or address, case insensitive), received from/until (the end day included), folder (the folder and everything below it), attachments only (messages that have attachments). Snippets come from `ts_headline`; the matches are wrapped in control characters that the page turns into `<mark>` after escaping everything else.

## 11. The web page

`internal/web` serves the pages (`/` the search page, `/login`, `/help` the user guide), `/static/*`, a read-only JSON interface and the attachment downloads: `/api/search`, `/api/message/{id}` (with `attachment_files`: position, name, size, state, and a `url` for the files that are in the attachment folder of this machine), `/api/status` (for the owner with the attachments, the mailbox, the recipients still to read and the state of the background sync, for anybody else only how many messages they can see; the sync state is live, the rest is cached for 30 s per scope), `/api/folders` (cached for 5 min per scope) and `/attachment/{id}/{position}`; with the sign-in also `/lang` (the language) and `/auth/*` (login, logout, Windows sign-in). All of it is below `web.base_path`. Every handler but the login page, the static files and the language switch is wrapped by `guarded`: with `auth.enabled` it puts the signed-in person (`access.Principal`, with their scope) into the request and refuses everybody else (a page redirects to the login page, the interface answers 401); without it the person is the owner and only loopback names are answered. A handler never builds the scope of a read itself, and a request that has no person is refused (fail closed). The port is opened before the address is announced and before the first sync, so that a port in use is reported at once. The page has no inline script or style (the Content-Security-Policy forbids them: the texts for the scripts are in a `<script type="application/json">` block) and builds everything with `textContent`, except the snippet, which the server has escaped. The header shows the logo (two `<img>` elements of the same drawing, `/static/logo.svg` and `/static/logo-dark.svg`, of which the style sheet shows the one that fits the theme) and the tab icon is `/static/favicon.svg`: plain drawings, images of the same origin, with their colours as attributes (a style sheet inside an image would be blocked by the policy), so the policy allows them (see [logo.md](logo.md)). The same icon is linked into `maillens.exe` as a Windows resource (`cmd/maillens/icon_windows_amd64.syso`, written by `scripts/genicon`).

An attachment is only ever sent as a download: `Content-Type: application/octet-stream`, `Content-Disposition: attachment` with the name made safe for a header (control characters dropped, path characters replaced; a name in another script is encoded as RFC 2231), `nosniff`, `no-store`. The file is found through the uid in the database, and a uid is only accepted in the form `<32 hex>.<type>`, so no path can be built from a request. A request answers 404 (and says why) when the attachment was not saved, or its file is not in the folder of this machine; for a message that the person may not see it answers exactly as for a message that does not exist. Ranges are supported.

"Open in Outlook" is a link `outlook:<entry id>` that Windows hands to Outlook; only the owner of the mailbox is sent it. It is best effort: it needs the item to be in the default store and to still have that entry id (a moved item gets a new one until the next sync).

## 12. Security and privacy

- Mail text never leaves the machine. Without the sign-in there are no network calls other than the database connection, none to the internet. With it, the sign-in talks to the Dash application (the account and password a person types, nothing of the mail), to the Windows sign-on service (for the result of a token), to Redis (the sessions) and to the PostgreSQL database of the accounts (read only; its password column is never read).
- Without `auth.enabled`, `web.listen` must be a loopback address (validated at start) and requests are only answered when the `Host` header is a loopback name (a web page of another site that resolves its own name to 127.0.0.1 is refused). With `auth.enabled` the page may listen on any address, behind a reverse proxy that ends TLS: every page and call needs a session, `web.allowed_hosts` limits the names, a session is a random 32 byte identifier in an `HttpOnly`, `SameSite=Lax` cookie (`Secure` over HTTPS), failed sign-ins are limited per address and per account, and the sign-in routes need the header `X-Requested-With` and refuse requests that are cross-site (an `Origin` that is not an http(s) address with a host, such as `null`, included). The address to go to after the sign-in is checked as written and as the browser reads it (`%2e%2e`), the Host header is read strictly (`auth.HostOf`), the Dash API and the sign-on service are asked without following redirects (the password would go with them), and what the sign-on service sends is read as data into at most 10,000 values. A new sign-in ends the session that the browser held. In both cases the page only reads (the sign-in routes are the only POSTs), sets no CORS headers, and sends `Cache-Control: no-store`, `nosniff`, a restrictive Content-Security-Policy, `Referrer-Policy: no-referrer` and `X-Frame-Options: DENY`.
- **Who sees which mail is decided in one place** (`access.Resolver`, once for every request, from the newest row of the account in the table; the table is remembered for 60 seconds) and **applied in SQL** by every read of the store. The result fails closed: no person, no address, an account that is not active and a table that cannot be read all mean no mail. A message outside the scope is answered exactly like a message that does not exist. The Bcc list, "Open in Outlook", the state of the index and the totals are for the owner only. A text in the account table that is not an address (a placeholder) counts as no address. [web.md](web.md), section 4.
- Errors shown in the browser say only that something failed; the details go to the log.
- Logs never contain subjects, bodies, addresses, attachment names or what was searched for; they contain counts, folder paths, error texts, the employee code of the person who asked and the id of a message. `maillens check` prints counts and timings only.
- Connection errors are scrubbed of the password. The password may live in the environment variable `MAILLENS_PG_PASSWORD` instead of the file.
- The database holds the text of all mail in clear, and the attachment folder holds the files of all attachments in clear: protect both like the mailbox (disk encryption, access rights; the folder should be readable by you only, and not by the groups that can read your other folders). Attachments are files that came in mail: a macro workbook is one too, and nothing here opens it; the page sends it as a download. If your backup scripts cover these folders, decide whether they belong in them.
- Programs and scripts are not saved by default (`attachments.skip_types`), so that nothing runnable lies in the folder and antivirus programs do not delete files from it.

## 13. Performance

Measured on one laptop with Outlook 16.0 and PostgreSQL 18.7.

2026-12-01 (version 0.1.1, local PostgreSQL 16.4): a cached mailbox of 2,252 messages and a 45 GB `.pst` file on a network share with 46,520.

| What | Measured |
|---|---|
| full sync of everything | 20 minutes |
| a run with next to nothing new (every folder scanned completely) | 5 minutes |
| bulk scan | 6 to 10 ms per item, in the cache and on the share alike |
| reading items | about 100 per second from the cache, 55 to 90 per second from the share |
| memory while syncing | maillens about 100 MB, Outlook 220 to 240 MB, both flat |
| database for 48,772 messages | 269 MB |

2026-12-02 (version 0.1.2, PostgreSQL 18.7 with the data on a network share; the `.pst` could not be used: another process held it):

| What | Measured |
|---|---|
| first run of 0.1.2 on the stored mailbox (5 folders scanned completely, 4 new, 2 moved, 14 deleted) | 23 seconds |
| the same mailbox scanned for changes only (5 folders, no change) | under 1 second |
| a cycle of `serve` with a kept connection to Outlook, with one new mail | 0.4 seconds |
| the whole mailbox (2,256 messages) with the attachments of 216 messages: 242 new files, 105 already stored, 638 MB | 47 seconds |
| the newest 400 messages, 62 of them with attachments: 63 new files, 34 already stored, 195 MB | 6 seconds for the attachments |
| search | newest first and phrases 10 to 35 ms; relevance 1 to 3 seconds for common words with the data on the share (see README) |

COM answers one call at a time. A complete scan is what a version without a watermark paid in every run: with a large `.pst` file minutes, during which Outlook is busy answering. The scan for changes, the count of each folder and the kept connection make a run that finds nothing cost about a second. A complete scan still happens for a folder whose count changed and once per `sync.full_scan_hours`. Not measured: a scan for changes of a large `.pst`, and the first run over the attachments of a `.pst` (the file was held by another process during the test; the logic is covered by the tests with a scratch `.pst`).

## 14. Limits

- Classic Outlook only ("new Outlook" has no COM). Outlook has to be running (or `start_if_needed`).
- The primary mailbox and attached `.pst` files only. A `.pst` that is not attached to the profile cannot be read; attach it in Outlook (File > Open & Export > Open Outlook Data File). A `.pst` on a share that another Outlook has open cannot be opened by a second one: the store is skipped (with a warning) until the other lets go.
- In cached Exchange mode Outlook only offers the mail it has downloaded. Mail older than what the profile keeps offline, or moved to the online archive, is not indexed.
- English text search. Other languages are stored and shown but not stemmed, and CJK text is not segmented into words: a Chinese or Japanese word inside a sentence is usually not found.
- Attachment contents are not indexed (names only); meeting requests and other non-mail items are not indexed. The attachments inside an attached mail are inside its `.msg` file and not saved on their own.
- A hidden attachment (a picture that the mail shows inside its text) is not saved or listed. Outlook decides what is hidden; maillens could not create one in a test (Outlook recomputes the flag when it saves), so this rule was checked by reading the code and not against a mail made for the purpose.
- One schema holds one mailbox (section 8).
- On a page with a sign-in a person is matched to mail by SMTP address only: a recipient that Outlook never resolved to one cannot be matched, and the members of a distribution list are not expanded (only the address of the list matches). Until the recipients of the mail indexed before 0.1.4 have been read (section 5), people other than the owner see less than they will, and a message whose item cannot be opened is seen by its sender and the owner only. The folder list of a person shows the names of the folders that hold mail they may see.
- With a sign-in the page depends on the table of accounts: when it cannot be read nobody, not even the owner, is let in. Reading the recipient addresses of a real Exchange mailbox, and how long the pass takes on a large one, have not been verified ([web.md](web.md), section 9).
- HTML mail is indexed as the plain text Outlook produces for it.
- The first run, and a run after Outlook's cache changed a lot, can take hours; so can the first run that saves the attachments of an index that is already full.

---

# 中文

**更新日期：** 2026-12-02（maillens 版本 0.1.4）。本文描述 `internal/source/outlook`、`internal/engine`、`internal/attach`、`internal/store/pg`、`internal/web`、`internal/auth`、`internal/access`、`internal/accounts`、`internal/dashapi` 和 `cmd/maillens` 的当前代码。登录和访问规则在 [web.md](web.md) 里有更详细的描述。

## 1. 目标

邮箱很大（50 GB），Outlook 自带的搜索很慢。maillens 把邮件的*文本*复制到 PostgreSQL，由全文索引在毫秒级回答，并让这份副本始终与邮箱一致。邮件本身仍留在 Outlook，"在 Outlook 中打开"会回到原邮件。附件按你指定的文件夹（`attachments.dir`）保存为文件，相同内容只存一份，并在数据库里建立链接；没有这个设置时只索引附件的名字。一个 schema 只放一个邮箱。

## 2. 组成

```text
Outlook（COM，经典版 Outlook）             PostgreSQL                        附件文件夹
        |                                       ^                                   ^
        v                                       |                                   |
internal/source/outlook  -->  internal/engine --> internal/store/pg  <--  internal/web  <--  浏览器
   (source.Source)            (比较、读取、         (store.Writer,         (store.Reader)
                               应用、保护措施、       store.Reader,
                               附件)                 store.AttachmentIndex)    internal/attach（文件、清理）
                    cmd/maillens: check, migrate, sync, serve (run), gc, search, status
```

- `internal/source` 定义 `Source`（存储、文件夹、批量扫描、条目数、读取单封邮件、读取单封邮件的收件人、保存单封邮件的附件）。`internal/source/outlook` 用 COM 实现它；`internal/source/outlook/convert.go` 放不需要 COM 的部分，有单元测试。
- `internal/store` 定义 `Writer`（同步需要的）、`Reader`（网页需要的；每个读取都带着提问者的 `model.Scope`）和 `AttachmentIndex`（清理需要的）。`internal/store/pg` 三者都实现。
- `internal/engine` 是同步逻辑。它只认识这些接口，所以用假数据源和假数据库测试。
- `internal/attach` 是附件文件夹：文件放哪里、怎么命名、怎样删除没人引用的文件。
- `internal/web` 是 HTTP 服务、页面（`internal/web/templates` 里的 `html/template` 文件）和 `internal/web/static` 里的文件（无需构建，无外部文件）。
- `internal/auth` 是登录：会话（Redis 或内存）、用账号和口令或 Windows 单点登录来登录、登录失败次数的限制，以及把已登录的人放进请求的守卫。`internal/access` 根据 `internal/accounts` 读取的账号表，决定谁能看哪些邮件（每个请求一个 `model.Scope`）。`internal/dashapi` 和 `internal/pyobj` 与 Dash 应用（口令、账号）和 Windows 单点登录服务通信。`internal/i18n` 放页面的中英文文字。
- `cmd/maillens` 是各命令，以及 `serve` 的后台线程（`background.go`）。
- `internal/config`、`internal/logx`、`internal/model`、`internal/version` 是小的辅助包。

## 3. 数据模型

一个 schema（默认 `maillens`，设置项 `postgres.schema`）放一个邮箱及其数据文件：

| 表 | 用途 |
|---|---|
| `schema_version` | 已应用的迁移 |
| `message` | 每个 Outlook 项目一行：位置（`store_key`、`entry_id`、`folder_path`）、发件人和时间、文本（`body`）、附件名、生成列 `search`、`attachments_done_at`（该邮件的附件被处理之前为 NULL）、邮件涉及的人的地址（`people`、`bcc_addrs`、`bcc_names`），以及 `recipients_done_at`（收件人被读取之前为 NULL） |
| `attachment` | 附件文件夹里每个文件一行：`uid`（`<md5>.<类型>`，同时也是文件名）、`md5`、`type`、`size_bytes`、`added_at` |
| `message_attachment` | 一封邮件的附件：`message_id`、`position`（在 Outlook 列表中的位置）、`file_name`、`size_bytes`、`uid`（数据没有保存时为 NULL）和 `state` |
| `scan_state` | 每个文件夹一行：水位线、Outlook 的条目数、索引里该文件夹的邮件数、上次完整扫描的时间（第 5 节） |
| `mailbox` | 最多一行：该 schema 属于哪个邮箱（第 8 节） |
| `sync_run` | 每次同步一行，含各项计数，显示在网页上和 `maillens status` 中 |

`message` 在（`store_key`，`entry_id`）上唯一。`store_key` 是小写的 `mailbox:<邮箱名>` 或 `pst:<.pst 文件路径>`。`folder_path` 是去掉开头 `\\` 的 Outlook 文件夹路径，所以在各存储之间唯一。删除一封邮件会删除它的 `message_attachment` 行（`ON DELETE CASCADE`），但不删文件：`attachment` 行会一直保留，直到 `maillens gc` 发现没有任何行引用它。

`search` 列是 `english` 配置的存储型生成 `tsvector`，带权重：主题 A，发件人 B，收件人和附件名 C，正文 D。正文只对前 400,000 个字符建索引，因为 `tsvector` 限制为 1 MB；完整正文仍会保存。建索引之前（以及生成摘要之前）会把尖括号换成空格：PostgreSQL 的解析器会把 `<ABC123>` 当成 HTML 标签丢掉，连同邮件里常放在尖括号中的型号、批号或错误代码一起丢掉。索引：`search` 上的 GIN，`received_at`、`folder_path`、`internet_message_id` 上的 B-tree；`people` 上的 GIN 索引；以及附件待处理的邮件和收件人待处理的邮件上的部分索引。

表由 `maillens migrate` 创建（`sync`、`serve`、`gc` 也会执行）。迁移带编号，加锁后只应用一次。迁移 2（版本 0.1.2）只做添加：一列、四张表和索引，不改动 0.1.1 创建的任何东西。0.1.1 仍能读取已迁移的 schema（用 `status`、`search` 和 `migrate` 检查过），它的写入也不碰新增的列，所以还没升级的机器可以暂时共用这个数据库。0.1.1 存下来且有附件的邮件处于"待处理"：第一次设置了 `attachments.dir` 的运行会保存它们的附件。

迁移 3（版本 0.1.4）同样只做添加：列 `people`（发件人以及每个 To、Cc、Bcc 的人的小写 SMTP 地址，各出现一次：一个人只用它来匹配，绝不用显示名）、`bcc_addrs`、`bcc_names` 和 `recipients_done_at`，以及两个索引。它把每封已存邮件的 `people` 设为它的发件人（发件人是地址时：一个 `@`，不含空格、逗号或分号），所以一个人发出的邮件马上就是他的；收件人随后由同步的这个阶段补上（第 5 节）。迁移在一个事务里进行，添加列、填写 `people` 和建两个索引期间表会被锁住：几万封邮件需要几秒钟，所以请在没有人搜索时运行 `maillens migrate`。

## 4. 读取 Outlook

Outlook 的对象模型是单线程的，所以 `outlook.Source` 在一个锁定到一个操作系统线程（COM 单元）的 goroutine 上执行所有 COM 调用；各方法把工作交给它。

- **连接。** `GetActiveObject("Outlook.Application")` 连接正在运行的 Outlook；设置 `outlook.start_if_needed` 后，在没有运行时会创建一个。两者都要求程序与 Outlook 运行在相同的权限级别，否则会失败；错误包装了 `outlook.ErrUnavailable` 并说明这一点。由程序启动的 Outlook 没有窗口，`GetActiveObject` 找不到它（它没有注册），但 `CreateObject` 能连上；`Source.StartedByUs()` 表示 Outlook 是通过创建得到的。这样的 Outlook 随它的最后一个客户端结束。
- **存储。** `Session.Stores`，只保留 `ExchangeStoreType` 为 0（主邮箱）或为 3 且有 `.pst` 文件路径的。共享邮箱、联机存档、公共文件夹和 IMAP 缓存不在其中。Outlook 打不开的存储（别的 Outlook 正打开着的共享上的 `.pst`）会带警告被跳过；没有扫描的存储不会删除任何东西。
- **文件夹。** 每个存储的文件夹树，只取邮件文件夹（`DefaultItemType` 为邮件）。以下文件夹连同其下内容一起排除：已删除邮件、垃圾邮件、草稿、发件箱、同步问题及其子文件夹、RSS 订阅，它们都按默认文件夹常量识别，因此与界面语言无关；隐藏文件夹（`PR_ATTR_HIDDEN`）；`convert.go` 里列出的名字；以及 `outlook.exclude_folders` 里的文件夹。有文件夹读取失败时，列表被视为*不完整*（`source.ErrPartial`），这会禁用删除。
- **批量扫描。** 使用 `tableColumns` 里的列调用 `Folder.GetTable`，无需打开项目就能得到每封邮件的主题、发件人、时间、大小、Message-ID、标志等。只保留邮件类别为 `IPM.Note*` 的项目。时间是 UTC。只要有一个 Outlook 不认识的列名，所有文件夹的扫描都会失败。"只看变化"的扫描用过滤条件创建表：`@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss'`（修改时间，UTC；已在真实 Outlook 上验证：过滤按 UTC 精确、严格大于，与本机时区无关）。表报告的是四舍五入的整秒，而 Outlook 保存的更精确，所以时间可能差半秒：扫描从下限之前 `timeSlack`（2 秒）开始。Outlook 拒绝某个过滤条件时，`ListMeta` 返回 `source.ErrNoFilter`，引擎就完整扫描该文件夹。
- **条目数。** `Folder.Items.Count` 是文件夹里各种类型条目的数量（包括会议请求和报告），立即返回。
- **读取邮件。** 表会截断长值（正文，以及超过 255 个字符的任何字符串），所以正文、主题、收件人（以及附件名，仅当表显示有附件时）用 `GetItemFromID` 逐封读取。带编号的签名图片（`image001.png`）和隐藏附件（`PR_ATTACHMENT_HIDDEN`：邮件正文里显示的图片）不算附件。
- **保存附件。** `Source.Attachments` 打开邮件一次，列出它的附件（`FileName`、`Size`、`Type`；隐藏的和带编号的图片不列），对引擎想要的附件调用 `Attachment.SaveAsFile`，保存到引擎指定的暂存文件。作为项目附加的邮件（`olEmbeddeditem`）保存为 `.msg` 文件；链接（`olByReference`）没有数据，只做记录。附件的 `Size` 是 Outlook 报告的值，可能含额外开销（一个 26 字节的 `.zip` 报告为 7,987）：它用于大小限制，并记录在没有保存的附件上；保存了的附件记录的是文件的实际大小。
- **释放。** 每个 COM 对象都会释放；否则长时间运行会泄漏。

程序只读取 Outlook。会写入 Outlook 的辅助代码（创建邮件、移动、删除）只存在于针对真实 Outlook 的测试里，而且只碰临时存储（`AGENTS.md` 10.9）。

## 5. 同步

一次运行先取得锁（PostgreSQL 的 advisory lock，所以两个程序不能同时同步），连接 Outlook，检查 schema 所属的邮箱（第 8 节），然后对每个存储（先主邮箱，再 `.pst` 文件，让最近的邮件尽早能搜到）：

1. 读取数据库中该存储已有的内容（`known`，以 entry id 为键）和每个文件夹的状态（`scan_state`）；
2. 列出文件夹，逐个扫描：**完整**扫描，或**只看变化**（见下），结果放进 `current`，以 entry id 为键；
3. 生成计划（`internal/engine/plan.go`）：

| 情形 | 动作 |
|---|---|
| entry id 未存储 | **读取**（新邮件） |
| 大小变了 | 再次**读取** |
| 上次读取失败，并且使用了 `-retry-failed` | 再次**读取** |
| 只有修改时间或文件夹变了（阅读、标记、分类邮件都会这样） | **更新**廉价字段，不读取 |
| 已存储的 entry id 在 Outlook 中不存在，并且有一封新邮件的 Message-ID 和送达时间相同 | **移动**：已存储的行跟随该邮件（移动会产生新的 entry id，而且在真实 Outlook 里大小会多几百字节，所以大小不能作为依据；没有送达时间时才用大小） |
| 已存储的 entry id 在 Outlook 中不存在，也没有这样的邮件 | **已消失**：删除（第 7 节） |

   只有被完整扫描过的文件夹才能判断邮件"已消失"。
4. 先应用移动和更新，再按**最新的在前**分批读取新邮件（每批 `sync.batch_size` 封，或 8 MB 文本），最后删除已消失的；
5. 在安全时记住看到了哪里（扫描状态）；
6. 读取收件人从未读过的邮件的收件人：0.1.4 之前索引的邮件，以及读取时打不开邮件项的邮件。谁能看一封邮件取决于它们（`internal/engine/recipients.go`，[web.md](web.md) 第 5 节）；
7. 保存还没有保存附件的邮件的附件（第 6 节）。

### 只读变化的部分（水位线）

启用 `sync.incremental`（默认开启）后，文件夹按**只看变化**扫描：只取修改时间晚于该文件夹**水位线**减去 `sync.watermark_overlap_minutes`（30 分钟）再减 2 秒的项目。水位线是该文件夹里见过的最新修改时间，但不晚于扫描开始的时间；它保存在 schema 的 `scan_state` 表里，所以跟着索引走：数据库重建后会从头开始，而配置文件里的值做不到这一点。

只看变化的扫描看不到离开文件夹的邮件，也看不到修改时间很旧的被移动或迟到的邮件（移动不会改变修改时间；Outlook 在离线期间到达的邮件，下载时带的是它到达服务器的时间）。所以在以下情况下，文件夹会被**完整**扫描：

- 它没有状态（第一次运行、新文件夹），或状态里没有水位线；
- 使用了 `sync -full`、`-retry-failed` 或 `-allow-mass-delete`，或者 `sync.incremental` 关闭；
- 上次完整扫描早于 `sync.full_scan_hours`（24；0 表示每次运行都完整扫描）；
- 索引里该文件夹的邮件数与上次运行留下的不一样（有人改动了表）；
- `sync.check_folder_counts` 开启，并且 Outlook 的条目数与上次扫描时的条目数之差，不等于"只看变化"的扫描找到的新邮件数：删除、移出或移入、其他类型的项目、迟到的邮件都会让数量对不上，于是该文件夹重新完整扫描（这项检查的全部代价是每个文件夹一次 `Items.Count`）；
- 数据源不能过滤（`ErrNoFilter`）。

只有在运行看全了并且应用完了之后才会写入状态：使用 `-limit` 的运行、被中断的运行、有文件夹扫描失败的运行、以及有保护措施拦下了删除的运行，都让状态保持原样，因为越过某封没读到的邮件的水位线会让下一次运行看不到它。从 Outlook 中消失的文件夹会丢掉它的状态。一次运行做了什么，写在它的摘要（`folders: 1 scanned completely, 5 for changes only`）和日志里。

特性：

- **无需检查点即可续传。** 每一批都已提交；中断之后，下一次运行重新比较，继续处理缺少的部分。
- **读不了的邮件**会连同扫描得到的信息（主题、发件人、日期）和一段错误文字一起保存，不会被意外地再读一遍。在扫描和读取之间消失的邮件会被跳过。
- **局部运行**（`-limit`、`-folder`、`-store`）只看被要求的范围；`-folder` 同时限制已存储的一侧，所以过滤范围之外的文件夹绝不会被删除。`-limit` 按整次运行计数，不是每个存储各算一次，分别用于读取文本的邮件、读取收件人的邮件和保存附件的邮件；选中的文件夹仍会全部扫描。
- 超过 `sync.body_max_chars` 的正文会在字符边界处截断并做标记。
- **收件人。** 新邮件或有变化的邮件的收件人，和正文一起读取。每个收件人的 SMTP 地址来自收件人本身、它的属性 `PR_SMTP_ADDRESS` 或它的地址条目（`AGENTS.md` 10.17）；发件人和所有收件人（小写）成为 `people`。收件人没读到的邮件保持待处理。一封邮件被再次读取，而这次读不到它的收件人时，会保留已知的收件人，加上它现在的发件人，并回到这个阶段里（`recipients_done_at` 被清除），由这个阶段用 Outlook 说的内容替换名单：读取失败绝不会让任何人失去一封邮件。这个阶段连续 10 次失败，就结束本次运行中的这个阶段；`serve` 在进程存活期间记住哪些邮件失败了，并在接下来的 3 次运行里把它们排除在外（`engine.RetryMemory`），这样队伍最前面那几封永远失败的邮件就不会让更旧的邮件一直等下去。
- `-dry-run` 只扫描和比较，不改动任何东西，也不记录运行。
- 在一个按"只看变化"扫描的文件夹里，两次运行之间发生的一次移动加一次标记变化，如果在数量上互相抵消（同一时刻一封移出、一封移入），仍可能被漏掉；每隔 `sync.full_scan_hours` 的完整扫描会发现它们。

## 6. 附件

设置了 `attachments.dir` 后，每封邮件的附件都会保存，在同一次运行里排在该邮件文本之后（附件保存之前邮件就已经能搜到），最新的在前。

- **保存什么。** Outlook 列出的每个附件，除了：带编号的签名图片和隐藏附件（根本不列出）；链接（`link`：邮件里没有数据）；`attachments.skip_types` 里的文件类型（`skipped_type`；默认是程序和脚本：`exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`，没人该从这个文件夹里不小心运行它们，杀毒软件也会在这里删除它们；`[]` 表示全部保存）；大于 `attachments.max_size_mb` 的文件（`skipped_size`；0 表示不限）。没有保存的附件会连同名字和状态一起记录。Outlook 保存不了的附件记为 `error`；`sync -retry-failed` 会再试一次。
- **放哪里。** `<attachments.dir>\<MD5 的前两个字符>\<md5>.<类型>`：内容的 MD5（用来识别，不是安全措施）加类型（文件名的扩展名，小写；没有可用扩展名时为 `bin`，作为项目附加的邮件为 `msg`）。相同内容、不同类型是不同的文件。无论多少封邮件带有同一个文件，只保留一份；`message_attachment` 用 `uid` 把每封邮件链接到它，并保留邮件给它起的名字。
- **怎么写入。** Outlook 保存到 `<attachments.dir>\.tmp\<随机名>.part`；从这个文件计算 MD5；然后把它移到位（在同一个卷上，所以是原子的），除非那里已经有同名同大小的文件，那样就删掉暂存文件。被杀掉的运行会留下暂存文件，`maillens gc` 在一天后清理。同名但大小不同的文件是损坏的副本，会被替换。
- **何时算完成。** 一封邮件的记录和 `attachments_done_at` 在一个事务里写入。有附件而该列为 NULL 的邮件是"待处理"。被再次读取（`Upsert`）的邮件，只有在附件可能变了时才重新变为待处理：附件名列表不同，或大小变化超过 8 KB（阅读或标记邮件只让大小变化几百字节）。被中断的运行让其余的保持待处理；下一次运行接着做。其间消失的邮件保持原样，直到下一次扫描处理它。
- **分片。** `serve` 的一次运行最多花 `attachments.slice_minutes`（10）分钟保存附件：到时就停下，剩下的保持待处理，下一次运行在 15 秒后（而不是 `sync.interval_minutes` 后）开始，先去找新邮件。这样，对一个已经建满的索引（真实索引里有 13,752 封带附件的邮件）的第一次运行，不会让新邮件等上几个小时。`maillens sync` 不受限制。
- **磁盘空间。** 磁盘剩余空间低于 `attachments.min_free_mb` 时，保存会出错停止（每 20 封检查一次）。`maillens check` 会显示文件夹、剩余空间和被跳过的类型数。
- **数据库里存的是 uid，不是路径。** 每台提供搜索页的机器设置自己的 `attachments.dir`（本机文件夹，或保存附件那台机器的共享）。
- **清理（`maillens gc`）。** 没有任何 `message_attachment` 行引用、并且早于 `attachments.gc_min_age_hours`（24）的 `attachment` 行是孤儿；它的文件会被删除，先处理行（行只有在没人引用时才会删除，所以被邮件引用的文件绝不会被删）。邮件从索引中删除后会出现孤儿。`serve` 每隔 `attachments.gc_interval_hours`（24；0 表示交给命令）在一次同步之后运行清理。清理会取得同步的锁。一次要删除超过 100 个文件并且超过全部文件 25 % 时会被拒绝（`maillens gc -allow-mass-delete`）：那说明有邮件被误从索引里弄丢了。`-dry-run` 只计数。

## 7. 删除与保护措施

启用 `sync.mirror_deletions`（默认开启）后，在 Outlook 中消失的邮件会从索引中删除，使索引与邮箱一致。这是同步里最危险的部分：如果某个存储不在了（被卸载的 `.pst`、Outlook 还在加载、某个文件夹读取失败），"扫描里没有"看起来与"已删除"一模一样。三项保护：

1. **扫描不完整。** 如果文件夹列表不完整，或任何文件夹扫描失败，本次运行不会从该存储删除任何东西。运行结果会说明并记录这一点。
2. **大批量删除。** 一次运行如果要删除超过 `sync.mass_delete_min` 封**并且**超过该存储 `sync.mass_delete_percent` 的邮件，会被拒绝（`maillens sync -allow-mass-delete` 可强制执行，并完整扫描每个文件夹）。默认值是 1000 封和 10 %。
3. **顺序。** 删除放在最后，在所有新邮件都已存储之后，所以被中断的运行不会丢失任何东西。

Outlook 打不开的存储根本不会被扫描，所以它的邮件不会被判断。被保护措施拦下的邮件，下一次运行会重新检查，因为那次运行不会移动水位线。关闭 `mirror_deletions` 后，永远不会删除任何东西，索引就成了存档。删除邮件不会删除它的附件文件（第 6 节）。

## 8. 一个 schema，一个邮箱

一个 schema 只属于一个邮箱，这样两个人（或两个账户）的邮件绝不会在搜索页上混在一起，一方的同步也绝不会删掉另一方的邮件。第一次同步把 schema 绑定到它所读取的 Outlook 的主邮箱（store key `mailbox:<名字>`，保存在 `mailbox` 表里）。绑定功能出现之前的 schema，属于它里面邮件所属的那个邮箱。之后每次运行在读取任何东西之前先检查：如果这个 Outlook 的主邮箱是另一个，运行会带着一条同时说出两者的错误停止，并建议一个 schema 名（`mb_<名字>`，例如 `mb_jane_doe_example_com`）；`maillens check` 说的是同样的话，`maillens status` 显示邮箱。这项检查不受 `-store` 影响：配置文件里的数据文件属于该配置文件所在的邮箱。要索引另一个邮箱，在另一份配置里使用另一个 schema（`postgres.schema`）；各 schema 可以放在同一个数据库里。

`outlook.stores` 里没有主邮箱时，就没有可绑定的邮箱：这时没有任何东西阻止另一个邮箱使用这个 schema，`check` 会给出警告。Outlook 里邮箱的显示名变了，store key 也会跟着变：旧 key 的邮件看起来像是消失了（大批量删除保护会拒绝），检查也会拒绝新名字；请改表里的 store key，或者使用新的 schema。

## 9. `serve` 的后台同步

`maillens serve` 打开页面，并且在 `sync.background`（默认开启）开启、没有 `-no-sync` 时，启动一个线程，在上一次运行结束后每隔 `sync.interval_minutes` 同步一次。`run` 是 `serve` 的旧名字。先打开端口，所以端口被占用时会立即报告。

- **Outlook 没在运行**（或运行在另一个权限级别）是正常状态：线程只记录一次（文字变了才再记录），页面显示"waiting for Outlook"，两分钟后再试。schema 属于另一个邮箱时也一样（"blocked"）。
- **连接。** `outlook.start_if_needed` 开启而且 Outlook 没在运行时，maillens 会启动它（没有窗口），并在 `serve` 运行期间一直保持连接，这样每个周期只花一次扫描的时间，而不是启动 Outlook 的时间。Outlook 随 `serve` 结束（Ctrl+C，关闭窗口）。人启动的 Outlook 只在运行期间连接。失败的运行会丢弃保持着的连接；下一次运行重新连接。被杀掉的 `serve` 会让无窗口的 Outlook 留下几分钟（测试中是 8 分钟），直到 Windows 发现它的客户端没了；带 `MAILLENS_TEST_OUTLOOK_QUIT=1` 运行 `go test`（`TestOutlookQuitHeadless`）可以让它退出。
- 附件文件夹的**清理**在成功的同步之后每隔 `attachments.gc_interval_hours` 运行一次。
- 0.1.4 之前索引的邮件的**收件人**也按 `attachments.slice_minutes` 的时间片读取，在附件之前；还有剩余时，下一次运行在 15 秒后开始。在读完之前，邮箱主人之外的人看到的邮件比最终的少。失败过的邮件会等接下来的 3 次运行，这样几封永远失败的邮件就不会让每一次运行都停下来。
- **页面**显示状态（`syncing`、带上次运行时间的 `idle`、带原因的 `waiting for Outlook`、`not syncing here`）、附件文件数和还没处理完的邮件数，以及收件人尚未读取的邮件数（只给邮箱主人看）。
- `serve -no-sync`（或 `sync.background: false`）只提供页面，不需要 Outlook：用于只搜索的机器。`maillens sync` 运行一次，可以在 `serve` 同步时运行：它们取同一把锁，后到的会说明这一点。

## 10. 搜索

查询由 PostgreSQL 的 `websearch_to_tsquery('english', ...)` 解析：多个词按 AND 组合，支持 `"短语"`、`a OR b`、`-排除词`。`english` 配置会做词干化（attached、attaching、attach），并且**丢弃停用词**：只由 "the"、"after" 这类词组成的查询什么也找不到，网页会提示。

三种形态（`internal/store/pg/search.go`）：

- **按相关度（有查询时的默认）。** 对最新的 `search.max_candidates` 个匹配（默认 5000）用 `ts_rank_cd` 排序，因为排序需要每个候选项完整的 `tsvector`。结果被截断时，网页和 `maillens search` 会说明。
- **最新的在前。** 直接用日期索引分页，不受限制。
- **无查询。** 符合过滤条件的最新邮件。

每一次查询、计数和文件夹列表都限制在提问者的**范围**之内（第 12 节和 [web.md](web.md) 第 4 节）：邮箱主人是全部邮件；其他人是 `people` 里有他们地址的邮件（`people && $n::text[]`，用 GIN 索引）；没有邮箱地址的人什么也没有，也不会去查数据库。只有是地址的文本（`model.ValidAddress`：一个 `@`、两边都有内容，不含空格、控制字符、逗号、分号、尖括号、引号或反斜杠）才会放进数组，没有这样的地址的范围是 `FALSE`。相关度排序的候选项是在范围之内取的，所以一个人看不到的东西绝不会影响显示给他的内容。整个索引的状态（`Status`）同样带着范围，并拒绝全部邮件之外的任何范围（`store.ErrOwnerOnly`），所以"它只给邮箱主人"这条规则不只靠页面。

过滤：发件人（姓名或地址的一部分，不区分大小写）、收到日期的起止（包含结束那天）、文件夹（该文件夹及其下的所有文件夹）、仅含附件（有附件的邮件）。摘要来自 `ts_headline`；匹配处被包在控制字符里，网页在转义其余所有内容之后把它们换成 `<mark>`。

## 11. 网页

`internal/web` 提供页面（`/` 搜索页、`/login`、`/help` 使用手册）、`/static/*`、只读的 JSON 接口和附件下载：`/api/search`、`/api/message/{id}`（带 `attachment_files`：位置、名字、大小、状态，以及这台机器的附件文件夹里有的文件的 `url`）、`/api/status`（对邮箱主人带附件、邮箱、尚未读取的收件人和后台同步的状态，对其他人只说明他们能看到多少封邮件；同步状态是实时的，其余按范围分别缓存 30 秒）、`/api/folders`（按范围分别缓存 5 分钟）和 `/attachment/{id}/{position}`；有登录时还有 `/lang`（语言）和 `/auth/*`（登录、退出、Windows 登录）。这一切都在 `web.base_path` 之下。除登录页、静态文件和语言切换之外，每个处理函数都被 `guarded` 包着：有 `auth.enabled` 时，它把已登录的人（`access.Principal`，带着他的范围）放进请求，并拒绝其他所有人（页面重定向到登录页，接口回答 401）；没有时，这个人就是邮箱主人，并且只应答回环名称。处理函数自己绝不构造读取的范围，没有人的请求会被拒绝（默认拒绝）。先打开端口再公布地址，并且先于第一次同步，这样端口被占用时会立即报告。页面没有内联脚本和样式（Content-Security-Policy 禁止：给脚本用的文字放在 `<script type="application/json">` 块里），除服务器已转义的摘要之外，所有内容都用 `textContent` 构建。页头显示标志（同一幅图画的两个 `<img>` 元素，`/static/logo.svg` 和 `/static/logo-dark.svg`，样式表显示适合当前主题的那一个），标签页图标是 `/static/favicon.svg`：它们是普通图形，是同源的图像，颜色写在属性里（图像里的样式表会被策略拦截），所以策略允许（见 [logo.md](logo.md)）。同一个图标还作为 Windows 资源链接进了 `maillens.exe`（`cmd/maillens/icon_windows_amd64.syso`，由 `scripts/genicon` 写出）。

附件永远只以下载方式发送：`Content-Type: application/octet-stream`，`Content-Disposition: attachment`，文件名已处理成适合放进响应头（去掉控制字符，替换路径字符；其他文字的名字按 RFC 2231 编码），`nosniff`，`no-store`。文件通过数据库里的 uid 找到，uid 只接受 `<32 位十六进制>.<类型>` 的形式，所以无法用请求构造出路径。附件没有保存、或它的文件不在这台机器的文件夹里时，请求返回 404（并说明原因）；对这个人不该看到的邮件，回答与不存在的邮件完全一样。支持 Range。

"在 Outlook 中打开"是一个 `outlook:<entry id>` 链接，由 Windows 交给 Outlook；只发给邮箱主人。这是尽力而为：邮件需要在默认存储中，并且还要有这个 entry id（被移动过的邮件在下次同步之前有的是新 id）。

## 12. 安全与隐私

- 邮件文本绝不离开本机。没有登录时，除数据库连接外没有其他网络调用，更没有访问互联网。有登录时，登录会与 Dash 应用（人输入的账号和口令，没有任何邮件内容）、Windows 单点登录服务（查询某个令牌的结果）、Redis（会话）以及账号所在的 PostgreSQL 数据库（只读；从不读它的口令列）通信。
- 没有 `auth.enabled` 时，`web.listen` 必须是回环地址（启动时校验），并且只有 `Host` 头是回环名称的请求才会被应答（别的网站把自己的域名解析到 127.0.0.1 的网页会被拒绝）。有 `auth.enabled` 时，页面可以在终结 TLS 的反向代理后面监听任意地址：每个页面和调用都需要会话，`web.allowed_hosts` 限制名称，会话是放在 `HttpOnly`、`SameSite=Lax` 的 Cookie（HTTPS 下带 `Secure`）里的随机 32 字节标识，登录失败按地址和按账号限制次数，登录相关的路由需要 `X-Requested-With` 头并拒绝跨站的请求（不是带主机的 http(s) 地址的 `Origin`，例如 `null`，也包括在内）。登录之后要去的地址，按文字写法和按浏览器的理解都要检查（`%2e%2e`），Host 头按严格的方式解读（`auth.HostOf`），向 Dash API 和单点登录服务发请求时不跟随重定向（口令会跟着去），单点登录服务发来的内容只当作数据读成最多 10,000 个值。再次登录会结束浏览器原来持有的会话。两种情况下页面都只读（登录相关的路由是仅有的 POST），不设置 CORS 头，并发送 `Cache-Control: no-store`、`nosniff`、严格的 Content-Security-Policy、`Referrer-Policy: no-referrer` 和 `X-Frame-Options: DENY`。
- **谁能看哪些邮件只在一个地方决定**（`access.Resolver`，每个请求一次，依据账号在表里最新的一行；表的内容会被记住 60 秒），并且**由存储的每一个读取在 SQL 里应用**。结果是默认拒绝：没有人、没有地址、账号未启用、账号表读不出来，都意味着看不到邮件。范围之外的邮件得到的回答，与不存在的邮件完全一样。密送名单、"在 Outlook 中打开"、索引的状态和总数只给邮箱主人。账号表里不是地址的内容（占位符）视为没有地址。见 [web.md](web.md) 第 4 节。
- 浏览器里显示的错误只说明出了问题；细节写进日志。
- 日志里绝不包含主题、正文、地址、附件名或搜索的内容；只有数量、文件夹路径、错误文字、提问者的工号和邮件的 id。`maillens check` 只输出数量和耗时。
- 连接错误会去掉密码。密码可以放在环境变量 `MAILLENS_PG_PASSWORD` 里，而不是文件里。
- 数据库里是全部邮件的明文，附件文件夹里是全部附件文件的明文：要像保护邮箱一样保护两者（磁盘加密、访问权限；这个文件夹应该只有你能读，不要让能读你其他文件夹的组也能读）。附件是随邮件来的文件：带宏的工作簿也是，这里没有任何东西会打开它；页面把它作为下载发出。如果你的备份脚本覆盖了这些文件夹，请决定它们是否应该被备份。
- 程序和脚本默认不保存（`attachments.skip_types`），这样文件夹里不会躺着能运行的东西，杀毒软件也不会从里面删除文件。

## 13. 性能

在一台笔记本电脑上测得，Outlook 16.0，PostgreSQL 18.7。

2026-12-01（版本 0.1.1，本机 PostgreSQL 16.4）：缓存模式邮箱 2,252 封，网络共享上 45 GB 的 `.pst` 文件 46,520 封。

| 项目 | 实测 |
|---|---|
| 全部内容的完整同步 | 20 分钟 |
| 几乎没有新内容时的运行（每个文件夹都完整扫描） | 5 分钟 |
| 批量扫描 | 每项 6 到 10 毫秒，缓存和网络共享差不多 |
| 读取邮件 | 缓存中约每秒 100 封，网络共享每秒 55 到 90 封 |
| 同步时的内存 | maillens 约 100 MB，Outlook 220 到 240 MB，两者都平稳 |
| 48,772 封邮件的数据库 | 269 MB |

2026-12-02（版本 0.1.2，PostgreSQL 18.7，数据在网络共享上；`.pst` 没法用：被别的进程占着）：

| 项目 | 实测 |
|---|---|
| 0.1.2 对已存储邮箱的第一次运行（5 个文件夹完整扫描，4 封新邮件，2 封移动，14 封删除） | 23 秒 |
| 同一个邮箱只看变化的扫描（5 个文件夹，没有变化） | 不到 1 秒 |
| `serve` 保持着与 Outlook 的连接时的一个周期，有 1 封新邮件 | 0.4 秒 |
| 整个邮箱（2,256 封）连同 216 封邮件的附件：242 个新文件，105 个已存在，638 MB | 47 秒 |
| 最新的 400 封邮件，其中 62 封有附件：63 个新文件，34 个已存在，195 MB | 附件部分 6 秒 |
| 搜索 | 按最新排序和短语 10 到 35 毫秒；数据在共享上时，常用词按相关度 1 到 3 秒（见 README） |

COM 一次只回答一个调用。完整扫描是没有水位线的版本每次运行都要付的代价：有大的 `.pst` 文件时是几分钟，期间 Outlook 一直忙于应答。只看变化的扫描、每个文件夹的条目数和保持着的连接，让什么都没发现的一次运行只花大约一秒。条目数变了的文件夹，以及每隔 `sync.full_scan_hours`，仍会完整扫描。未测量：大 `.pst` 的只看变化扫描，以及对 `.pst` 附件的第一次运行（测试时文件被别的进程占着；逻辑由使用临时 `.pst` 的测试覆盖）。

## 14. 限制

- 只支持经典版 Outlook（"新版 Outlook"没有 COM）。Outlook 必须在运行（或设置 `start_if_needed`）。
- 只支持主邮箱和已挂载的 `.pst` 文件。没有挂载到配置文件的 `.pst` 读不了；请在 Outlook 里挂载（文件 > 打开和导出 > 打开 Outlook 数据文件）。别的 Outlook 正打开着的共享上的 `.pst`，第二个 Outlook 打不开：这个存储会（带警告）被跳过，直到另一个放手。
- 在缓存 Exchange 模式下，Outlook 只提供已下载的邮件。早于脱机保留范围的邮件，或已移到联机存档的邮件，不会被索引。
- 英文全文检索。其他语言会保存和显示，但不做词干化，中日文也不会切分成词：句子里的中文或日文词语通常搜不到。
- 不索引附件内容（只有文件名）；会议请求和其他非邮件项目不索引。作为项目附加的邮件，其中的附件在它的 `.msg` 文件里，不会单独保存。
- 隐藏附件（邮件正文里显示的图片）不保存也不列出。什么算隐藏由 Outlook 决定；maillens 在测试里没法造出一个（Outlook 保存时会重新计算这个标志），所以这条规则是读代码核对的，没有用专门做的邮件验证。
- 一个 schema 只放一个邮箱（第 8 节）。
- 在有登录的页面上，一个人只按 SMTP 地址与邮件对应：Outlook 从未解析成 SMTP 地址的收件人无法匹配，通讯组列表的成员不会被展开（只有列表自己的地址会匹配）。在 0.1.4 之前索引的邮件的收件人读完之前（第 5 节），邮箱主人之外的人看到的比最终的少；打不开邮件项的邮件，只有它的发件人和邮箱主人看得到。一个人的文件夹列表会显示含有他能看到的邮件的文件夹的名字。
- 有登录时，页面依赖账号表：读不出来时没有人（连邮箱主人也不行）能进来。读取真实 Exchange 邮箱里收件人的地址，以及这个阶段在大邮箱上要花多久，都没有验证过（[web.md](web.md) 第 9 节）。
- HTML 邮件按 Outlook 为它生成的纯文本建索引。
- 第一次运行，以及 Outlook 缓存大量变化之后的运行，可能要花几个小时；对一个已经建满的索引第一次保存附件的运行也一样。
