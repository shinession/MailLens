# English

**Updated:** 2026-12-21 (maillens version 0.3.5). This describes the current code of `internal/source/outlook`, `internal/engine`, `internal/hook`, `internal/mailer`, `internal/attach`, `internal/mailhtml`, `internal/store/pg`, `internal/web`, `internal/auth`, `internal/access`, `internal/accounts`, `internal/dashapi` and `cmd/maillens`. The sign-in and the access rules are described in more detail in [web.md](web.md).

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
                    cmd/maillens: check, migrate, sync, serve (run), gc, dedupe, fixsenders, hook, search, status
```

- `internal/source` defines `Source` (stores, folders, bulk scan, item count, read one item, read the recipients of one item, save the attachments of one item, read the layout of one item: its HTML, its recipients with names and the pictures of its text). `internal/source/outlook` implements it with COM; `internal/source/outlook/convert.go` holds what needs no COM and is unit tested.
- `internal/store` defines `Writer` (what a sync needs), `Reader` (what the page needs; every read takes the `model.Scope` of the person who asks) and `AttachmentIndex` (what the clean up needs). `internal/store/pg` implements all three.
- `internal/engine` is the synchronisation. It only knows the interfaces, so it is tested with a fake source and a fake database.
- `internal/attach` is the attachment folder: where a file goes, how it is named, how unreferenced files are removed.
- `internal/mailhtml` turns the HTML of a mail into a document that can be shown on its own: the pictures of the mail are put in, everything that could run or load something is taken out. It is hygiene; the wall around the mail is the policy of the document and the sandbox of its frame (section 12).
- `internal/web` is the HTTP server, the pages (`html/template` files in `internal/web/templates`) and the files in `internal/web/static` (no build step, no external files).
- `internal/auth` is the sign-in: the sessions (Redis or memory), the login with an account and password or by Windows single sign-on, the limits of failed sign-ins, and the guards that put the signed-in person into the request. `internal/access` decides who may see which mail (a `model.Scope` for every request) from the table of accounts that `internal/accounts` reads. `internal/dashapi` and `internal/pyobj` talk to the Dash application (passwords, accounts) and the Windows sign-on service. `internal/i18n` holds the English and Chinese texts of the pages.
- `cmd/maillens` holds the commands, and the background thread of `serve` (`background.go`).
- `internal/hook` is the notice of unread mail (section 9) and `internal/mailer` sends one plain text mail through an SMTP server (standard library only). Two small interfaces serve them: `source.Watcher` (what the notice needs from Outlook: the Inbox of the primary mailbox, whether one item is unread right now, the address of the account; read only; `outlook.Source` implements it next to `Source`) and `store.Notices` (what it needs from the database: the unread mail that is due, the record of what was decided, the count of the notices of the last hour, the lock; `internal/store/pg` implements it).
- `internal/config`, `internal/logx`, `internal/model`, `internal/version` are small support packages.

## 3. Data model

One schema (default `maillens`, setting `postgres.schema`) holds one mailbox and its data files:

| Table | Purpose |
|---|---|
| `schema_version` | the applied migrations |
| `message` | one row per Outlook item: where it is (`store_key`, `entry_id`, `folder_path`), who and when, the text (`body`), the attachment names, the generated `search` column, `attachments_done_at` (NULL until the attachments of the message were looked at), the addresses of the people the message is about (`people`, `bcc_addrs`, `bcc_names`), `recipients_done_at` (NULL until the recipients were read), `unread` (the read state in Outlook), `body_html` (the HTML of the mail, empty for a plain text mail), `recipients` (who it went to, as JSON with names and addresses, to show them) and `content_done_at` (NULL until the layout was read) |
| `attachment` | one row per file in the attachment folder: `uid` (`<md5>.<type>`, also the file name), `md5`, `type`, `size_bytes`, `added_at` |
| `message_attachment` | the attachments of a message: `message_id`, `position` (in Outlook's list), `file_name`, `size_bytes`, `uid` (NULL when the data was not saved) and `state` |
| `message_inline` | the pictures that the HTML of a message shows inside its text: `message_id`, `content_id` (the reference of the HTML, lower case), `position`, `file_name`, `size_bytes`, `uid` (NULL when the picture was not saved) and `state`; the files are in the attachment folder like every attachment |
| `scan_state` | per folder: the watermark, Outlook's item count, the number of messages the index held, the time of the last complete scan and the rule it followed (section 5) |
| `mailbox` | one row at most: the mailbox the schema belongs to (section 8) |
| `sync_run` | one row per sync run with its counts, shown on the page and by `maillens status` |
| `hook_notice` | what a hook decided about a message (section 9): `hook`, `message_id`, `outcome` (`sent`, `read`, `gone`, `skipped`, `failed`), `batch` (the number of the notice that carried the message, NULL unless it was sent), `decided_at`; the row goes with the message (`ON DELETE CASCADE`) |

`message` is unique on (`store_key`, `entry_id`). `store_key` is `mailbox:<mailbox name>` or `pst:<path of the .pst file>` in lower case. `folder_path` is Outlook's folder path without the leading `\\`, so it is unique across stores. Deleting a message deletes its `message_attachment` and `message_inline` rows (`ON DELETE CASCADE`), not the files: an `attachment` row stays until `maillens gc` finds that neither table refers to it.

The `search` column is a stored generated `tsvector` of the `english` configuration with weights: subject A, sender B, recipients and attachment names C, body D. Only the first 400,000 characters of a body are indexed because a `tsvector` is limited to 1 MB; the whole body is stored. Angle brackets are turned into spaces before the text is indexed (and before the snippet is built): the parser of PostgreSQL reads `<ABC123>` as an HTML tag and drops it, together with the part number, lot number or error code that mail often puts between brackets. Indexes: GIN on `search`, B-tree on `received_at`, on `folder_path`, and on `internet_message_id`; a GIN index on `people`; a partial index on the unread messages; partial indexes on the messages whose attachments, recipients or layout are pending.

The tables are created by `maillens migrate` (also run by `sync`, `serve` and `gc`). Migrations are numbered and applied once, under a lock. Migration 2 (version 0.1.2) only adds: a column, four tables and indexes, and changes nothing that version 0.1.1 made. Version 0.1.1 still reads a migrated schema (checked with `status`, `search` and `migrate`) and its writes touch no new column, so a machine that has not been updated yet can share the database for a while. The messages that were stored by 0.1.1 and have attachments are pending: their attachments are saved by the first run that has `attachments.dir`.

Migration 3 (version 0.1.4) also only adds: the columns `people` (the lower case SMTP addresses of the sender and of everybody in To, Cc and Bcc, each once: the only thing a person is matched against, never a display name), `bcc_addrs`, `bcc_names` and `recipients_done_at`, and the two indexes. It sets `people` of every stored message to its sender (when the sender is an address: one `@`, no space, comma or semicolon), so the mail a person sent is theirs at once; the recipients follow from the pass of the sync (section 5). The migration runs in one transaction and holds the table while it adds the columns, fills `people` and builds the two indexes: seconds for tens of thousands of messages, so run `maillens migrate` when nobody is searching.

Migration 4 (version 0.1.5) also only adds: the columns `unread`, `body_html`, `recipients` and `content_done_at`, the table `message_inline`, and an index for the unread messages and one for the messages whose layout is pending. Every stored message starts as read and with its layout pending, and the last statement makes the next run scan every folder completely (the watermarks and the time of the last complete scan are cleared), so that the mail that is unread now is found and its read state stored. Version 0.1.4 is expected to keep working on a schema that was migrated by 0.1.5 (it applies no migration, and what it writes leaves the new columns at their defaults, so a message it writes has no layout yet); this was not tried, so update the machines together.

Migration 5 (version 0.2.1) also only adds: the sequence `hook_notice_batch_seq`, the table `hook_notice` and a partial index on its sent notices. It changes no message and makes no scan again; the table is empty until the notice of unread mail is switched on and tells about a mail. Version 0.2.0 does not use it and applies no migration, so it should keep working on a migrated schema; this was not tried.

Migration 7 (version 0.3.4) adds the column `scan_state.item_rule`: the number of the rule about the items of a folder that its last complete scan followed (`engine.ItemRule`; 0 is mail only, the rule of the versions before). When it is not the number of the running program the folder is scanned completely. So the first run of 0.3.4 finds the items that were left out before, and only the first run. A version before 0.3.4 works on a migrated schema; what it saves has the number 0, so that the next run of the new version makes its complete scan whoever was there in between (a client that is updated a few minutes after its page).

## 4. Reading Outlook

Outlook's object model is single threaded, so `outlook.Source` runs every COM call on one goroutine locked to one operating system thread (COM apartment); the methods hand their work to it.

- **Connection.** `GetActiveObject("Outlook.Application")` connects to the running Outlook; with `outlook.start_if_needed` it creates one when none runs. Both fail unless the program runs at the same privilege level as Outlook; the error wraps `outlook.ErrUnavailable` and says so. An Outlook that a program started has no window and is not reachable with `GetActiveObject` (it is not registered), but `CreateObject` attaches to it; `Source.StartedByUs()` tells that Outlook was reached by creating it. Such an Outlook ends with its last client.
- **Stores.** `Session.Stores`, kept when `ExchangeStoreType` is 0 (primary mailbox) or 3 with a `.pst` file path. Shared mailboxes, the online archive, public folders and IMAP caches are left out. A store that Outlook cannot open (a `.pst` on a share that another Outlook has open) is skipped with a warning; nothing is deleted from a store that was not scanned.
- **Folders.** The folder tree of each store, mail folders only (`DefaultItemType` = mail). Left out, with everything below them: Deleted Items, Junk E-mail, Drafts, Outbox, Sync Issues and its subfolders, and RSS Feeds, all found by their default folder constant and therefore in any language; hidden folders (`PR_ATTR_HIDDEN`); the names listed in `convert.go`; and the folders of `outlook.exclude_folders`. A folder that cannot be read makes the list *incomplete* (`source.ErrPartial`), which disables deletions.
- **Bulk scan.** `Folder.GetTable` with the columns of `tableColumns` returns subject, sender, times, size, Message-ID, flags and so on for every item without opening it. Every kind of item of the folder is kept (0.3.4, [adr/0001](adr/0001-which-items-and-folders-are-read.md); until 0.3.3 only the message class `IPM.Note*` was). An item that is no mail and has no time of delivery (a document) gets the time at which it was made in the folder. Times come in UTC. One column name that Outlook does not know fails the scan of every folder. For a scan for changes the table is created with the filter `@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss'` (the modification time, in UTC; checked against a real Outlook: the filter is exact in UTC, strictly after, and does not depend on the time zone of the machine). The table reports whole seconds, rounded, while Outlook keeps more, so a time can be half a second off: a scan starts `timeSlack` (2 s) before its limit. A filter that Outlook refuses makes `ListMeta` return `source.ErrNoFilter`, and the engine scans the folder completely.
- **The sender of the account's own mail.** The bulk scan has no SMTP address for the sender of most of the mail that the account sent itself (the copies in Sent Items): `PR_SENDER_SMTP_ADDRESS` is empty and the plain sender address is an Exchange distinguished name (`/o=.../cn=Recipients/cn=...`), which is useless for searching and for matching a person. Measured against a real Outlook, counts only: in Sent Items 126 of 138 items (all of the address type EX), and none of the 2,089 items of the other folders. `Source.identity` reads the account once (`Session.CurrentUser.AddressEntry`: its `Address` is that Exchange address, and the Exchange user behind it has the `PrimarySmtpAddress`; an answer that is incomplete is asked for again at the next scan), and `MetaFromRowAs` gives an item the SMTP address of the account when the Exchange address of its sender is the account's own (compared without regard to case). Nothing else is guessed: an address that the item has itself wins, and the Exchange address of anybody else gives none. An account without an Exchange user (IMAP, POP) has no such items. `Source.Identity` and the row `own address` of `maillens check` show whether it is known.
- **Items that are no mail** (`items.go`). Outlook gives every kind of item an object with other members. Measured against a real Outlook: a meeting item has `BodyFormat` 2 (HTML) and neither `HTMLBody` nor `To` nor `CC`; a report and a document have no `Recipients`. A member that an object does not have is read as "nothing there" (`isAbsent`: the COM errors "unknown name" and "member not found"), every other error is a failure as before. The names of To and Cc then come from `PR_DISPLAY_TO` and `PR_DISPLAY_CC`. An item without `HTMLBody` is shown as text. In a meeting the recipient types are organizer, required, optional and resource: a room is listed under Cc and not as Bcc. The text of a meeting item begins with its time, its pattern and its place, from `PR_START_DATE` and `PR_END_DATE` (the accessor gives these in UTC, while it gives the named properties `820D` and `820E` of the same times in local time) and the named properties `8208`, `8215` and `8232`. Some reports give their text as 8 bit text that was taken for UTF-16; `reportText` takes it apart again.
- **Item count.** `Folder.Items.Count` is the number of items of every kind in a folder and answers at once. Since 0.3.4 a scan reads as many rows.
- **The read state.** The table has the column `http://schemas.microsoft.com/mapi/proptag/0x0E070003` (`PR_MESSAGE_FLAGS`); bit 0 of it (`MSGFLAG_READ`) set means read, so `Meta.Unread` is true when it is clear. Measured against a real Outlook (the biggest folder of the cached mailbox, 1,793 rows): `PR_READ` (`0x0E69000B`) is accepted as a column and gives nothing for any row; the column `urn:schemas:httpmail:read` gives a number for every row, the same flags and not a Boolean; the name `UnRead` gives a Boolean; the flags were chosen, and they gave a number for every row of the mailbox (2,493 rows) and of the `.pst` (48,143 rows). A row without flags, or with a value of a kind that was not seen, counts as read: a mail is never called unread by a guess. The read state is the state of the owner of the mailbox. Not measured: a mail that is unread. None of those 50,636 rows was unread, by any of the four ways that were tried (the flags, `urn:schemas:httpmail:read`, `UnRead` and a filter on the read state), so the bit has been read from real rows but never seen clear.
- **Reading an item.** The table cuts long values (the body, and any string at 255 characters), so the body, the subject and the recipients (and the attachment names, only when the table said there are attachments) are read item by item with `GetItemFromID`. Numbered signature pictures (`image001.png`) and hidden attachments (`PR_ATTACHMENT_HIDDEN`: the pictures a mail shows inside its text) are not attachments.
- **Saving attachments.** `Source.Attachments` opens the item once, lists its attachments (`FileName`, `Size`, `Type`; hidden ones and numbered pictures left out) and, for those that the engine wants, calls `Attachment.SaveAsFile` into the staging file the engine names. A mail attached as an item (`olEmbeddeditem`) is saved as a `.msg` file; a link (`olByReference`) holds no data and is only recorded. The `Size` of an attachment is what Outlook reports and may include overhead (a 26 byte `.zip` reported 7,987): it is used for the size limit and recorded for attachments that were not saved; for a saved attachment the size of the file is recorded.
- **Reading the layout.** `Source.Display` opens the item once and gives its `BodyFormat` (1 plain text, 2 HTML, 3 rich text), its `HTMLBody` (not for a plain text item), its recipients with names and SMTP addresses (the same reading as the recipients pass), and the pictures that its HTML refers to: it lists the attachments with their `PR_ATTACH_CONTENT_ID` (`0x3712001F`), and answers each reference `cid:...` of the HTML (`mailhtml.CIDRefs`) with the attachment that has that content id. An attachment without a content id answers by its file name: the reference `image001.png@01D9...` is the attachment `image001.png`, as Outlook itself matches it (old mail and mail from other programs have attachments without an id; in a sample of 250 messages of the `.pst`, 575 different references were found: 409 by content id, 96 more by file name, and 70 found no picture). A name never takes a picture that has an id of its own. For every such attachment that the engine wants (`want`) `Attachment.SaveAsFile` writes the staging file. Links, mail attached as an item and OLE objects are never saved as pictures.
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
| entry id not stored, an item of a `.pst`, and the index holds the same mail completely from another store (section 7) | **leave it out**: it is counted, not read |
| size changed | **read** it again |
| failed to read last time, and `-retry-failed` | **read** it again |
| only the modification time, folder or read state changed (reading, flagging, categorising a mail do this) | **update** the cheap fields (the read state too), no read |
| the stored sender address is empty and the scan has one now (the account's own mail, section 4) | **fill it in** (`UpdateSenders`, besides whatever else the row needs): no read; a sender that is known is never replaced |
| stored entry id missing from Outlook, and a new item has the same Message-ID and time of delivery | **move**: the stored row follows the item (a move gives a new entry id and, in a real Outlook, a size that is a few hundred bytes larger, so the size cannot be part of the key; without a time of delivery the size is used) |
| stored entry id missing from Outlook, no such item | **gone**: delete (section 7) |

   Only a folder that was scanned completely can say that an item is gone.
4. applies moves and updates, then reads what is new **newest first** in batches (`sync.batch_size` messages, or 8 MB of text), then deletes what is gone;
5. remembers how far it saw (the scan states), when that is safe;
6. reads the recipients of the messages whose recipients were never read: the mail indexed before 0.1.4, and the mail whose item could not be opened when it was read. Who may see a message depends on them (`internal/engine/recipients.go`, [web.md](web.md) section 5);
7. saves the attachments of the messages that have none saved yet (section 6);
8. reads the layout of the messages whose layout was never read: the HTML of the mail, who it went to with names, and the pictures of its text, saved in the attachment folder (`internal/engine/content.go`, section 6). It needs `attachments.dir`: without it the pass does not run, and a mail is shown as text and its people by name only.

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

### The sender of the mail the account sent itself

A message whose sender has a name and no address is invisible to the matching of people: the page finds no photo for it, the search by address does not find it, and its sender is not one of the `people` of the message. `maillens fixsenders` and the sync repair it, each where it can.

- **The sync** (`plan.senders`, `DB.UpdateSenders`). For a stored item that the scan lists with a sender address while the index has none, the row gets the address (`WHERE sender_email = ''`, so a known sender is never replaced), the lower case address joins `people` (the rule of a failed read of the recipients: nobody leaves), and the search column, which is made from the sender, follows by itself. The item is not read. Only what a scan lists is seen: a folder that was scanned for changes lists the changed items and the ones near the watermark, so the others wait for the next complete scan (`sync.full_scan_hours`, or `-full`). A read that has no sender while the index has one keeps the one the index has (`fetchAll`), because the row would lose it and its `people` too. The result and the log say how many (`SendersFilled`).
- **`maillens fixsenders`** (`DB.FixSenders`) is for what the sync cannot reach: the messages of a data file that Outlook does not have open cannot be scanned again, and the Exchange address is not stored, so the account cannot be recognised by it. The owner's address comes from `auth.owner_email` or `-as`. The messages that it changes are the ones whose `sender_email` is empty and whose sender name (lower case, trimmed) is a name that the owner's address has in the index already; with `-all` every message without a sender address. Not all by default, because an empty sender address is not always the owner's (mail from long ago, a system message): the report counts both kinds, by store, and lists the most frequent other names. It runs in one transaction (repeatable read) with the lock of the sync held, reports without `-apply`, and refuses to commit when it changed another number of rows than it counted. The search column of every changed row is made again, which costs what it costs to index them (a few minutes for tens of thousands).
- **What it cannot do.** Tell whose a nameless or differently named message is. The address of an alias is not recognised either: only the primary SMTP address of the account is known.

## 6. Attachments

With `attachments.dir` set, the attachments of every message are saved, in the same run after the text of the message (a message is searchable before its attachments are saved), newest first.

- **What is saved.** Every attachment that Outlook lists, except: numbered signature pictures and hidden attachments (not listed at all); links (`link`: the mail holds no data); file types of `attachments.skip_types` (`skipped_type`; by default programs and scripts: `exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`, which nobody should run by accident from the folder and which antivirus programs delete there; `[]` saves everything); files larger than `attachments.max_size_mb` (`skipped_size`; 0 is no limit). What was not saved is recorded with its name and its state. An attachment that Outlook cannot save is recorded as `error`; `sync -retry-failed` tries it again.
- **Where it goes.** `<attachments.dir>\<first two characters of the MD5>\<md5>.<type>`: the MD5 of the content (recognition, not security) and the type, the extension of the file name in lower case (`bin` when it has none that is usable, `msg` for a mail attached as an item). The same content with another type is another file. However many mails carry a file, one copy is kept; `message_attachment` links every message to it by `uid`, and keeps the name the mail gives it.
- **How it is written.** Outlook saves into `<attachments.dir>\.tmp\<random>.part`; the MD5 is computed from that file; it is moved to its place (on the same volume, so atomically) unless a file of the same name and size is there already, in which case it is removed. A killed run leaves staged files, which `maillens gc` removes after a day. A file of the same name but another size is a damaged copy and is replaced.
- **When it is done.** The records of a message are written in one transaction together with `attachments_done_at`. A message is pending while that is NULL and it has attachments. A message that is read again (`Upsert`) is pending again only when its attachments can have changed: another list of names, or a size that moved by more than 8 KB (reading or flagging a mail changes the size by a few hundred bytes). An interrupted run leaves the rest pending; the next run carries on. A message that vanished meanwhile stays as it is until the next scan sorts it out.
- **Slices.** A run of `serve` spends at most `attachments.slice_minutes` (10) on attachments: then it stops, the rest stays pending, and the next run starts after 15 seconds (instead of `sync.interval_minutes`) with a look for new mail. So the first run over an index that is already full (13,752 messages with attachments in the real one) does not keep new mail waiting for hours. `maillens sync` has no limit.
- **Disk space.** Saving stops with an error when the free space of the disk is below `attachments.min_free_mb` (checked every 20 messages). `maillens check` shows the folder, its free space and the number of skipped types.
- **The database holds a uid, not a path.** Each machine that serves the page sets its own `attachments.dir` (a local folder, or the share of the machine that saves them).
- **Opening.** The page hands a file to the program of the person who asks, and the server never runs or converts one: every type can be downloaded (`application/octet-stream`, `attachment`); a PDF is shown by the browser when the page asks for it and the file starts like a PDF; and a file of the Excel, Word and PowerPoint types of `web.office_open` gets a link of ten minutes (one attachment, one person, a random token kept in memory) that Office fetches without a session, handed to Office through `ms-excel:`, `ms-word:` or `ms-powerpoint:` (web.md 6.2). The default types are the lists of the Dash application, which holds types that can contain macros.
- **Clean up (`maillens gc`).** An `attachment` row that no `message_attachment` row refers to, and that is older than `attachments.gc_min_age_hours` (24), is an orphan; its file is removed, after the row (the row is only removed when nothing refers to it, so a file that a message refers to is never removed). Orphans appear when messages are deleted from the index. `serve` runs the clean up after a sync every `attachments.gc_interval_hours` (24; 0 leaves it to the command). The clean up takes the lock of the sync. It refuses to remove more than 100 files and more than 25 % of all files at once (`maillens gc -allow-mass-delete`): that points to messages that vanished from the index by mistake. `-dry-run` only counts.

### The layout and the pictures of a mail (the content pass)

The page shows a mail the way Outlook shows it, so the index keeps its HTML and the pictures that are part of it (`internal/engine/content.go`). It is a pass of its own, after the attachments, newest first, in the same time slices (`attachments.slice_minutes`), with the same rules of a run that is interrupted, of a limit (`-limit`), of a message that vanished meanwhile and of messages that fail (10 in a row end the pass for this run; the failed ones wait for the next 3 runs in `serve`).

- **What is kept.** The HTML as Outlook gives it (`message.body_html`; empty for a plain text mail), who the mail went to with names and addresses (`message.recipients`: for display only, who may see the mail is still decided by `people`), and a row of `message_inline` for every reference of the HTML that an attachment answered. A mail whose HTML is longer than `sync.body_max_chars` characters keeps no HTML and no pictures and is shown as text.
- **Where the pictures go.** In the attachment folder, by the rules of section 6: staged, named by their MD5 and type, kept once however many mails carry them (a signature that a thousand mails carry is one file). The same limits apply as for attachments: `attachments.skip_types`, `attachments.max_size_mb`, the free space. A picture that is not saved is recorded with its state (`skipped_type`, `skipped_size`, `link`, `error`). `maillens gc` knows `message_inline`: a file that a layout shows is never removed.
- **When it is done.** `message.content_done_at` is set together with the HTML, the recipients and the pictures, in one transaction. A message is pending while it is NULL. A message that is read again (its size changed, which flagging a mail does too) keeps its layout, and is pending again only when the text of the mail changed. `sync -retry-failed` puts the messages with a picture that failed (`error`) back.
- **Measured (2026-12-03, real mailbox store of 2,222 messages, a scratch schema).** The first 150 messages: 94 had HTML, 32 referred to pictures by `cid:` and every one of them had at least one picture found (84 pictures, all saved), 150 had recipients to show and all of them had an address; the layout of 150 messages took 14 seconds including the pictures (64 new files, 20 MB).

## 7. Deletions and the safeguards

With `sync.mirror_deletions` (default on) a message that is gone from Outlook is removed from the index, so the index equals the mailbox. That is the dangerous part of a sync: if a store is missing (a detached `.pst`, Outlook still loading, a folder that failed), "gone from the scan" looks the same as "deleted". Three safeguards:

1. **Incomplete scan.** If the list of folders was incomplete or any folder scan failed, nothing is deleted from that store in this run. The run says so and records it.
2. **Mass deletion.** A run that would remove more than `sync.mass_delete_min` messages **and** more than `sync.mass_delete_percent` of the store is refused (`maillens sync -allow-mass-delete` applies it, scanning every folder completely). The defaults are 1000 messages and 10 %.
3. **Order.** Deletions come last, after everything new was stored, so an interrupted run loses nothing.

A store that Outlook cannot open is not scanned at all, so none of its messages is judged. A message that a run held back (safeguards) is looked at again by the next run, because that run does not move the watermarks. With `mirror_deletions` off, a sync never removes anything and the index becomes an archive. Deleting a message does not delete its attachment files (section 6).

### The same mail twice

A mail can be in the index more than once, as messages with their own entry ids: a mail that was backed up into a `.pst` (two stores), and a mail that its sender sent to a group that the sender belongs to (Sent Items, and the folder it was delivered to: one store). `internal/store/pg/duplicates.go` defines when messages are one mail, and the engine and `maillens dedupe` both use that definition.

- **The key.** The same Message-ID, the same subject (`left(subject, 255)`: the bulk scan cuts at 255 characters, and the index holds the whole subject) and the same text (`md5(body)` in the report, `body = $text` in the question of the sync). Neither the size (it differs between stores, as it does for an item that was moved: section 5, and between a sent and a delivered copy) nor the time of delivery is part of it: a delivered copy comes later than the sent one (0 to 81 seconds in the 10 pairs of a real mailbox), a copy in a data file has the time of the original. The text is what makes the Message-ID safe to trust: a sender that reuses a Message-ID for different mails does not get them merged. A message without a Message-ID or a time of delivery, and a message with a fetch error (its text is not known), has no key.
- **The message that keeps the mail** is the one in the mailbox; else the one that arrived first (`date_trunc('second', received_at)`: in Sent Items that is the copy that was sent, which has the Bcc list); else the one with the lowest id (indexed first). The mailbox is what Outlook has for certain, its unread state is the owner's, and "Open in Outlook" works for it whatever the data files do.
- **A message that keeps a mail must be complete.** A copy is removed, or left out, only when the message that keeps the mail has no fetch error and has had its recipients read (who may see a mail depends on them) and, when it is not in the mailbox, has had its layout and its attachments read too. A mailbox message may wait for those passes, because Outlook still has it; a `.pst` can be taken out of Outlook any day, and then nothing more can be read from it.
- **In the sync** (`Engine.dropDuplicates` with `Writer.HeldElsewhere`, and `Engine.dropTwins` with `Writer.HeldAsTwin`): after the plan is made, the new items of a `.pst` (not the stored ones, not the moved ones) are asked about in batches of 1000 by the strict key of 0.1.7 (Message-ID, time to the second, subject), and the ones whose mail another store holds completely are left out of the plan without being read, which also spares the hours that a large backup costs. Then `dropTwins` looks at every new item of the store, the mailbox's too, that has a Message-ID and a time. `HeldAsTwin` says, by Message-ID and subject only, which of them have a complete message in the index that comes before them in the order above (the mailbox, then the one that arrived first to the second, and a stored message before an item of the same rank, as it has the lower id); the plan says which have another new item with the same Message-ID and subject that arrived first. Only for those the text is read (`Source.Fetch`, cut at `BodyMaxChars` as it is stored) and compared: with the stored text in SQL, with the text of the other new item in Go. An item with the same text is left out; of several new items of one mail the first to arrive is indexed, whatever the order of the scan. When a question cannot be answered, or the text cannot be read, the items are indexed: a copy in the index is a nuisance, a mail that is missing is a loss. The decision is made again in every complete scan, so an item is indexed when the message it was left out for is gone (the plan is made before the deletions of the run, so that takes until the next complete scan of the folder). `sync.skip_duplicates` switches both off; then a removal by `maillens dedupe` is undone by the next complete scan of a folder that Outlook still has (the mailbox, a `.pst` that is open), because the removed rows look like new items.
- **`maillens dedupe`** (`DB.Duplicates`) reports, and with `-apply` removes, the copies in one transaction (repeatable read), with the lock of the sync held and behind the safeguard above (`sync.mass_delete_percent`, `sync.mass_delete_min`, `-allow-mass-delete`), and it checks that it removed what it counted. Before it removes, the people of the copies are added to the people of the message that stays (who may see a mail is the union: a Sent Items copy has the Bcc list, a delivered copy has not). The report counts: the copies (all but one message of each mail) by store, and how many of them are in the store of the message that keeps the mail (delivered twice); the copies that are held back because the message that keeps the mail is not complete; the mails that share the Message-ID of another mail, by another subject or text (near misses: a sender that reuses a Message-ID; one for every mail beyond the first of a Message-ID, in any store); and the messages without a Message-ID that look like a copy (the same sender, time and subject: lookalikes). The attachment records go with the messages (`ON DELETE CASCADE`); the files stay until `maillens gc`, which removes those that no record refers to.
- **What it costs.** The index mirrors Outlook: when the message that keeps a mail leaves the mailbox, its row goes (this section), and a copy that was removed or left out is not there to take over until the next complete scan. The folder of a copy that is gone is not in the index for that mail, so a search restricted to that folder does not find it; the unread state of a delivered copy that is gone is not counted (the page shows the unread state of the message that stays). That is the choice of one copy over two, made for removing the rows; a column that only hides the copy would have kept it and was not chosen. No sync removes a copy by itself: a sync never touches a message that is stored already, it only leaves out items that it does not hold.

## 8. One schema, one mailbox

A schema belongs to one mailbox, so that the mail of two people (or of two accounts) is never mixed on a search page, and the sync of one never deletes the mail of the other. The first sync binds the schema to the primary mailbox of the Outlook it reads (the store key `mailbox:<name>`, in the table `mailbox`). A schema from before the binding existed belongs to the mailbox whose messages it holds. Every later run checks it before it reads anything: when the primary mailbox of this Outlook is another one, the run stops with an error that names both and proposes a schema name (`mb_<name>`, for example `mb_jane_doe_example_com`); `maillens check` says the same, and `maillens status` shows the mailbox. The check does not depend on `-store`: the data files of a profile belong to the mailbox of that profile. To index another mailbox, use another schema (`postgres.schema`) in another configuration; the schemas can share a database.

Without a primary mailbox in `outlook.stores` there is no mailbox to bind: nothing then stops another mailbox from using the schema, and `check` warns. When the display name of the mailbox changes in Outlook, the store key changes with it: the messages of the old key look gone (the mass deletion safeguard refuses) and the check refuses the new name; rename the store keys in the table, or use a new schema.

An index is moved to another database or schema with `maillens copyindex` (`internal/store/pg/copy.go`, README "Moving an index to another database or schema"), and the binding moves with it: the table `mailbox` is copied with the rest, so the next sync from the same Outlook goes on where the old one stopped. Before it copies, it looks for the same mailbox in the other schemas of the target database that it may read (the table `mailbox`, or the store keys of the messages of a schema from before the binding) and refuses when it finds it: the source is then most likely a copy of that index (a test database that was refreshed from the production database) or was copied before. It copies only into a new or empty schema, creates and fills it in one transaction (the migrations of this version, then COPY table by table in the order of `copyOrder`, the positions of the sequences, and a count of every table before the commit), and reads the source in one snapshot (`REPEATABLE READ`, read only) while it holds the locks of the sync and of the notices of the source schema. The attachment files stay in their folder.

### Several mailboxes on one page (the register, 0.2.9)

The schemas of several mailboxes in one database are listed in the register (`maillens_registry.mailbox`, `internal/store/pg/registry.go`), which every `serve` and `sync` writes for its own mailbox at its start: number, schema, name, owner, mode, attachment folder. A page with a sign-in reads all of them through `pg.Multi` (`multi.go`): `access.Resolver` gives the person a scope in every mailbox (`model.Scope.Mailboxes`: all for its owner, the mail they are part of in a shared one, nothing in a private one); a search is one statement over the union of the parts of the mailboxes, each under its own scope, without the copies of a mail that a mailbox before it holds and the person may see (`NOT EXISTS` on the Message-ID, `OFFSET 0` so that it stays one look into the index per message); the page is chosen by merging the indexes of the time and described by one lookup by id per message and mailbox (`LATERAL`); the id of a message carries the number of its mailbox (`model.GlobalID`). Rules and limits: [mailboxes.md](mailboxes.md).

### Single shared mails (0.3.0)

A share is a row of the table `share` of the index of its mailbox (migration 6, `internal/store/pg/share.go`): message id, key (`grantee`: a lower case address or `*`), employee code, time; the foreign key takes it away with its message, `Duplicates` moves the shares of a copy to the message that keeps the mail, and `copyindex` copies the table. The keys are part of the scope: `access.Resolver` gives every person who does not own a mailbox the keys of its address and of everybody (`model.Scope.Shared`, `model.ShareKeysOf`), but only for a mailbox whose index has the table (`model.Mailbox.Shares`, read from the schema version, not the register). `scopeCond` turns them into `m.id = ANY (ARRAY (SELECT message_id FROM <schema>.share WHERE grantee = ANY ($keys)))`, ORed with the people: the subquery does not depend on the row, so it is an init plan read once per statement, and the condition is a lookup by id. Every statement that finds, counts or opens mail goes through it, so a share needs no reading path of its own; the copies of a mail and the order of the mailboxes stay as they were. Whether a result is shared (for its owner: with anybody; for others: with them) is a column of the description of a page only (`sharedCol`), never of the union. The page writes the shares into the index of the mailbox (`Multi.Share`, one transaction over all mailboxes of a request), after checking that the person owns the mailbox of every message and that a named address has an active account; a page never migrates another index. Rules: [mailboxes.md](mailboxes.md), section 5.

### The client (0.3.2)

The client ([client.md](client.md)) reuses the engine as it is: `internal/client.Remote` implements `store.Writer` over HTTP, and the page side (`internal/ingest.Server`) runs each operation on the `pg.DB` of the person's schema (`DB.WithSchema` on the connections of the page). The sync lock becomes a lease: the page holds the advisory lock of the index for the client while requests carry the lease (`X-MailLens-Lease`, renewed by a heartbeat of the client), ends it after `ingest.LeaseTime` without use, and a new lock request of the same schema ends an expired one at once. The errors the engine acts on keep their meaning across the wire (`store.ErrLocked`, `ErrNotFound`, `*MailboxMismatch`). Attachments go through `client.Files` (`engine.AttachmentFiles`): Outlook saves into a staging folder of the computer, the client names the file by its MD5, asks the page whether it holds it (`HEAD`) and uploads it otherwise; the page computes the MD5 again. The page, not the client, decides the schema (prefix and employee code), the owner (the address of the account) and the policy (its own `sync` and `attachments`). The window is a page the client serves on 127.0.0.1 (secret in a cookie, header for changes, Host checked) shown in WebView2 (`github.com/jchv/go-webview2`), with an icon in the notification area on the same thread (`window_windows.go`); `client -ui-only` serves it without a window, for tests. A test build (`-tags e2efake`) reads Outlook from a JSON file (`internal/source/fake`); a release never has the tag.

**The notice of a client and the look (0.3.3).** The client runs `hook.Notifier` itself, beside its sync and after its first run: its Outlook answers `Watcher.Unread`, and its store is `client.noticeStore`, the four methods of `store.Notices` over `POST notice/{op}` of the page, under a lease of the lock of the notice (`pg.LockNotices`; a lease kind of its own, so it opens nothing of the sync and the lease of the sync nothing of the notice). The notice is sent by `internal/mailer` with the settings of the client (`Notice.SMTP`, the password protected with DPAPI), or by the page: then the store is also the notifier's `hook.Relay`, which hands over the numbers of the mails, not a text; the page reads them again from the index (`pg.DB.DueByID`: unread, undecided), leaves out a notice that came back (`hook.IsNotice`), writes the notice with `hook.Compose`, sends it through its `smtp` (`clients.notices`) and records it, at most 30 an hour per mailbox. A failure of the mail server of the page reaches the client with the two facts the hook acts on (`trouble`, `login` of `ingest.Error` → `client.MailError`, which has `ServerTrouble` and `LoginRefused` like `mailer.Error`). The look of the window (theme, seven sizes of the text) is kept in the settings and written onto `<html>` by the program when it serves the page (`UI.index`), because the policy of the page allows no inline script or style.

**The update of a client (0.3.5).** One goroutine (`App.updateLoop`) does every look for a new version, so there is one download at a time: 10 seconds after the start, then `Settings.UpdateMinutes` after the look before, and when the window asks (`POST /api/update/check` → `App.CheckUpdate`). A look asks the page for its `hello`, and `updater.check` downloads and checks the program when the page is newer. With the automatic update it is put in place when the runner is between two runs (`runner.idle`), or at once when no sync runs; with 0 minutes only `POST /api/update` ("Restart now") does it. With 0 the loop still asks for the `hello` once an hour, because the window shows what the page offers. `LoadSettings` gives a file without `update_minutes` the default before it reads it, so that only a 0 in the file means off; `Choices.UpdateMinutes` is a pointer for the same reason. What came of the last look is in `UpdateState` (`checked`, `page`, `check_error`), in memory only.

### A whole mailbox shared (0.3.1)

The people an owner shared a whole mailbox with are rows of the table `mailbox_reader` of the register (register migration 2, `internal/store/pg/registry.go` and `readers.go`), not of the index: the resolver reads the register for every request already (through the 30 second cache of `Multi`, which a change through the page empties), so it knows them without a look into each index, and a mailbox synced by any version can be shared. `access.Resolver` sets `model.Scope.Whole` for such a person in that mailbox. `Whole` is not `All`: `All` stays the owner (what only the owner sees, the state of the index, sharing, `Message.Own`, the read state of the union), `Whole` only lets all mail through (`Scope.SeesAll`, used by `scopeCond`, `Scope.Nothing` and the label of the results). So a check of ownership that forgets `Whole` errs on the safe side, and a reader that forgets it shows less. The caches of the page name the scope `w` (`scopeKey`). The page of the shares (`internal/web/readers.go`, `shares.go`, `static/shares.js`) lists the shares in parts (`Multi.SharedMails`, `SharedWithMe` with a key, a text, an offset; `ShareCounts`; `UnshareAll`), each part read from every index the person owns and merged in Go by the time of the last share.

## 9. The background sync of `serve`

`maillens serve` opens the page and, with `sync.background` (default on) and without `-no-sync`, starts a thread that syncs every `sync.interval_minutes` after the end of the previous run. `run` is the old name of `serve`. The port is opened first, so that a port in use is reported at once.

With `update.enabled` (since 0.2.6) `serve` runs as the child of a launcher that moves it to each published release without closing the port; a new program starts this thread and the notice of unread mail only when the launcher has accepted it, and the program it replaces stops them first, so they never run in two processes ([auto_update.md](auto_update.md)).

- **Outlook not running** (or running at another privilege level) is a normal state: the thread logs it once (again when the text changes), the page says "waiting for Outlook", and it tries again after two minutes. The same for a schema that belongs to another mailbox ("blocked").
- **The connection.** When `outlook.start_if_needed` is on and Outlook was not running, maillens starts it (without a window) and keeps the connection for as long as `serve` runs, so that the cycles cost a scan and not the start of Outlook. Outlook ends with `serve` (Ctrl+C, closing the window). An Outlook that a person started is only connected for the time of a run. A failed run drops a kept connection; the next run connects again. A `serve` that is killed leaves the headless Outlook for several minutes (8 in a test), until Windows notices that its client is gone; `go test` with `MAILLENS_TEST_OUTLOOK_QUIT=1` (`TestOutlookQuitHeadless`) asks it to quit.
- **The clean up** of the attachment folder runs after a successful sync every `attachments.gc_interval_hours`.
- **The layout** of the mail (section 6) is read in the same slices, after the attachments; while any is left the next run starts after 15 seconds. Until it is read a mail is shown as text.
- **The recipients** of the mail indexed before 0.1.4 are read in slices of `attachments.slice_minutes` as well, before the attachments; while any are left the next run starts after 15 seconds. Until they are read, people other than the owner see less mail than they will. Messages that failed wait for the next 3 runs, so that a few that fail for good do not stop every run.
- **The page** shows the state (`syncing`, `idle` with the time of the last run, `waiting for Outlook` with the reason, `not syncing here`), the number of attachment files and the messages still to do, and the messages whose recipients or layout are still to be read (to the owner of the mailbox only).
- `serve -no-sync` (or `sync.background: false`) only serves the page and needs no Outlook: for a machine that only searches. `maillens sync` runs once and can run while `serve` syncs: they take the same lock, and the one that comes second says so.

### The notice of unread mail (`internal/hook`)

`hooks.unread_notify` (off by default) lists the mail of the Inbox that has stayed unread in a mail to another address, for the time when nobody is at the computer. It runs in `serve` beside the sync, and only when the process syncs (not with `-no-sync`, not with `sync.background` off): it needs the index to be kept up to date and the Outlook of this computer, and a second process on the same database must not tell about the same mail. `maillens hook -test` sends a test mail through the server of `smtp` (no database, no Outlook; it works while the notice is off), and `maillens hook -dry-run` does one check without sending or recording anything and prints counts (the notifier of a dry run is given no mail server at all, so it cannot send, and its database part first applies migration 5 when that is missing, as `serve` does).

- **A check** (`hook.Notifier.Tick`, every minute) takes the lock of the hook (an advisory lock of the session, `LockNotices`: a process that checks at the same time leaves it alone), records the decisions that could not be recorded earlier, stops when 30 notices went out in the last hour (`MaxNoticesPerHour`), and asks the index (`UnreadDue`, in the scope of all mail: any other scope is refused with `store.ErrOwnerOnly`) for the messages that are unread, in the Inbox of the primary mailbox, received at least `after_minutes` ago (the limit is inclusive) and less than `max_age_minutes` ago, and have no decision of this hook yet: oldest first, at most 20. Only the first `body_chars` characters of the text are read from the database (`left(body, n)`, four times as many so that the white space that is squeezed out does not shorten the excerpt).
- **The Inbox** is not a folder name (a Chinese Outlook calls it 收件箱) but the default folder of the primary mailbox that Outlook reports (`Store.GetDefaultFolder`, `olFolderInbox`), in the form the index keeps it: the store key, and `RelFolderPath` of its `FolderPath`, which is how the scan names every folder. It is asked for at the first check and every 30 minutes after that; a lookup that fails keeps the one that is known. The subfolders of the Inbox are not the Inbox. Settings without the primary mailbox in `outlook.stores` are refused at the start.
- **Outlook is asked about every mail that is about to be told about** (`Watcher.Unread`): the index is as old as the last sync, and a mail that was read at the desk meanwhile must not be sent. It reads `PR_MESSAGE_FLAGS` of the item, as the scan does, and the `UnRead` property when the flags are not there; it opens no window and changes nothing. A mail that is read, or gone (moved or deleted: a moved mail has a new entry id), is decided as `read` or `gone` and never asked about again. Outlook that is not running is no error: the check says "waiting" (logged once while the text stays the same), sends nothing, and the mail waits until it is too old. There is one connection per check, closed after it, never started by the hook, and only when there is something to ask (the index has mail that is due, or the Inbox is to be asked for again). It is made the way `check` makes its connection (`GetActiveObject`), so it reaches the Outlook that a person started and not a headless one that `outlook.start_if_needed` started (10.1 of AGENTS.md): then the notice waits like it does for Outlook that is not running.
- **What is left out without asking Outlook** (`skipped`): only the notice itself (`IsNotice`): an item whose subject contains the subject of a notice, whatever is in front of it. A notice that comes back, because the other address forwards to this mailbox or answers by itself, or because it could not be delivered, must not become a notice about the notice. Everything else that is unread is told about, whoever sent it and of whatever kind it is (0.3.4, [adr/0002](adr/0002-every-unread-mail-is-told-about.md)). Until 0.3.3 the mail of the address the notices go to, of `smtp.from`, of `auth.owner_email` and of the account was left out (until 0.2.3 that of `smtp.user` too), which hid the mail of every program that sends through the same address. These addresses are now only kept out of the logs (`Settings.Hide`).
- **One notice, one mail** (`hook.Compose`): the mails that are still unread go into one plain text mail that lists for each the time, the sender, the subject and the start of the text. Its subject line is a count and nothing that a mail wrote. Text that comes from a mail is put on one line: control characters, line and paragraph separators and the characters that reorder text become spaces, and what is longer than 300 (subject), 120 (name), 200 (address) or `body_chars` characters is cut. No HTML, no picture, no attachment, not even the names of the attachments.
- **Sending** (`internal/mailer`): the standard library (`net/smtp`, `crypto/tls`, `mime`). `starttls` upgrades the connection before a login or a mail, and a server that does not offer it is not used in the clear; `tls` encrypts from the first byte; `none` is for a server on the owner's own network that has no encryption. A login is PLAIN, or LOGIN when PLAIN is not offered; both are written in the program (`plainAuth`, `loginAuth`), so that the decision about the password is the program's and not the standard library's, which only knows this computer by name. The password goes over an encrypted connection; with `none` it goes in clear text to an address that is this computer or on a private network and to no other (loopback, private, link local, 100.64.0.0/10; an IPv4 address written as IPv6 counts as the IPv4 address). That is judged by the remote address that the connection really has (`remoteOnOwnNetwork`), never by the name in `smtp.host`, which can point anywhere; the decision is made once in `send` and handed to the two logins (`clearOK`), which refuse before a byte of the password is written (`refuseClear`), and the error says that the password was not sent. There is no NTLM or Kerberos. The whole conversation has a deadline of a minute. The text is base64, so no line is long and nothing in it can be the end of the data, and a header value with a line break is refused. An error of the mailer carries the phase and the code of the answer (`smtp to failed: the server answered 550 5.1.1`) and nothing of the answer, which usually repeats the address; the hook also takes the addresses it knows out of every error text before it logs it. The mail has `Auto-Submitted: auto-generated` and `X-MailLens-Notice: unread`.
- **The decision** is kept in `hook_notice`: one row per hook and message with the outcome (`sent`, `read`, `gone`, `skipped`, `failed`) and, for a sent notice, its number (`batch`), which is how the notices of the last hour are counted. A message with an outcome is not a candidate again, so a restart does not tell again and a message is told about at most once. A notice that the server took is recorded afterwards; when the record cannot be made, the notice is remembered in the process and recorded at the start of the next check, which ends before it asks for anything else when it cannot (a database that is down cannot make the same mail be told about twice). A crash between the server taking the mail and the record can tell once more: that is the price of not losing mail.
- **Failure.** What a failed send means is decided by what it says about the server (`mailer.Error.ServerTrouble`): nobody answered, the connection could not be made secure, the greeting, the login, the sender or the recipient was refused, the server gave a temporary answer, or the connection broke while the text was sent. That is the server or the settings, not these mails: no try is used and nothing is given up, the mails stay and the next check sends again for as long as they are younger than `max_age_minutes` (an older mail is never told about: told within the window or never). Only a permanent refusal of the text itself (a 5xx answer to the data), or an error that is not known to be about the server (the safe default: a failure that repeats for ever must end), counts: a mail whose notice fails 3 times that way (`MaxAttempts`), or that Outlook cannot answer for three times while it does answer for other mail, is given up (`failed`), and the log says how many, never which. When Outlook answers for nothing at all (three questions in a row fail and none was answered) no try is used up: Outlook is the problem, not the mail. A login that the server refused for good (a 5xx answer to it, `mailer.Error.LoginRefused`) holds the server back for `LoginRetryEvery` (30 minutes), because the same user and password can only be refused again and a try every minute could lock the account or get the address blocked. The wait is in memory only, so starting the process again tries at once, and it holds back sending only: what Outlook says about a mail is still looked at, so a mail that is read meanwhile is still recorded as read. The log warns about a trouble when it begins and when its text changes, and quietly at the checks in between (until 0.2.2 a failure that a check returned was warned about at every check).
- **Limits.** A mail is found when the sync has put it into the index. The wait is counted from the time the mail was received, not from the time it was indexed, so the notice is late only when the sync finds the mail later than `after_minutes`: the sync looks for new mail about every `sync.interval_minutes` (10 by default, after the end of the previous run), and a long run (the first complete scan, or the passes for attachments and layout, which run in slices of `attachments.slice_minutes`) makes it later. With the defaults a notice usually comes 10 to 12 minutes after the mail was received; lower the interval (2 or 3) when `after_minutes` is small. A mail that arrived while Outlook was closed and is older than `max_age_minutes` when it is seen is never told about. A call to Outlook cannot be interrupted, so an Outlook that hangs holds up the checks (`serve` waits for the thread no longer than 15 seconds when it stops).

## 10. Search

The query is parsed by PostgreSQL's `websearch_to_tsquery('english', ...)`: words are combined with AND, `"a phrase"`, `a OR b`, `-excluded`. The `english` configuration stems words (attached, attaching, attach) and **drops stop words**: a query made only of words such as "the" or "after" finds nothing, and the page says so.

Three shapes (`internal/store/pg/search.go`):

- **Relevance (default with a query).** The newest `search.max_candidates` matches (default 5000) are ranked with `ts_rank_cd`, because ranking needs the whole `tsvector` of every candidate. The page and `maillens search` say when the set was cut.
- **Newest first.** Paged straight from the date index; not limited.
- **No query.** The newest messages that fit the filters.

**Pages and the number of results.** A page is `Limit + 1` rows from `OFFSET`; the extra row says whether another page follows (`HasMore`). `SearchResult.Total` is how many messages the search has in all: the page counts its pages from it (`pages` of `/api/search`) and jumps to a page by its number. It is taken from the page itself when the page can say it, and counted by a statement of its own only when it cannot (`DB.totalOf`, `buildCountSQL`): a search that found nothing has none; the page that holds the end of the results (no `HasMore`) has `offset + hits`; a search by relevance returns the number of candidates it ranked with every row (`candidates`). The statement runs only when another page follows, or when the page lies beyond the end (a stale address, or mail that was removed since), which is every search with more than one page and not the many that fit on a page. It is the conditions of the search and nothing else (`searchWhere`, shared with the search statement, the scope first), `count(*)` and, for a search by relevance, a `LIMIT` of `search.max_candidates` inside it: the ranking holds that many at most, so the total of a ranked search is what was ranked (`Truncated` says that it was cut, and the page shows `5,000+`) and its last page is the last ranked page; by date there is no cut. The web layer corrects the figures with the page that it served (`pagesOf`): the page and the count are two statements and a sync may add mail between them, so a page with results exists, a page that has more behind it is not the last, and a page past the end (which has no rows, so nothing on it says how far the results reach) takes the number of pages from the count. The page number of the address is limited to 20,000 (`maxPage`, a sanity limit: a million messages at 50 a page), so that the last page of any index of this program can be reached.

Every query, count and folder list is limited to the **scope** of the person (section 12 and [web.md](web.md) section 4): all mail for the owner of the mailbox; for everybody else the messages whose `people` hold their address (`people && $n::text[]`, with the GIN index); nothing, without asking the database, when the person has no address. Only a text that is an address (`model.ValidAddress`: one `@` with something on both sides, no space, control character, comma, semicolon, angle bracket, quote or backslash) goes into the array, and a scope without one is `FALSE`. The candidates of the relevance ranking are taken inside the scope, so what a person cannot see never decides what they are shown. The state of the whole index (`Status`) takes the scope as well and refuses any scope but all mail (`store.ErrOwnerOnly`), so the rule that it is for the owner does not rest on the page alone.

Filters: sender (part of name or address, case insensitive), received from/until (the end day included), folder (the folder and everything below it; the page does not offer it since 0.1.5, `maillens search -folder` and the `folder` parameter of `/api/search` do), attachments only (messages that have attachments), unread only (`SearchParams.Unread`, `m.unread`; the page only lets the owner of the mailbox ask for it). Snippets come from `ts_headline`; the matches are wrapped in control characters that the page turns into `<mark>` after escaping everything else.

What the person is in a mail (`SearchParams.Me`, `Hit.Role`): the page marks each result with the part that the signed-in person has in it. `roleCol` in `search.go` is one `CASE` over the page of results (after the page is chosen: all three shapes pick the ids first and then describe them, so an offset does not pay for it): the sender (`lower(sender_email) = ANY(me)`), then To, Cc and Bcc from the recipients that are kept as JSON to show (`k` 1, 2, 3, `lower(a)`; the Bcc list also from `bcc_addrs`), then `named` when the `people` hold the address and nothing says how (the JSON is empty until the content pass has read the message). The first that is true counts, so a mail that was sent to oneself is the sender's. `me` is the address of the account of the person asking, in the normal form (`api.go`, `meOf`): nobody else's address is looked for, it decides nothing about what the person may see (that is the scope), and an account without a valid address gets no role at all. The page without a sign-in has no account, and therefore no marks.

## 11. The web page

`internal/web` serves the pages (`/` the search page, `/login`, `/help` the user guide), `/static/*`, a read-only JSON interface and the attachment downloads: `/api/search`, `/api/message/{id}` (with `attachment_files`: position, name, size, state, and a `url` for the files that are in the attachment folder of this machine; the people of the message as `sender`, `to_list`, `cc_list` and `bcc_list` with a name, an address and the employee code that finds the photo; and `html_url` when the index holds the layout), `/api/message/{id}/html` (the message as it looked in Outlook, a document for a frame of its own, with `?theme=dark` for the dark page: section 12), `POST /api/message/{id}/open` (opens the message in the Outlook of this computer), `POST /api/message/{id}/attachment/{pos}/office` and `GET /office/{token}/{name}` (the link for Office, which needs no session: the token is the permission), `/api/status` (for the owner with the attachments, the mailbox, the recipients still to read and the state of the background sync, for anybody else only how many messages they can see; the sync state is live, the rest is cached for 30 s per scope), `/api/folders` (cached for 5 min per scope) and `/attachment/{id}/{position}`; with the sign-in also `/lang` (the language) and `/auth/*` (login, logout, Windows sign-in). All of it is below `web.base_path`. Every handler but the login page, the static files and the language switch is wrapped by `guarded`: with `auth.enabled` it puts the signed-in person (`access.Principal`, with their scope) into the request and refuses everybody else (a page redirects to the login page, the interface answers 401); without it the person is the owner and only loopback names are answered. A handler never builds the scope of a read itself, and a request that has no person is refused (fail closed). The port is opened before the address is announced and before the first sync, so that a port in use is reported at once. The page has no inline script or style (the Content-Security-Policy forbids them: the texts for the scripts are in a `<script type="application/json">` block) and builds everything with `textContent`, except the snippet, which the server has escaped. The header shows the logo (two `<img>` elements of the same drawing, `/static/logo.svg` and `/static/logo-dark.svg`, of which the style sheet shows the one that fits the theme) and the tab icon is `/static/favicon.svg`: plain drawings, images of the same origin, with their colours as attributes (a style sheet inside an image would be blocked by the policy), so the policy allows them (see [logo.md](logo.md)). The same icon is linked into `maillens.exe` as a Windows resource (`cmd/maillens/icon_windows_amd64.syso`, written by `scripts/genicon`).

An attachment is sent as a download, which a browser never shows, unless the page asks for a PDF to be shown (`?inline=1`, web.md 6.2): `Content-Type: application/octet-stream`, `Content-Disposition: attachment` with the name made safe for a header (control characters dropped, path characters replaced; a name in another script is encoded as RFC 2231), `nosniff`, `no-store`. The file is found through the uid in the database, and a uid is only accepted in the form `<32 hex>.<type>`, so no path can be built from a request. A request answers 404 (and says why) when the attachment was not saved, or its file is not in the folder of this machine; for a message that the person may not see it answers exactly as for a message that does not exist. Ranges are supported.

"Open in Outlook" is a call of the program, not a link: `outlook:<entry id>` needs a protocol that Outlook does not register by itself (the computer of the project had none, so the button did nothing). The program connects to the running Outlook, takes the item by its entry id and store, and displays it (`Show`). It is for the owner of the mailbox, on the computer that runs the program, because the window opens on that screen; the call needs the header of the script of the page and is refused for anybody else. The entry id of the bulk scan (a table) is not the form that an item reports (48 and 140 hexadecimal characters in the tests), but `GetItemFromID` takes it. A moved item gets a new entry id until the next sync, and a message of a `.pst` that is not open in Outlook cannot be shown; the page says which.

The marks of the results and the room for the viewer (`search.js`, `search.css`, `shell.css`). A result has a round mark in a column of its own when at least one result of the page has a role (`.ml-results.has-roles`): the arrow out and the arrow in come from the icon sprite (`icons.svg`, `arrow-out` and `arrow-in`, drawn by `mailLens.icon`), **Cc** and **Bcc** are the words of the language of the page, the colours are `--role-*` (white on them in both themes). The same mark is above the details of an opened message; it is the mark of the result that was clicked. The viewer is `position: fixed` at the right, 820 pixels wide; while it is open `body.has-viewer` gives the stage that holds the search and the list `padding-right: 820px` on a window of 1,600 pixels or more (a 250 to 310 pixel column and a list of at least 470 pixels are left), so the page, which is centred in what is left, moves to the left by half of that when there is room and narrows when there is not, and moves back when the class goes. The padding is animated (`prefers-reduced-motion` switches it off). On a narrower window the viewer covers the right side as before: below 1,600 pixels there is no room for both.

## 12. Security and privacy

- Mail text never leaves the machine, with one exception that is off by default: the notice of unread mail (section 9, `hooks.unread_notify`), below. Without the sign-in and without the notice there are no network calls other than the database connection, none to the internet. With the sign-in, it talks to the Dash application (the account and password a person types, nothing of the mail), to the Windows sign-on service (for the result of a token), to Redis (the sessions) and to the PostgreSQL database of the accounts (read only; its password column is never read).
- Without `auth.enabled`, `web.listen` must be a loopback address (validated at start) and requests are only answered when the `Host` header is a loopback name (a web page of another site that resolves its own name to 127.0.0.1 is refused). With `auth.enabled` the page may listen on any address, behind a reverse proxy that ends TLS: every page and call needs a session, `web.allowed_hosts` limits the names, a session is a random 32 byte identifier in an `HttpOnly`, `SameSite=Lax` cookie (`Secure` over HTTPS), failed sign-ins are limited per address and per account, and the sign-in routes need the header `X-Requested-With` and refuse requests that are cross-site (an `Origin` that is not an http(s) address with a host, such as `null`, included). The address to go to after the sign-in is checked as written and as the browser reads it (`%2e%2e`), the Host header is read strictly (`auth.HostOf`), the Dash API and the sign-on service are asked without following redirects (the password would go with them), and what the sign-on service sends is read as data into at most 10,000 values. A new sign-in ends the session that the browser held. In both cases the page only reads (the sign-in routes are the only POSTs), sets no CORS headers, and sends `Cache-Control: no-store`, `nosniff`, a restrictive Content-Security-Policy, `Referrer-Policy: no-referrer` and `X-Frame-Options: DENY`.
- **Who sees which mail is decided in one place** (`access.Resolver`, once for every request, from the newest row of the account in the table; the table is remembered for 60 seconds) and **applied in SQL** by every read of the store. The result fails closed: no person, no address, an account that is not active and a table that cannot be read all mean no mail. A message outside the scope is answered exactly like a message that does not exist. The Bcc list, "Open in Outlook", the state of the index and the totals are for the owner only. A text in the account table that is not an address (a placeholder) counts as no address. [web.md](web.md), section 4.
- **The HTML of a mail is somebody else's markup, shown in the page.** It is the one place where text that a stranger wrote is shown as markup, so there are two walls and the tests of both run. (1) `internal/mailhtml` is hygiene: it reads the HTML with a lexer of its own and writes it again, keeping the tags and attributes that give a mail its look and leaving out everything that can run or load (scripts, frames, forms, event attributes, `javascript:` and other addresses, styles that load, `@import`, `expression()`); the addresses of the web become plain links that open in a new tab with `noopener noreferrer`; no picture of another site is loaded; SVG is never a picture (a picture is accepted by its content: PNG, JPEG, GIF, WebP, BMP); text that is left over from what was taken out is escaped so that nothing can be joined into a tag (found by fuzzing, see `FuzzRender`). (2) The document is served by `/api/message/{id}/html` with its own policy: `default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`, and is shown in an `iframe` with the `sandbox` attribute (no `allow-scripts`, no `allow-same-origin`): the browser stops every script and every request whatever the mail contains, and the document has an origin of its own that cannot reach this page, its cookies or its API. Because of that origin the pictures of the mail are put into the document as `data:` addresses (a request of the frame for a picture of this site would carry no cookie and be refused). The same rules of access apply as for the message (a message outside the scope is not found), the document is not cached, and every other answer of the program still carries `frame-ancestors 'none'` and `X-Frame-Options: DENY`. [web.md](web.md), section 6.
- **A link for Office is a capability, kept small.** Office has no session, so the page asks for a link (`POST`, from its own script, for a message the person may see) and Office presents the token without one. The token is 32 random bytes held in memory, valid for ten minutes, for one attachment and one person (their employee code), and nothing in it can be read or forged; when it is used it is checked again, so an account that was switched off or a message that is not theirs any more ends it. Only the types of `web.office_open` are sent, as their own type or an octet stream (never one that a browser shows), with `nosniff`, `no-store` and `default-src 'none'; sandbox`. At most 5,000 links exist at once. The token is in the address, so it is in the logs of the proxy: that is what the short life is for. The file is sent as it is; whether Office opens it in Protected View is a matter of the security zones of the computer, and the default types include those that can hold macros.
- **The dark version of a mail** changes colours only (`internal/mailhtml/dark.go`), after the hygiene of the renderer and inside the same walls: the converter reads colour values and writes `#rrggbb` or `rgba()`, never anything else, and the hostile inputs and the fuzzing of the renderer run on the dark document too.
- **The notice of unread mail is the one export of mail text, kept small.** It is off unless `hooks.unread_notify.enabled`; the settings are checked when the program starts (an address, a server, a user that comes with a password). It sends to the one address of the settings and nowhere else, through the server of the settings, and at most the sender, the time, the subject and the first `body_chars` characters (0: none) of the unread mail of the Inbox of the primary mailbox: never an attachment, never the mail of a `.pst` or of another folder, never a mail older than `max_age_minutes`, each mail once, at most 30 notices an hour, and not the mail of the addresses that the notice goes to and comes from. What a mail says cannot add a header or a line to the notice. `smtp.password` is a secret of the settings file like the others, and no address, subject or text of a mail is logged or put in an error (`mailer.Error`, `hook.Notifier.clean`). It is a decision of the owner: whoever reads the other mailbox reads that text, and the mail server of `smtp` sees it. So does the login in clear text: the owner decided that a server on their own network that has no TLS may be used with a password, and the program sends it only to an address on this computer or on a private network (section 9). The password of the mail server goes over an encrypted connection in every other case.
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

2026-12-03 (version 0.1.5, PostgreSQL 18.7 on the same machine; the cached mailbox store of 2,222 messages, 150 of them stored before, into a scratch schema and a scratch attachment folder; Outlook only read):

| What | Measured |
|---|---|
| the complete scan of 5 folders with 2,222 items | 23 seconds |
| reading the text and the recipients of the 2,072 messages that were not stored | 2 minutes 57 seconds (about 12 per second) |
| the attachments of 248 messages: 274 new files of 749 MB, 130 already stored | 21 seconds |
| the layout and the pictures of 2,072 messages: 565 new picture files of 93.5 MB, 1,234 pictures that were stored already, none failed | 3 minutes 19 seconds (about 10 per second) |
| the whole run | 7 minutes |
| a second run with nothing new (5 folders for changes only) | 0.45 seconds |
| the HTML of 1,774 messages (448 are plain text) | 26 MB of text, 15 KB on average, the largest 1.7 MB; the table `message` with its indexes took 31 MB |
| the pictures that the HTML of 588 messages refers to | 1,883 found among the attachments and saved; 3 references of the HTML (in all 1,774 documents) found no picture |
| reading all 1,774 documents from PostgreSQL, the pictures from the folder, and rendering them (a test; the work of the page for every message) | 23.5 seconds, about 13 ms for each; 127 documents are over 1 MB because of their pictures, the largest is 9.8 MB |

At about 10 messages per second the layout pass of an index of 48,800 messages takes about 80 minutes; that was not measured on the large `.pst` (reading from a share was slower than from the cache in 0.1.1: 55 to 90 per second against about 100).

COM answers one call at a time. A complete scan is what a version without a watermark paid in every run: with a large `.pst` file minutes, during which Outlook is busy answering. The scan for changes, the count of each folder and the kept connection make a run that finds nothing cost about a second. A complete scan still happens for a folder whose count changed and once per `sync.full_scan_hours`. Not measured: a scan for changes of a large `.pst`, and the first run over the attachments of a `.pst` (the file was held by another process during the test; the logic is covered by the tests with a scratch `.pst`).

## 14. Limits

- Classic Outlook only ("new Outlook" has no COM). Outlook has to be running (or `start_if_needed`).
- The primary mailbox and attached `.pst` files only. A `.pst` that is not attached to the profile cannot be read; attach it in Outlook (File > Open & Export > Open Outlook Data File). A `.pst` on a share that another Outlook has open cannot be opened by a second one: the store is skipped (with a warning) until the other lets go.
- In cached Exchange mode Outlook only offers the mail it has downloaded. Mail older than what the profile keeps offline, or moved to the online archive, is not indexed.
- English text search. Other languages are stored and shown but not stemmed, and CJK text is not segmented into words: a Chinese or Japanese word inside a sentence is usually not found.
- Attachment contents are not indexed (names only). Which folders are not read: [adr/0001](adr/0001-which-items-and-folders-are-read.md). An item that is no mail is shown as text, also when Outlook shows it with a layout (a meeting request). The attachments inside an attached mail are inside its `.msg` file and not saved on their own.
- A hidden attachment (a picture that the mail shows inside its text) is not saved or listed. Outlook decides what is hidden; maillens could not create one in a test (Outlook recomputes the flag when it saves), so this rule was checked by reading the code and not against a mail made for the purpose.
- One schema holds one mailbox (section 8).
- On a page with a sign-in a person is matched to mail by SMTP address only: a recipient that Outlook never resolved to one cannot be matched, and the members of a distribution list are not expanded (only the address of the list matches). Until the recipients of the mail indexed before 0.1.4 have been read (section 5), people other than the owner see less than they will, and a message whose item cannot be opened is seen by its sender and the owner only. The folder list of a person shows the names of the folders that hold mail they may see.
- With a sign-in the page depends on the table of accounts: when it cannot be read nobody, not even the owner, is let in. Reading the recipient addresses of a real Exchange mailbox, and how long the pass takes on a large one, have not been verified ([web.md](web.md), section 9).
- The text of a mail is indexed as the plain text Outlook produces for it; the HTML is only shown, not searched.
- A mail is shown with the pictures that are part of it; pictures that it would load from other websites are never loaded (the page says so). A mail whose HTML is longer than `sync.body_max_chars`, or whose HTML Outlook cannot give, is shown as text. The pictures of a mail depend on `attachments.dir`: without it every mail is shown as text.
- The unread state is the state of the owner of the mailbox in Outlook and is only shown to the owner. It follows the next scan of the folder (the modification time of a mail that was read is expected to move; a complete scan, once per `sync.full_scan_hours`, is the safeguard). It has not been measured against an unread mail.
- "Open in Outlook" works on the computer that runs the program only, for the owner, with Outlook running at the same privilege level and the message still in it; the window may open behind the browser.
- An Excel, Word or PowerPoint attachment opens in the Office of the computer of the reader and needs a link that Office can reach below the host name of the browser; whether Office shows it in Protected View, and what the browser asks, are not decided here. The mail in the dark theme changes colours, not pictures: a black picture on a transparent ground stays black (the button for the original colours is the way out).
- A copy is recognised by its Message-ID with its time of delivery and subject, so mail without a Message-ID is never de-duplicated (`maillens dedupe` counts it). That a copy which Outlook makes into a `.pst` keeps all three was not verified against a real Outlook.
- The first run, and a run after Outlook's cache changed a lot, can take hours; so can the first run that saves the attachments of an index that is already full.
- The notice of unread mail (section 9) knows only the Inbox of the primary mailbox (not its subfolders), is as late as the sync that finds the mail (`sync.interval_minutes`) and sends nothing while Outlook is not running. It speaks SMTP with a password or without a login; NTLM and Kerberos are not supported. Its read state comes from Outlook's flags: `TestOutlookInboxAndReadStateOfTheRunningMailbox` (opt-in, read only, needs your running Outlook) looks at the Inbox and at the read state of its newest items, and has to be run once on the real mailbox; the SMTP side was tried against a fake server and not against a real one.

---

# 中文

**更新日期：** 2026-12-21（maillens 版本 0.3.5）。本文描述 `internal/source/outlook`、`internal/engine`、`internal/hook`、`internal/mailer`、`internal/attach`、`internal/mailhtml`、`internal/store/pg`、`internal/web`、`internal/auth`、`internal/access`、`internal/accounts`、`internal/dashapi` 和 `cmd/maillens` 的当前代码。登录和访问规则在 [web.md](web.md) 里有更详细的描述。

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
                    cmd/maillens: check, migrate, sync, serve (run), gc, dedupe, fixsenders, hook, search, status
```

- `internal/source` 定义 `Source`（存储、文件夹、批量扫描、条目数、读取单封邮件、读取单封邮件的收件人、保存单封邮件的附件、读取单封邮件的排版：它的 HTML、带姓名的收件人和正文里的图片）。`internal/source/outlook` 用 COM 实现它；`internal/source/outlook/convert.go` 放不需要 COM 的部分，有单元测试。
- `internal/store` 定义 `Writer`（同步需要的）、`Reader`（网页需要的；每个读取都带着提问者的 `model.Scope`）和 `AttachmentIndex`（清理需要的）。`internal/store/pg` 三者都实现。
- `internal/engine` 是同步逻辑。它只认识这些接口，所以用假数据源和假数据库测试。
- `internal/attach` 是附件文件夹：文件放哪里、怎么命名、怎样删除没人引用的文件。
- `internal/mailhtml` 把一封邮件的 HTML 变成可以单独显示的文档：放入邮件自带的图片，去掉一切能运行或能加载东西的内容。它只是清理；包围邮件的真正的墙是文档的策略和它所在框架的沙箱（第 12 节）。
- `internal/web` 是 HTTP 服务、页面（`internal/web/templates` 里的 `html/template` 文件）和 `internal/web/static` 里的文件（无需构建，无外部文件）。
- `internal/auth` 是登录：会话（Redis 或内存）、用账号和口令或 Windows 单点登录来登录、登录失败次数的限制，以及把已登录的人放进请求的守卫。`internal/access` 根据 `internal/accounts` 读取的账号表，决定谁能看哪些邮件（每个请求一个 `model.Scope`）。`internal/dashapi` 和 `internal/pyobj` 与 Dash 应用（口令、账号）和 Windows 单点登录服务通信。`internal/i18n` 放页面的中英文文字。
- `cmd/maillens` 是各命令，以及 `serve` 的后台线程（`background.go`）。
- `internal/hook` 是未读邮件通知（第 9 节），`internal/mailer` 通过 SMTP 服务器发出一封纯文本邮件（只用标准库）。它们用两个小接口：`source.Watcher`（通知需要 Outlook 做的事：主邮箱的收件箱、某一封邮件此刻是否未读、账号的地址；只读；`outlook.Source` 在 `Source` 之外也实现它）和 `store.Notices`（它需要数据库做的事：到期的未读邮件、已作出决定的记录、最近一小时通知的数量、锁；由 `internal/store/pg` 实现）。
- `internal/config`、`internal/logx`、`internal/model`、`internal/version` 是小的辅助包。

## 3. 数据模型

一个 schema（默认 `maillens`，设置项 `postgres.schema`）放一个邮箱及其数据文件：

| 表 | 用途 |
|---|---|
| `schema_version` | 已应用的迁移 |
| `message` | 每个 Outlook 项目一行：位置（`store_key`、`entry_id`、`folder_path`）、发件人和时间、文本（`body`）、附件名、生成列 `search`、`attachments_done_at`（该邮件的附件被处理之前为 NULL）、邮件涉及的人的地址（`people`、`bcc_addrs`、`bcc_names`）、`recipients_done_at`（收件人被读取之前为 NULL）、`unread`（在 Outlook 中的已读状态）、`body_html`（邮件的 HTML，纯文本邮件为空）、`recipients`（邮件发给了谁，带姓名和地址的 JSON，用来显示）以及 `content_done_at`（排版被读取之前为 NULL） |
| `attachment` | 附件文件夹里每个文件一行：`uid`（`<md5>.<类型>`，同时也是文件名）、`md5`、`type`、`size_bytes`、`added_at` |
| `message_attachment` | 一封邮件的附件：`message_id`、`position`（在 Outlook 列表中的位置）、`file_name`、`size_bytes`、`uid`（数据没有保存时为 NULL）和 `state` |
| `message_inline` | 一封邮件的 HTML 显示在正文里的图片：`message_id`、`content_id`（HTML 里的引用，小写）、`position`、`file_name`、`size_bytes`、`uid`（图片没有保存时为 NULL）和 `state`；文件与所有附件一样放在附件文件夹里 |
| `scan_state` | 每个文件夹一行：水位线、Outlook 的条目数、索引里该文件夹的邮件数、上次完整扫描的时间和它依据的规则（第 5 节） |
| `mailbox` | 最多一行：该 schema 属于哪个邮箱（第 8 节） |
| `sync_run` | 每次同步一行，含各项计数，显示在网页上和 `maillens status` 中 |
| `hook_notice` | 一个 hook 对一封邮件作出的决定（第 9 节）：`hook`、`message_id`、`outcome`（`sent`、`read`、`gone`、`skipped`、`failed`）、`batch`（带着这封邮件的那次通知的编号，没有发出时为 NULL）、`decided_at`；这一行随邮件一起删除（`ON DELETE CASCADE`） |

`message` 在（`store_key`，`entry_id`）上唯一。`store_key` 是小写的 `mailbox:<邮箱名>` 或 `pst:<.pst 文件路径>`。`folder_path` 是去掉开头 `\\` 的 Outlook 文件夹路径，所以在各存储之间唯一。删除一封邮件会删除它的 `message_attachment` 和 `message_inline` 行（`ON DELETE CASCADE`），但不删文件：`attachment` 行会一直保留，直到 `maillens gc` 发现这两张表都没有引用它。

`search` 列是 `english` 配置的存储型生成 `tsvector`，带权重：主题 A，发件人 B，收件人和附件名 C，正文 D。正文只对前 400,000 个字符建索引，因为 `tsvector` 限制为 1 MB；完整正文仍会保存。建索引之前（以及生成摘要之前）会把尖括号换成空格：PostgreSQL 的解析器会把 `<ABC123>` 当成 HTML 标签丢掉，连同邮件里常放在尖括号中的型号、批号或错误代码一起丢掉。索引：`search` 上的 GIN，`received_at`、`folder_path`、`internet_message_id` 上的 B-tree；`people` 上的 GIN 索引；未读邮件上的一个部分索引；以及附件、收件人或排版待处理的邮件上的部分索引。

表由 `maillens migrate` 创建（`sync`、`serve`、`gc` 也会执行）。迁移带编号，加锁后只应用一次。迁移 2（版本 0.1.2）只做添加：一列、四张表和索引，不改动 0.1.1 创建的任何东西。0.1.1 仍能读取已迁移的 schema（用 `status`、`search` 和 `migrate` 检查过），它的写入也不碰新增的列，所以还没升级的机器可以暂时共用这个数据库。0.1.1 存下来且有附件的邮件处于"待处理"：第一次设置了 `attachments.dir` 的运行会保存它们的附件。

迁移 3（版本 0.1.4）同样只做添加：列 `people`（发件人以及每个 To、Cc、Bcc 的人的小写 SMTP 地址，各出现一次：一个人只用它来匹配，绝不用显示名）、`bcc_addrs`、`bcc_names` 和 `recipients_done_at`，以及两个索引。它把每封已存邮件的 `people` 设为它的发件人（发件人是地址时：一个 `@`，不含空格、逗号或分号），所以一个人发出的邮件马上就是他的；收件人随后由同步的这个阶段补上（第 5 节）。迁移在一个事务里进行，添加列、填写 `people` 和建两个索引期间表会被锁住：几万封邮件需要几秒钟，所以请在没有人搜索时运行 `maillens migrate`。

迁移 4（版本 0.1.5）同样只做添加：列 `unread`、`body_html`、`recipients` 和 `content_done_at`，表 `message_inline`，以及未读邮件的一个索引和排版待处理邮件的一个索引。每封已存邮件起初都是已读、排版待处理；最后一条语句让下一次运行完整扫描每个文件夹（清除水位线和上次完整扫描的时间），这样现在未读的邮件会被找到，它们的已读状态也会被存下来。0.1.4 预计在被 0.1.5 迁移过的 schema 上仍能工作（它不会应用任何迁移，它写入的内容让新增的列保持默认值，所以它写入的邮件还没有排版）；这一点没有试过，所以请同时升级各台机器。

迁移 5（版本 0.2.1）同样只做添加：序列 `hook_notice_batch_seq`、表 `hook_notice`，以及它已发出通知上的一个部分索引。它不改动任何邮件，也不会让下一次运行重新扫描；在未读邮件通知被打开并且通知过一封邮件之前，这张表是空的。0.2.0 不使用它，也不会应用任何迁移，所以它应该仍能在被迁移过的 schema 上工作；这一点没有试过。

迁移 7（版本 0.3.4）增加 `scan_state.item_rule` 列：这个文件夹上次完整扫描所依据的项目规则的编号（`engine.ItemRule`；0 表示只读邮件，即以前版本的规则）。它与正在运行的程序的编号不同时，就完整扫描这个文件夹。所以 0.3.4 的第一次运行会找到以前漏掉的项目，而且只有第一次。0.3.4 之前的版本仍能在迁移过的 schema 上工作；它保存的编号是 0，所以不管中间是谁在用（例如比网页晚几分钟更新的客户端），新版本的下一次运行都会做完整扫描。

## 4. 读取 Outlook

Outlook 的对象模型是单线程的，所以 `outlook.Source` 在一个锁定到一个操作系统线程（COM 单元）的 goroutine 上执行所有 COM 调用；各方法把工作交给它。

- **连接。** `GetActiveObject("Outlook.Application")` 连接正在运行的 Outlook；设置 `outlook.start_if_needed` 后，在没有运行时会创建一个。两者都要求程序与 Outlook 运行在相同的权限级别，否则会失败；错误包装了 `outlook.ErrUnavailable` 并说明这一点。由程序启动的 Outlook 没有窗口，`GetActiveObject` 找不到它（它没有注册），但 `CreateObject` 能连上；`Source.StartedByUs()` 表示 Outlook 是通过创建得到的。这样的 Outlook 随它的最后一个客户端结束。
- **存储。** `Session.Stores`，只保留 `ExchangeStoreType` 为 0（主邮箱）或为 3 且有 `.pst` 文件路径的。共享邮箱、联机存档、公共文件夹和 IMAP 缓存不在其中。Outlook 打不开的存储（别的 Outlook 正打开着的共享上的 `.pst`）会带警告被跳过；没有扫描的存储不会删除任何东西。
- **文件夹。** 每个存储的文件夹树，只取邮件文件夹（`DefaultItemType` 为邮件）。以下文件夹连同其下内容一起排除：已删除邮件、垃圾邮件、草稿、发件箱、同步问题及其子文件夹、RSS 订阅，它们都按默认文件夹常量识别，因此与界面语言无关；隐藏文件夹（`PR_ATTR_HIDDEN`）；`convert.go` 里列出的名字；以及 `outlook.exclude_folders` 里的文件夹。有文件夹读取失败时，列表被视为*不完整*（`source.ErrPartial`），这会禁用删除。
- **批量扫描。** 使用 `tableColumns` 里的列调用 `Folder.GetTable`，无需打开项目就能得到每封邮件的主题、发件人、时间、大小、Message-ID、标志等。文件夹里的每一种项目都保留（0.3.4，[adr/0001](adr/0001-which-items-and-folders-are-read.md)；到 0.3.3 为止只保留消息类别 `IPM.Note*`）。不是邮件、又没有送达时间的项目（例如文档）用它在文件夹里创建的时间。时间是 UTC。只要有一个 Outlook 不认识的列名，所有文件夹的扫描都会失败。"只看变化"的扫描用过滤条件创建表：`@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss'`（修改时间，UTC；已在真实 Outlook 上验证：过滤按 UTC 精确、严格大于，与本机时区无关）。表报告的是四舍五入的整秒，而 Outlook 保存的更精确，所以时间可能差半秒：扫描从下限之前 `timeSlack`（2 秒）开始。Outlook 拒绝某个过滤条件时，`ListMeta` 返回 `source.ErrNoFilter`，引擎就完整扫描该文件夹。
- **账号自己发出的邮件的发件人。** 批量扫描里，账号自己发出的大部分邮件（"已发送邮件"里的副本）没有发件人的 SMTP 地址：`PR_SENDER_SMTP_ADDRESS` 是空的，而普通的发件人地址是一个 Exchange 可分辨名称（`/o=.../cn=Recipients/cn=...`），它对搜索和对应到人都没有用。对着真实 Outlook 测量（只数数）：在"已发送邮件"里 138 项中有 126 项（地址类型全是 EX），其他文件夹的 2,089 项一项也没有。`Source.identity` 读取一次账号（`Session.CurrentUser.AddressEntry`：它的 `Address` 就是那个 Exchange 地址，它背后的 Exchange 用户有 `PrimarySmtpAddress`；不完整的回答会在下一次扫描时重新询问），当一个项目发件人的 Exchange 地址正是账号自己的（不区分大小写地比较）时，`MetaFromRowAs` 给这个项目账号的 SMTP 地址。别的都不猜：项目自己带的地址优先，别人的 Exchange 地址什么也得不到。没有 Exchange 用户的账号（IMAP、POP）没有这样的项目。`Source.Identity` 和 `maillens check` 的 `own address` 一行说明它是否已知。
- **不是邮件的项目**（`items.go`）。Outlook 给每种项目一个成员各不相同的对象。对着真实 Outlook 测量：会议项目的 `BodyFormat` 是 2（HTML），却没有 `HTMLBody`、`To` 和 `CC`；报告和文档没有 `Recipients`。对象没有的成员当作"没有内容"（`isAbsent`：COM 错误"未知名称"和"找不到成员"），其他错误和以前一样算失败。这时 To 和 Cc 的名字取自 `PR_DISPLAY_TO` 和 `PR_DISPLAY_CC`。没有 `HTMLBody` 的项目按文本显示。会议里收件人的类型是组织者、必需、可选和资源：会议室列在 Cc 里，不算 Bcc。会议项目的正文以时间、重复方式和地点开头，取自 `PR_START_DATE` 和 `PR_END_DATE`（访问器给出的是 UTC，而同一时间的命名属性 `820D`、`820E` 给出的是本地时间）以及命名属性 `8208`、`8215`、`8232`。有些报告把 8 位文本当成 UTF-16 交出来，`reportText` 把它还原。
- **条目数。** `Folder.Items.Count` 是文件夹里各种类型条目的数量，立即返回。从 0.3.4 起，一次扫描读到的行数与它相同。
- **已读状态。** 表中有列 `http://schemas.microsoft.com/mapi/proptag/0x0E070003`（`PR_MESSAGE_FLAGS`）；其第 0 位（`MSGFLAG_READ`）置位表示已读，所以该位清零时 `Meta.Unread` 为真。对真实 Outlook 测得（缓存邮箱里最大的文件夹，1,793 行）：`PR_READ`（`0x0E69000B`）作为列被接受，但对每一行都给不出值；列 `urn:schemas:httpmail:read` 对每一行都给出一个数字，就是这些标志，不是布尔值；名字 `UnRead` 给出布尔值；最终选用标志，它对邮箱（2,493 行）和 `.pst`（48,143 行）的每一行都给出了数字。没有标志的行，或者值的类型没见过的行，按已读处理：绝不凭猜测把邮件说成未读。已读状态是邮箱所有者的状态。未测量：未读的邮件。这 50,636 行里没有一行是未读的，试过的四种方式（标志、`urn:schemas:httpmail:read`、`UnRead` 和对已读状态的过滤）结果一致，所以这一位是在真实的行上读出来的，但从未见过它被清零。
- **读取邮件。** 表会截断长值（正文，以及超过 255 个字符的任何字符串），所以正文、主题、收件人（以及附件名，仅当表显示有附件时）用 `GetItemFromID` 逐封读取。带编号的签名图片（`image001.png`）和隐藏附件（`PR_ATTACHMENT_HIDDEN`：邮件正文里显示的图片）不算附件。
- **保存附件。** `Source.Attachments` 打开邮件一次，列出它的附件（`FileName`、`Size`、`Type`；隐藏的和带编号的图片不列），对引擎想要的附件调用 `Attachment.SaveAsFile`，保存到引擎指定的暂存文件。作为项目附加的邮件（`olEmbeddeditem`）保存为 `.msg` 文件；链接（`olByReference`）没有数据，只做记录。附件的 `Size` 是 Outlook 报告的值，可能含额外开销（一个 26 字节的 `.zip` 报告为 7,987）：它用于大小限制，并记录在没有保存的附件上；保存了的附件记录的是文件的实际大小。
- **读取排版。** `Source.Display` 打开邮件一次，给出它的 `BodyFormat`（1 纯文本、2 HTML、3 富文本）、`HTMLBody`（纯文本邮件没有）、带姓名和 SMTP 地址的收件人（与收件人阶段读取的方式相同），以及它的 HTML 所引用的图片：列出各附件及其 `PR_ATTACH_CONTENT_ID`（`0x3712001F`），HTML 里的每个引用 `cid:...`（`mailhtml.CIDRefs`）由具有该 content id 的附件来回答。没有 content id 的附件按文件名回答：引用 `image001.png@01D9...` 就是附件 `image001.png`，Outlook 自己也是这样匹配的（旧邮件和其他程序发出的邮件，附件没有 id；在 `.pst` 的 250 封邮件样本里找到 575 个不同的引用：409 个按 content id，另有 96 个按文件名，70 个没有找到图片）。有自己 id 的图片不会被名字抢走。对引擎想要的每个这样的附件（`want`），用 `Attachment.SaveAsFile` 写入暂存文件。链接、作为项目附加的邮件和 OLE 对象绝不会作为图片保存。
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
| entry id 未存储，是 `.pst` 里的项目，并且索引里已有来自另一个存储的同一封邮件（完整，见第 7 节） | **漏掉它**：只计数，不读取 |
| 大小变了 | 再次**读取** |
| 上次读取失败，并且使用了 `-retry-failed` | 再次**读取** |
| 只有修改时间、文件夹或已读状态变了（阅读、标记、分类邮件都会这样） | **更新**廉价字段（包括已读状态），不读取 |
| 已存储的发件人地址是空的，而扫描现在有了（账号自己发出的邮件，第 4 节） | **补上**（`UpdateSenders`，与这一行需要的其他处理并行）：不读取；已知的发件人绝不会被替换 |
| 已存储的 entry id 在 Outlook 中不存在，并且有一封新邮件的 Message-ID 和送达时间相同 | **移动**：已存储的行跟随该邮件（移动会产生新的 entry id，而且在真实 Outlook 里大小会多几百字节，所以大小不能作为依据；没有送达时间时才用大小） |
| 已存储的 entry id 在 Outlook 中不存在，也没有这样的邮件 | **已消失**：删除（第 7 节） |

   只有被完整扫描过的文件夹才能判断邮件"已消失"。
4. 先应用移动和更新，再按**最新的在前**分批读取新邮件（每批 `sync.batch_size` 封，或 8 MB 文本），最后删除已消失的；
5. 在安全时记住看到了哪里（扫描状态）；
6. 读取收件人从未读过的邮件的收件人：0.1.4 之前索引的邮件，以及读取时打不开邮件项的邮件。谁能看一封邮件取决于它们（`internal/engine/recipients.go`，[web.md](web.md) 第 5 节）；
7. 保存还没有保存附件的邮件的附件（第 6 节）；
8. 读取排版从未读过的邮件的排版：邮件的 HTML、它发给了谁（带姓名），以及正文里的图片（保存在附件文件夹里）（`internal/engine/content.go`，第 6 节）。它需要 `attachments.dir`：没有它，这个阶段不会运行，邮件只显示文字，邮件里的人只按姓名显示。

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

### 账号自己发出的邮件的发件人

发件人有姓名而没有地址的邮件，在"把人对应起来"时是看不见的：页面为它找不到头像，按地址搜索找不到它，它的发件人也不在这封邮件的 `people` 里。`maillens fixsenders` 和同步各在自己能到的地方修复它。

- **同步**（`plan.senders`、`DB.UpdateSenders`）。对已存储的项目，如果扫描列出了它的发件人地址而索引里没有，这一行就得到这个地址（`WHERE sender_email = ''`，所以已知的发件人绝不会被替换），小写的地址加入 `people`（与读取收件人失败时的规则相同：没有人离开），由发件人生成的搜索列自己会跟着变。不读取这个项目。只能看到扫描列出的东西：只看变化的文件夹列出的是有变化的项目和靠近水位线的项目，其余的要等下一次完整扫描（`sync.full_scan_hours`，或 `-full`）。一次读取没有发件人而索引里有时，保留索引里的（`fetchAll`），否则这一行和它的 `people` 都会丢掉它。运行结果和日志会说出补了多少（`SendersFilled`）。
- **`maillens fixsenders`**（`DB.FixSenders`）处理同步够不到的：Outlook 里没有打开的数据文件，其中的邮件无法再次扫描，而且 Exchange 地址没有存下来，无法据此认出账号。主人的地址来自 `auth.owner_email` 或 `-as`。它改动的邮件是 `sender_email` 为空、并且发件人姓名（小写、去掉首尾空白）是主人的地址在索引里已经使用过的姓名的那些；加上 `-all` 则是每一封没有发件人地址的邮件。默认不是全部，因为发件人地址为空不一定是主人的（很久以前的邮件、系统邮件）：报告按存储数出两类，并列出最常见的其他姓名。它在一个事务里运行（可重复读），持有同步的锁，不带 `-apply` 时只报告，并且在改动的行数与数出来的不同时拒绝提交。每一行被改动的邮件的搜索列都会重新生成，花费和索引它们一样（几万封要几分钟）。
- **它做不到的。** 判断没有姓名或姓名不同的邮件是谁的。别名的地址也认不出来：只知道账号的主 SMTP 地址。

## 6. 附件

设置了 `attachments.dir` 后，每封邮件的附件都会保存，在同一次运行里排在该邮件文本之后（附件保存之前邮件就已经能搜到），最新的在前。

- **保存什么。** Outlook 列出的每个附件，除了：带编号的签名图片和隐藏附件（根本不列出）；链接（`link`：邮件里没有数据）；`attachments.skip_types` 里的文件类型（`skipped_type`；默认是程序和脚本：`exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`，没人该从这个文件夹里不小心运行它们，杀毒软件也会在这里删除它们；`[]` 表示全部保存）；大于 `attachments.max_size_mb` 的文件（`skipped_size`；0 表示不限）。没有保存的附件会连同名字和状态一起记录。Outlook 保存不了的附件记为 `error`；`sync -retry-failed` 会再试一次。
- **放哪里。** `<attachments.dir>\<MD5 的前两个字符>\<md5>.<类型>`：内容的 MD5（用来识别，不是安全措施）加类型（文件名的扩展名，小写；没有可用扩展名时为 `bin`，作为项目附加的邮件为 `msg`）。相同内容、不同类型是不同的文件。无论多少封邮件带有同一个文件，只保留一份；`message_attachment` 用 `uid` 把每封邮件链接到它，并保留邮件给它起的名字。
- **怎么写入。** Outlook 保存到 `<attachments.dir>\.tmp\<随机名>.part`；从这个文件计算 MD5；然后把它移到位（在同一个卷上，所以是原子的），除非那里已经有同名同大小的文件，那样就删掉暂存文件。被杀掉的运行会留下暂存文件，`maillens gc` 在一天后清理。同名但大小不同的文件是损坏的副本，会被替换。
- **何时算完成。** 一封邮件的记录和 `attachments_done_at` 在一个事务里写入。有附件而该列为 NULL 的邮件是"待处理"。被再次读取（`Upsert`）的邮件，只有在附件可能变了时才重新变为待处理：附件名列表不同，或大小变化超过 8 KB（阅读或标记邮件只让大小变化几百字节）。被中断的运行让其余的保持待处理；下一次运行接着做。其间消失的邮件保持原样，直到下一次扫描处理它。
- **分片。** `serve` 的一次运行最多花 `attachments.slice_minutes`（10）分钟保存附件：到时就停下，剩下的保持待处理，下一次运行在 15 秒后（而不是 `sync.interval_minutes` 后）开始，先去找新邮件。这样，对一个已经建满的索引（真实索引里有 13,752 封带附件的邮件）的第一次运行，不会让新邮件等上几个小时。`maillens sync` 不受限制。
- **磁盘空间。** 磁盘剩余空间低于 `attachments.min_free_mb` 时，保存会出错停止（每 20 封检查一次）。`maillens check` 会显示文件夹、剩余空间和被跳过的类型数。
- **数据库里存的是 uid，不是路径。** 每台提供搜索页的机器设置自己的 `attachments.dir`（本机文件夹，或保存附件那台机器的共享）。
- **打开。** 页面把文件交给提出请求的那个人用的程序，服务器绝不运行或转换文件：所有类型都可以下载（`application/octet-stream`，`attachment`）；PDF 在页面要求、并且文件开头确实像 PDF 时由浏览器显示；而 `web.office_open` 里 Excel、Word、PowerPoint 类型的文件会得到一个十分钟有效的链接（一个附件、一个人、保存在内存里的随机令牌），由 Office 不带会话去取，页面通过 `ms-excel:`、`ms-word:` 或 `ms-powerpoint:` 把它交给 Office（web.md 6.2）。默认的类型是 Dash 应用的列表，其中有可能带宏的类型。
- **清理（`maillens gc`）。** 没有任何 `message_attachment` 行引用、并且早于 `attachments.gc_min_age_hours`（24）的 `attachment` 行是孤儿；它的文件会被删除，先处理行（行只有在没人引用时才会删除，所以被邮件引用的文件绝不会被删）。邮件从索引中删除后会出现孤儿。`serve` 每隔 `attachments.gc_interval_hours`（24；0 表示交给命令）在一次同步之后运行清理。清理会取得同步的锁。一次要删除超过 100 个文件并且超过全部文件 25 % 时会被拒绝（`maillens gc -allow-mass-delete`）：那说明有邮件被误从索引里弄丢了。`-dry-run` 只计数。

### 邮件的排版和图片（内容阶段）

网页按 Outlook 里的样子显示邮件，所以索引会保存邮件的 HTML 和属于它的图片（`internal/engine/content.go`）。这是一个独立的阶段，在附件之后，从最新的开始，使用同样的时间片（`attachments.slice_minutes`），在运行被中断、使用 `-limit`、邮件中途消失、邮件读取失败这些情形下规则也相同（连续 10 封失败就结束本次运行的这一阶段；`serve` 中失败的邮件会在接下来 3 次运行里等待）。

- **保存什么。** Outlook 给出的 HTML（`message.body_html`；纯文本邮件为空）、邮件发给了谁（带姓名和地址，`message.recipients`：只用来显示，谁能看这封邮件仍由 `people` 决定），以及 HTML 的每个被某个附件回答的引用对应的一行 `message_inline`。HTML 超过 `sync.body_max_chars` 个字符的邮件不保存 HTML 和图片，只显示文字。
- **图片放哪里。** 在附件文件夹里，遵守第 6 节的规则：先暂存，按 MD5 和类型命名，无论多少封邮件带着它都只保存一份（一千封邮件都带的签名只是一个文件）。同样的限制也适用：`attachments.skip_types`、`attachments.max_size_mb`、剩余空间。没有保存的图片连同它的状态一起记录（`skipped_type`、`skipped_size`、`link`、`error`）。`maillens gc` 认识 `message_inline`：排版正在显示的文件绝不会被删除。
- **何时算完成。** `message.content_done_at` 与 HTML、收件人和图片在一个事务里一起设置。它为 NULL 时这封邮件就是待处理的。邮件被重新读取时（它的大小变了，给邮件加标记也会这样），会保留它的排版，只有邮件的文本变了，它才重新变成待处理。`sync -retry-failed` 会把有图片失败（`error`）的邮件重新放回待处理。
- **实测（2026-12-03，真实邮箱存储共 2,222 封邮件，写入临时 schema）。** 最新的 150 封：94 封有 HTML，32 封用 `cid:` 引用图片，其中每一封都至少找到了一张图片（84 张图片，全部保存），150 封都有可显示的收件人，而且每个收件人都有地址；150 封的排版（含图片）用了 14 秒（新增 64 个文件，20 MB）。

## 7. 删除与保护措施

启用 `sync.mirror_deletions`（默认开启）后，在 Outlook 中消失的邮件会从索引中删除，使索引与邮箱一致。这是同步里最危险的部分：如果某个存储不在了（被卸载的 `.pst`、Outlook 还在加载、某个文件夹读取失败），"扫描里没有"看起来与"已删除"一模一样。三项保护：

1. **扫描不完整。** 如果文件夹列表不完整，或任何文件夹扫描失败，本次运行不会从该存储删除任何东西。运行结果会说明并记录这一点。
2. **大批量删除。** 一次运行如果要删除超过 `sync.mass_delete_min` 封**并且**超过该存储 `sync.mass_delete_percent` 的邮件，会被拒绝（`maillens sync -allow-mass-delete` 可强制执行，并完整扫描每个文件夹）。默认值是 1000 封和 10 %。
3. **顺序。** 删除放在最后，在所有新邮件都已存储之后，所以被中断的运行不会丢失任何东西。

Outlook 打不开的存储根本不会被扫描，所以它的邮件不会被判断。被保护措施拦下的邮件，下一次运行会重新检查，因为那次运行不会移动水位线。关闭 `mirror_deletions` 后，同步永远不会删除任何东西，索引就成了存档。删除邮件不会删除它的附件文件（第 6 节）。

### 同一封邮件出现两次

一封邮件可能在索引里出现不止一次，成为各有自己 entry id 的几条记录：备份到 `.pst` 的邮件（两个存储），以及发件人发给一个自己也在其中的群组的邮件（"已发送邮件"，和它被投递到的文件夹：一个存储）。什么时候它们算同一封邮件，由 `internal/store/pg/duplicates.go` 定义，引擎和 `maillens dedupe` 用的是同一个定义。

- **匹配的依据。** Message-ID 相同、主题相同（`left(subject, 255)`：批量扫描在 255 个字符处截断，而索引里保存的是完整的主题）、正文也相同（报告里用 `md5(body)`，同步的询问里用 `body = $text`）。大小不参与：它在不同存储之间不一样，被移动过的项目也一样（第 5 节），发送的和投递的副本之间也不一样；送达时间也不参与：投递的那份比发送的那份晚（在一个真实邮箱的 10 对里是 0 到 81 秒），数据文件里的副本则保持原来的时间。正文使 Message-ID 可以放心地信任：把同一个 Message-ID 用在不同邮件上的发件人，不会让这些邮件被合并。没有 Message-ID 或没有送达时间的邮件，以及读取出错的邮件（不知道它的正文），没有匹配依据。
- **保留这封邮件的记录**是邮箱里的那条；没有的话，是最先到达的那条（`date_trunc('second', received_at)`：在"已发送邮件"里，那就是发出的那份，它有密送名单）；再没有区别的话，是 id 最小的那条（最先进入索引的）。邮箱是 Outlook 一定有的，它的未读状态就是主人的状态，"在 Outlook 中打开"不管数据文件怎样都能用。
- **保留邮件的那条记录必须是完整的。** 只有当保留这封邮件的记录没有读取错误、已经读了收件人（谁能看到一封邮件取决于它们），并且（不在邮箱里时）排版和附件也读过之后，副本才会被删除或被漏掉。邮箱里的记录可以等这些阶段，因为 Outlook 还有它；而 `.pst` 随时可能离开 Outlook，那时就再也读不到任何东西了。
- **在同步里**（`Engine.dropDuplicates` 和 `Writer.HeldElsewhere`，以及 `Engine.dropTwins` 和 `Writer.HeldAsTwin`）：计划做出之后，`.pst` 里的新项目（不包括已存储的、被移动的）按每批 1000 个，用 0.1.7 的严格依据（Message-ID、精确到秒的时间、主题）去询问，另一个存储里已经完整持有其邮件的，就从计划里漏掉，它们不会被读取，这也省下了大型备份要花的好几个小时。然后 `dropTwins` 看这个存储里每一个有 Message-ID 和时间的新项目，邮箱的也一样。`HeldAsTwin` 只按 Message-ID 和主题说出，其中哪些在索引里有一条完整的、按上面的顺序排在它们前面的记录（邮箱，然后是最先到达的，精确到秒；同一等级时已存储的记录排在项目前面，因为它的 id 更小）；计划则说出哪些有另一个 Message-ID 和主题相同、而且先到达的新项目。只有对这些项目才读出正文（`Source.Fetch`，像存储时那样按 `BodyMaxChars` 截断）并比较：与存储的正文在 SQL 里比较，与另一个新项目的正文在 Go 里比较。正文相同的项目被漏掉；同一封邮件有几个新项目时，先到达的那个被索引，与扫描的顺序无关。无法得到答案或读不出正文时，这些项目照常索引：索引里多一份副本只是添麻烦，缺一封邮件则是损失。每次完整扫描都会重新决定，所以当它被漏掉所依据的那条记录离开之后，这个项目就会被索引（计划是在这次运行的删除之前做出的，所以要等到这个文件夹的下一次完整扫描）。`sync.skip_duplicates` 把两者都关掉；关掉之后，`maillens dedupe` 的删除会在下一次完整扫描 Outlook 仍然持有的文件夹（邮箱、仍然打开的 `.pst`）时被撤销，因为被删除的行看起来就像新项目。
- **`maillens dedupe`**（`DB.Duplicates`）在一个事务（可重复读）里报告副本，加上 `-apply` 时删除它们；它持有同步的锁，受上面的保护措施约束（`sync.mass_delete_percent`、`sync.mass_delete_min`、`-allow-mass-delete`），并检查删除的数量是否等于数出来的数量。删除之前，副本的相关人会并入留下的那条记录的相关人（谁能看到一封邮件取决于并集："已发送邮件"里的副本有密送名单，投递的副本没有）。报告会数出：副本（每封邮件除一条记录外的所有记录）按存储分，其中有多少在保留这封邮件的记录所在的存储里（被投递了两次）；因为保留邮件的那条记录不完整而暂缓的副本；与另一封邮件共用 Message-ID、但主题或正文不同的邮件（差一点就匹配：把 Message-ID 重复使用的发件人；一个 Message-ID 上除第一封之外每多一封邮件数一次，不分存储）；以及没有 Message-ID 但看起来像副本的记录（发件人、时间和主题都相同：相似的）。附件记录随邮件一起删除（`ON DELETE CASCADE`）；文件留到 `maillens gc`，它会删除没有任何记录引用的文件。
- **代价。** 索引是 Outlook 的镜像：当保留一封邮件的那条记录离开邮箱时，它的行就被删除（本节），而已经被删除或被漏掉的副本要到下一次完整扫描才会来接替。副本所在的文件夹，对这封邮件来说不在索引里，所以限定在那个文件夹里的搜索找不到它；被删掉的投递副本的未读状态不会被计入（网页显示的是留下的那条记录的未读状态）。这是"留一份而不是两份"的选择，是为了真正删除行而做的；只把副本藏起来的列本可以保住它，但没有选这个办法。没有哪次同步会自己删除副本：同步绝不会去动已经存储的邮件，它只漏掉自己还没有的项目。

## 8. 一个 schema，一个邮箱

一个 schema 只属于一个邮箱，这样两个人（或两个账户）的邮件绝不会在搜索页上混在一起，一方的同步也绝不会删掉另一方的邮件。第一次同步把 schema 绑定到它所读取的 Outlook 的主邮箱（store key `mailbox:<名字>`，保存在 `mailbox` 表里）。绑定功能出现之前的 schema，属于它里面邮件所属的那个邮箱。之后每次运行在读取任何东西之前先检查：如果这个 Outlook 的主邮箱是另一个，运行会带着一条同时说出两者的错误停止，并建议一个 schema 名（`mb_<名字>`，例如 `mb_jane_doe_example_com`）；`maillens check` 说的是同样的话，`maillens status` 显示邮箱。这项检查不受 `-store` 影响：配置文件里的数据文件属于该配置文件所在的邮箱。要索引另一个邮箱，在另一份配置里使用另一个 schema（`postgres.schema`）；各 schema 可以放在同一个数据库里。

`outlook.stores` 里没有主邮箱时，就没有可绑定的邮箱：这时没有任何东西阻止另一个邮箱使用这个 schema，`check` 会给出警告。Outlook 里邮箱的显示名变了，store key 也会跟着变：旧 key 的邮件看起来像是消失了（大批量删除保护会拒绝），检查也会拒绝新名字；请改表里的 store key，或者使用新的 schema。

用 `maillens copyindex`（`internal/store/pg/copy.go`，README 的"把索引搬到另一个数据库或 schema"）可以把索引搬到另一个数据库或 schema，绑定也跟着一起搬：`mailbox` 表和其他表一起复制，所以同一个 Outlook 的下一次同步会从旧的停下的地方接着做。复制之前，它会在目标数据库里它能读的其他 schema 中找同一个邮箱（`mailbox` 表，或者绑定出现之前的 schema 里邮件的 store key），找到就拒绝：这时源多半是那个索引的副本（从生产库刷新过来的测试库），或者以前已经复制过。它只往新的或空的 schema 里复制，在一个事务里创建并填好（先跑本版本的迁移，再按 `copyOrder` 的顺序逐表 COPY，设置序列的位置，提交前清点每张表的行数），并在持有源 schema 的同步锁和通知锁的情况下用一个快照（`REPEATABLE READ`，只读）读取源。附件文件留在原来的文件夹里。

### 一个页面上的多个邮箱（登记表，0.2.9）

同一个数据库里多个邮箱的 schema 登记在登记表里（`maillens_registry.mailbox`，`internal/store/pg/registry.go`），每个 `serve` 和 `sync` 启动时为自己的邮箱写入：编号、schema、名字、所有者、模式、附件文件夹。开启登录的页面通过 `pg.Multi`（`multi.go`）读取所有邮箱：`access.Resolver` 给这个人在每个邮箱里一个范围（`model.Scope.Mailboxes`：所有者是全部，共享邮箱里是与自己相关的邮件，私有邮箱里什么也没有）；一次搜索是一条语句，读取各邮箱部分的并集，每部分用它自己的范围，并去掉排在前面的邮箱里也有、这个人也能看到的同一封邮件的副本（按 Message-ID 的 `NOT EXISTS`，加 `OFFSET 0` 让它保持每封邮件查一次索引）；一页的邮件通过合并各邮箱的时间索引选出，再按邮件和邮箱各用 id 查一次来描述（`LATERAL`）；邮件的 id 带着它所在邮箱的编号（`model.GlobalID`）。规则和局限：[mailboxes.md](mailboxes.md)。

### 单封分享的邮件（0.3.0）

一个分享是它所在邮箱索引里 `share` 表的一行（第 6 次迁移，`internal/store/pg/share.go`）：邮件 id、对象（`grantee`：小写地址或 `*`）、工号、时间；外键让它随邮件一起删除，`Duplicates` 把副本的分享转到保留下来的那封邮件上，`copyindex` 复制这张表。对象是范围的一部分：`access.Resolver` 给每个不是邮箱所有者的人他自己地址和"所有人"这两个对象（`model.Scope.Shared`、`model.ShareKeysOf`），但只对索引里有这张表的邮箱（`model.Mailbox.Shares`，看 schema 版本，不看登记表）。`scopeCond` 把它们变成 `m.id = ANY (ARRAY (SELECT message_id FROM <schema>.share WHERE grantee = ANY ($keys)))`，与 people 条件用 OR 连接：子查询不依赖行，所以是每条语句只读一次的 init plan，条件就是按 id 查找。每条查找、计数或打开邮件的语句都经过它，所以分享不需要单独的读取路径；同一封邮件的副本和邮箱的顺序都不变。一个结果是否已分享（对所有者：分享给了任何人；对其他人：分享给了他）只是描述一页时的一列（`sharedCol`），从不出现在并集里。页面先检查这个人拥有请求里每封邮件所在的邮箱、指定的地址有有效账号，然后把分享写进邮箱的索引（`Multi.Share`，一个请求里所有邮箱在一个事务里）；页面从不迁移别的索引。规则：[mailboxes.md](mailboxes.md) 第 5 节。

### 客户端（0.3.2）

客户端（[client.md](client.md)）原样复用引擎：`internal/client.Remote` 通过 HTTP 实现 `store.Writer`，网页一侧（`internal/ingest.Server`）在这个人 schema 的 `pg.DB` 上执行每个操作（在网页的连接上用 `DB.WithSchema`）。同步锁变成租约：只要请求带着租约（`X-MailLens-Lease`，客户端定时续约），网页就替客户端持有这个索引的 advisory lock；`ingest.LeaseTime` 没有使用就结束，同一个 schema 的新锁请求会立即结束过期的租约。引擎依赖的错误跨过网络后含义不变（`store.ErrLocked`、`ErrNotFound`、`*MailboxMismatch`）。附件走 `client.Files`（`engine.AttachmentFiles`）：Outlook 先存到本机的暂存文件夹，客户端按 MD5 命名，先问网页有没有（`HEAD`），没有再上传；网页会重新计算 MD5。schema（前缀加工号）、所有者（账号地址）和同步策略（网页自己的 `sync` 和 `attachments`）都由网页决定，不由客户端决定。窗口是客户端在 127.0.0.1 上提供的页面（密钥在 cookie 里，修改要带请求头，检查 Host），用 WebView2（`github.com/jchv/go-webview2`）显示，通知区域的图标在同一个线程上（`window_windows.go`）；`client -ui-only` 不显示窗口，只提供页面，供测试用。测试构建（`-tags e2efake`）从 JSON 文件读 Outlook（`internal/source/fake`）；发布版从不带这个标签。

**客户端的提醒和外观（0.3.3）。** 客户端自己运行 `hook.Notifier`，和它的同步并列，在同步第一次运行之后开始：由它的 Outlook 回答 `Watcher.Unread`，它的存储是 `client.noticeStore`，即通过网页的 `POST notice/{op}` 实现的 `store.Notices` 的四个方法，在提醒锁（`pg.LockNotices`）的租约下运行；这是单独一类租约，打不开同步的任何请求，同步的租约也打不开提醒的请求。提醒由 `internal/mailer` 用客户端的设置发送（`Notice.SMTP`，密码用 DPAPI 保护），或者由网页发送：这时这个存储同时是提醒程序的 `hook.Relay`，它交出的是邮件的编号，而不是正文；网页再从索引里读一次（`pg.DB.DueByID`：未读、尚无决定），去掉回到这里的提醒（`hook.IsNotice`），用 `hook.Compose` 写出提醒，通过它的 `smtp`（`clients.notices`）发送并记录，每个邮箱每小时最多 30 封。网页邮件服务器的失败带着钩子要据以行动的两个事实传到客户端（`ingest.Error` 的 `trouble`、`login` → `client.MailError`，它和 `mailer.Error` 一样有 `ServerTrouble` 和 `LoginRefused`）。窗口外观（主题、七档文字大小）保存在设置里，由程序在提供页面时写到 `<html>` 上（`UI.index`），因为页面的安全策略不允许内联脚本或样式。

**客户端的更新（0.3.5）。** 所有检查新版本的动作都由一个 goroutine（`App.updateLoop`）完成，所以同一时间只有一个下载：启动 10 秒后一次，之后在上次检查的 `Settings.UpdateMinutes` 分钟后，以及窗口要求时（`POST /api/update/check` → `App.CheckUpdate`）。一次检查先向网页要 `hello`，网页更新时由 `updater.check` 下载并核对程序。自动更新打开时，它在两次同步之间换上（`runner.idle`），没有同步在运行时马上换上；填 0 分钟时只有 `POST /api/update`（"立即重启"）会换上。填 0 时这个循环仍每小时要一次 `hello`，因为窗口要显示网页提供什么。`LoadSettings` 在读文件之前先填默认值，所以没有 `update_minutes` 的文件得到默认值，只有文件里的 0 才表示关闭；`Choices.UpdateMinutes` 用指针也是这个原因。上次检查的结果在 `UpdateState` 里（`checked`、`page`、`check_error`），只保存在内存中。

### 整个邮箱的分享（0.3.1）

所有者把整个邮箱分享给的人，是登记表里 `mailbox_reader` 表的行（登记表第 2 次迁移，`internal/store/pg/registry.go` 和 `readers.go`），不在索引里：解析器本来每个请求都读登记表（通过 `Multi` 的 30 秒缓存，页面上的修改会清空它），所以不用查每个索引就知道他们，而且任何版本同步的邮箱都能分享。`access.Resolver` 给这样的人在这个邮箱里设上 `model.Scope.Whole`。`Whole` 不是 `All`：`All` 仍然是所有者（只有所有者能看的内容、索引的状态、分享、`Message.Own`、并集里的已读状态），`Whole` 只是让全部邮件通过（`Scope.SeesAll`，用在 `scopeCond`、`Scope.Nothing` 和结果的标签上）。这样，检查所有权时忘了 `Whole` 会偏向安全的一边，读取时忘了它只会显示得少。页面的缓存把这个范围记作 `w`（`scopeKey`）。"我的分享"页（`internal/web/readers.go`、`shares.go`、`static/shares.js`）分段列出分享（`Multi.SharedMails`、`SharedWithMe`，带对象、文字和偏移；`ShareCounts`；`UnshareAll`），每一段从这个人拥有的每个索引读出，再在 Go 里按最后一次分享的时间合并。

## 9. `serve` 的后台同步

`maillens serve` 打开页面，并且在 `sync.background`（默认开启）开启、没有 `-no-sync` 时，启动一个线程，在上一次运行结束后每隔 `sync.interval_minutes` 同步一次。`run` 是 `serve` 的旧名字。先打开端口，所以端口被占用时会立即报告。

开启 `update.enabled` 时（从 0.2.6 起），`serve` 作为一个 launcher 的子进程运行，launcher 在不关闭端口的情况下把它换到每个发布的版本；新程序要等 launcher 接受它之后，才启动这个线程和未读邮件通知，被替换的程序会先停掉它们，所以它们绝不会在两个进程里同时运行（[auto_update.md](auto_update.md)）。

- **Outlook 没在运行**（或运行在另一个权限级别）是正常状态：线程只记录一次（文字变了才再记录），页面显示"waiting for Outlook"，两分钟后再试。schema 属于另一个邮箱时也一样（"blocked"）。
- **连接。** `outlook.start_if_needed` 开启而且 Outlook 没在运行时，maillens 会启动它（没有窗口），并在 `serve` 运行期间一直保持连接，这样每个周期只花一次扫描的时间，而不是启动 Outlook 的时间。Outlook 随 `serve` 结束（Ctrl+C，关闭窗口）。人启动的 Outlook 只在运行期间连接。失败的运行会丢弃保持着的连接；下一次运行重新连接。被杀掉的 `serve` 会让无窗口的 Outlook 留下几分钟（测试中是 8 分钟），直到 Windows 发现它的客户端没了；带 `MAILLENS_TEST_OUTLOOK_QUIT=1` 运行 `go test`（`TestOutlookQuitHeadless`）可以让它退出。
- 附件文件夹的**清理**在成功的同步之后每隔 `attachments.gc_interval_hours` 运行一次。
- 邮件的**排版**（第 6 节）按同样的时间片读取，在附件之后；还有剩余时，下一次运行在 15 秒后开始。在读取之前，邮件只显示文字。
- 0.1.4 之前索引的邮件的**收件人**也按 `attachments.slice_minutes` 的时间片读取，在附件之前；还有剩余时，下一次运行在 15 秒后开始。在读完之前，邮箱主人之外的人看到的邮件比最终的少。失败过的邮件会等接下来的 3 次运行，这样几封永远失败的邮件就不会让每一次运行都停下来。
- **页面**显示状态（`syncing`、带上次运行时间的 `idle`、带原因的 `waiting for Outlook`、`not syncing here`）、附件文件数和还没处理完的邮件数，以及收件人或排版尚未读取的邮件数（只给邮箱主人看）。
- `serve -no-sync`（或 `sync.background: false`）只提供页面，不需要 Outlook：用于只搜索的机器。`maillens sync` 运行一次，可以在 `serve` 同步时运行：它们取同一把锁，后到的会说明这一点。

### 未读邮件通知（`internal/hook`）

`hooks.unread_notify`（默认关闭）把收件箱里一直没读的邮件列在一封发到另一个地址的邮件里，用于没有人在电脑前的时候。它在 `serve` 里与同步并排运行，并且只在这个进程做同步时才运行（`-no-sync` 时不运行，`sync.background` 关闭时也不运行）：它需要索引保持最新，需要这台电脑的 Outlook，而同一个数据库上的第二个进程不能为同一封邮件再通知一次。`maillens hook -test` 通过 `smtp` 的服务器发一封测试邮件（不需要数据库和 Outlook；通知关闭时也能用），`maillens hook -dry-run` 做一次检查，不发送也不记录任何东西，只打印数量（试运行的 notifier 根本没有被交给邮件服务器，所以它发不出去；它的数据库部分在缺少迁移 5 时会先应用它，`serve` 也是这样）。

- **一次检查**（`hook.Notifier.Tick`，每分钟一次）先取这个 hook 的锁（会话级的咨询锁，`LockNotices`：同时在检查的另一个进程就不管了），记录以前没能记录下来的决定，如果最近一小时已经发出 30 次通知就停下（`MaxNoticesPerHour`），然后向索引要（`UnreadDue`，在全部邮件的范围内：任何其他范围都会被 `store.ErrOwnerOnly` 拒绝）符合下面条件的邮件：未读、在主邮箱的收件箱里、至少在 `after_minutes` 之前收到（这个界限包含在内）且在 `max_age_minutes` 之内收到、并且这个 hook 还没有对它作出决定，按时间从旧到新，最多 20 封。从数据库里只读取正文的前 `body_chars` 个字符（`left(body, n)`，读的是它的四倍，这样被压缩掉的空白不会让摘要变短）。
- **收件箱**不是文件夹的名字（中文版 Outlook 里叫"收件箱"），而是 Outlook 报告的主邮箱的默认文件夹（`Store.GetDefaultFolder`、`olFolderInbox`），写成索引保存它的形式：存储键，以及它的 `FolderPath` 经 `RelFolderPath` 处理之后的路径，扫描就是这样给每个文件夹命名的。第一次检查时去问，之后每 30 分钟再问一次；某次查找失败时沿用已知的那个。收件箱的子文件夹不是收件箱。`outlook.stores` 里没有主邮箱的设置，启动时就会被拒绝。
- **每一封将要通知的邮件，都要向 Outlook 再问一次**（`Watcher.Unread`）：索引只和上一次同步一样新，而在电脑前已经读过的邮件不能发出去。它像扫描一样读邮件项的 `PR_MESSAGE_FLAGS`，读不到标志时读邮件项的 `UnRead` 属性；不打开窗口，也不改动任何东西。已读的邮件，或已不在的邮件（被移动或删除：被移动的邮件有新的 entry id），被记为 `read` 或 `gone`，不再去问。Outlook 没在运行不算错误：这次检查说"等待"（文字不变就只记录一次），什么也不发，邮件等到太旧为止。每次检查一个连接，用完就关，hook 绝不会去启动 Outlook，而且只在有东西要问时才连（索引里有到期的邮件，或者要再问一次收件箱）。连接的方式和 `check` 一样（`GetActiveObject`），所以连到的是人启动的 Outlook，而不是由 `outlook.start_if_needed` 启动的没有窗口的那个（AGENTS.md 10.1）：那时通知就像 Outlook 没在运行一样等待。
- **不必问 Outlook 就排除的**（`skipped`）：只有通知自己（`IsNotice`）：主题里含有通知主题的项目，不管前面加了什么。一封回到这里的通知（另一个地址转发到了这个邮箱、自动答复，或者通知没能送达）不能变成关于通知的通知。其他未读的都通知，不管是谁发的，也不管是哪种类型（0.3.4，[adr/0002](adr/0002-every-unread-mail-is-told-about.md)）。到 0.3.3 为止，来自通知发往的地址、`smtp.from`、`auth.owner_email` 和账号自己的邮件都被排除（到 0.2.3 为止还有 `smtp.user`），这让每个用同一地址发信的程序的邮件都没有通知。现在这些地址只是不写进日志（`Settings.Hide`）。
- **一次通知，一封邮件**（`hook.Compose`）：仍未读的那些邮件放进一封纯文本邮件，对每一封列出时间、发件人、主题和正文的开头。这封邮件的主题行只是一个数字，没有邮件里写的任何东西。来自邮件的文字每项占一行：控制字符、行分隔符和段分隔符，以及会改变文字顺序的字符，都变成空格，超过 300（主题）、120（姓名）、200（地址）或 `body_chars` 个字符的部分被截断。没有 HTML，没有图片，没有附件，连附件的名字也没有。
- **发送**（`internal/mailer`）：标准库（`net/smtp`、`crypto/tls`、`mime`）。`starttls` 在登录或发邮件之前先把连接升级成加密的，不提供它的服务器不会被明文使用；`tls` 从第一个字节起就加密；`none` 用于主人自己网络里没有加密的服务器。登录用 PLAIN，PLAIN 没有提供时用 LOGIN；两者都由程序自己实现（`plainAuth`、`loginAuth`），这样关于口令的决定权在程序手里，而不在标准库手里（标准库只按名字认得这台电脑）。口令走加密的连接；`none` 时以明文发送，而且只发给本机或私有网络的地址，不发给别的地址（回环、私有、链路本地、100.64.0.0/10；写成 IPv6 的 IPv4 地址按 IPv4 地址算）。判断依据是连接实际的远端地址（`remoteOnOwnNetwork`），绝不是 `smtp.host` 里的名字（名字可以指向任何地方）；这个决定在 `send` 里只做一次，交给两种登录（`clearOK`），它们在写出口令的第一个字节之前就拒绝，错误信息会说明口令没有发出。不支持 NTLM 或 Kerberos。整个对话有一分钟的期限。正文用 base64，所以没有很长的行，其中也不可能出现数据的结束，含有换行的头部值会被拒绝。mailer 的错误带着阶段和应答的代码（`smtp to failed: the server answered 550 5.1.1`），不带应答的任何内容（应答里通常会重复地址）；hook 在记录任何错误文字之前，也会把它知道的地址从中拿掉。邮件带有 `Auto-Submitted: auto-generated` 和 `X-MailLens-Notice: unread`。
- **决定**保存在 `hook_notice` 里：每个 hook 和每封邮件一行，有结果（`sent`、`read`、`gone`、`skipped`、`failed`），发出的通知还有它的编号（`batch`），最近一小时的通知就是这样数出来的。有了结果的邮件不会再成为候选，所以重启不会重复通知，一封邮件最多被通知一次。服务器收下通知之后才记录；记录不能做时，通知会在进程里被记住，并在下一次检查开始时记录，如果那时还是做不到，这次检查就在问任何别的东西之前结束（数据库挂了也不会让同一封邮件被通知两次）。服务器收下邮件和记录之间如果崩溃，可能再通知一次：这是不丢邮件的代价。
- **失败。** 一次发送失败意味着什么，由它对服务器的说明来决定（`mailer.Error.ServerTrouble`）：没有人应答、连接不能加密、问候、登录、发件人或收件人被拒绝、服务器给出临时性的应答，或者发送正文时连接断了。这是服务器或设置的问题，不是这些邮件的问题：不消耗尝试，也不放弃任何邮件，邮件留着，下一次检查再发，只要它们还比 `max_age_minutes` 新（更旧的邮件永远不会被通知：要么在时间窗口内通知，要么就不通知）。只有服务器对正文本身的永久拒绝（对数据的 5xx 应答），或者不能确认是服务器问题的错误（安全的默认：一个永远重复的失败必须有个了结），才算数：一封邮件的通知这样失败 3 次（`MaxAttempts`），或者 Outlook 在能回答别的邮件的同时有三次回答不了这一封，就会被放弃（`failed`），日志说明有几封，绝不说是哪几封。当 Outlook 一封都回答不了时（连续三个问题都失败，一个也没回答上）不消耗任何一次尝试：问题出在 Outlook，不在邮件。服务器永久拒绝的登录（对它的 5xx 应答，`mailer.Error.LoginRefused`）会让服务器被搁置 `LoginRetryEvery`（30 分钟），因为同一个用户名和口令只会再被拒绝一次，而每分钟一次可能把账号锁住，或者让这个地址被封。这个等待只在内存里，所以重新启动进程会立刻再试；它只搁置发送：Outlook 对邮件怎么说仍然会去看，所以期间被读过的邮件仍然会被记录为已读。日志在故障开始和它的文字变化时警告，中间的检查只安静地记一笔（到 0.2.2 为止，检查返回的失败在每次检查时都被警告一次）。
- **限制。** 一封邮件要等同步把它放进索引之后才会被发现。等待的时间从邮件被收到的时刻算起，而不是从它被索引的时刻算起，所以只有当同步发现邮件的时间比 `after_minutes` 更晚时，通知才会晚：同步大约每隔 `sync.interval_minutes`（默认 10，从上一次运行结束算起）找一次新邮件，而很长的一次运行（第一次完整扫描，或者按 `attachments.slice_minutes` 的时间片进行的附件和排版阶段）会让它更晚。用默认值时，通知通常在邮件收到之后 10 到 12 分钟到来；`after_minutes` 很小时，把这个间隔调小（2 或 3）。邮件到达时 Outlook 是关着的，被看到时已经超过 `max_age_minutes` 的，永远不会被通知。对 Outlook 的调用不能被打断，所以卡住的 Outlook 会拖住这些检查（`serve` 停止时最多等这个线程 15 秒）。

## 10. 搜索

查询由 PostgreSQL 的 `websearch_to_tsquery('english', ...)` 解析：多个词按 AND 组合，支持 `"短语"`、`a OR b`、`-排除词`。`english` 配置会做词干化（attached、attaching、attach），并且**丢弃停用词**：只由 "the"、"after" 这类词组成的查询什么也找不到，网页会提示。

三种形态（`internal/store/pg/search.go`）：

- **按相关度（有查询时的默认）。** 对最新的 `search.max_candidates` 个匹配（默认 5000）用 `ts_rank_cd` 排序，因为排序需要每个候选项完整的 `tsvector`。结果被截断时，网页和 `maillens search` 会说明。
- **最新的在前。** 直接用日期索引分页，不受限制。
- **无查询。** 符合过滤条件的最新邮件。

**分页和结果的数量。** 一页是从 `OFFSET` 开始的 `Limit + 1` 行；多出的那一行说明后面是否还有一页（`HasMore`）。`SearchResult.Total` 是这次搜索一共有多少封邮件：页面据此计算页数（`/api/search` 的 `pages`），并按页码跳转到某一页。页面自己能说出这个数字时就取自页面，只有说不出时才用一条单独的语句去数（`DB.totalOf`、`buildCountSQL`）：什么也没找到的搜索，总数是 0；包含结果末尾的那一页（没有 `HasMore`）是 `offset + hits`；按相关度搜索的每一行都带着它排过序的候选项数量（`candidates`）。这条语句只在后面还有一页、或者这一页超出了末尾时才运行（旧地址，或者邮件在这期间被删除了），也就是每一次有多于一页的搜索，而不是大量一页就放得下的搜索。它是搜索的那些条件，没有别的（`searchWhere`，与搜索语句共用，范围排在最前），再加 `count(*)`，按相关度的搜索在里面还有一个 `search.max_candidates` 的 `LIMIT`：排序最多只包含这么多，所以按相关度搜索的总数就是排过序的那些（`Truncated` 说明它被截断了，页面显示 `5,000+`），它的最后一页就是排序结果的最后一页；按日期搜索没有截断。网页层用它送出的那一页来纠正这些数字（`pagesOf`）：页面和计数是两条语句，同步可能在两者之间加入邮件，所以有结果的页就是存在的，后面还有内容的页就不是最后一页，超出末尾的页（它没有行，页面上没有任何东西说明结果到哪里为止）的页数取自计数。地址里的页码最大为 20,000（`maxPage`，一个合理性上限：每页 50 封时一百万封邮件），这样本程序任何索引的最后一页都能到达。

每一次查询、计数和文件夹列表都限制在提问者的**范围**之内（第 12 节和 [web.md](web.md) 第 4 节）：邮箱主人是全部邮件；其他人是 `people` 里有他们地址的邮件（`people && $n::text[]`，用 GIN 索引）；没有邮箱地址的人什么也没有，也不会去查数据库。只有是地址的文本（`model.ValidAddress`：一个 `@`、两边都有内容，不含空格、控制字符、逗号、分号、尖括号、引号或反斜杠）才会放进数组，没有这样的地址的范围是 `FALSE`。相关度排序的候选项是在范围之内取的，所以一个人看不到的东西绝不会影响显示给他的内容。整个索引的状态（`Status`）同样带着范围，并拒绝全部邮件之外的任何范围（`store.ErrOwnerOnly`），所以"它只给邮箱主人"这条规则不只靠页面。

过滤：发件人（姓名或地址的一部分，不区分大小写）、收到日期的起止（包含结束那天）、文件夹（该文件夹及其下的所有文件夹；自 0.1.5 起页面不再提供它，`maillens search -folder` 和 `/api/search` 的 `folder` 参数仍然可用）、仅含附件（有附件的邮件）、仅未读（`SearchParams.Unread`、`m.unread`；页面只让邮箱所有者使用它）。摘要来自 `ts_headline`；匹配处被包在控制字符里，网页在转义其余所有内容之后把它们换成 `<mark>`。

一个人在邮件里是什么身份（`SearchParams.Me`、`Hit.Role`）：页面在每条结果上标出登录的人在这封邮件里的身份。`search.go` 里的 `roleCol` 是对结果这一页做的一个 `CASE`（先选定这一页再去描述：三种查询都先取 id 再描述，所以偏移量不会为它付出代价）：先是发件人（`lower(sender_email) = ANY(me)`），再是收件人、抄送和密送，取自为显示而保存的 JSON 形式的收件人（`k` 为 1、2、3，`lower(a)`；密送名单还取自 `bcc_addrs`），然后当 `people` 里有这个地址、而没有任何东西说明身份时是 `named`（JSON 在内容阶段读过这封邮件之前是空的）。第一个成立的算数，所以发给自己的邮件算发件人的。`me` 是提问者账号的地址，用规范形式（`api.go`、`meOf`）：不会去找别人的地址，它不决定这个人能看到什么（那是范围的事），账号没有有效地址的人完全没有身份标记。没有登录的页面没有账号，所以也没有标记。

## 11. 网页

`internal/web` 提供页面（`/` 搜索页、`/login`、`/help` 使用手册）、`/static/*`、只读的 JSON 接口和附件下载：`/api/search`、`/api/message/{id}`（带 `attachment_files`：位置、名字、大小、状态，以及这台机器的附件文件夹里有的文件的 `url`；邮件里的人用 `sender`、`to_list`、`cc_list` 和 `bcc_list` 给出，各带姓名、地址和用来找头像的工号；索引里有排版时还有 `html_url`）、`/api/message/{id}/html`（邮件在 Outlook 中的样子，一个供单独框架显示的文档，用 `?theme=dark` 得到适合深色页面的版本：第 12 节）、`POST /api/message/{id}/open`（在这台电脑的 Outlook 里打开邮件）、`POST /api/message/{id}/attachment/{pos}/office` 和 `GET /office/{token}/{name}`（给 Office 的链接，不需要会话：令牌就是许可）、`/api/status`（对邮箱主人带附件、邮箱、尚未读取的收件人和后台同步的状态，对其他人只说明他们能看到多少封邮件；同步状态是实时的，其余按范围分别缓存 30 秒）、`/api/folders`（按范围分别缓存 5 分钟）和 `/attachment/{id}/{position}`；有登录时还有 `/lang`（语言）和 `/auth/*`（登录、退出、Windows 登录）。这一切都在 `web.base_path` 之下。除登录页、静态文件和语言切换之外，每个处理函数都被 `guarded` 包着：有 `auth.enabled` 时，它把已登录的人（`access.Principal`，带着他的范围）放进请求，并拒绝其他所有人（页面重定向到登录页，接口回答 401）；没有时，这个人就是邮箱主人，并且只应答回环名称。处理函数自己绝不构造读取的范围，没有人的请求会被拒绝（默认拒绝）。先打开端口再公布地址，并且先于第一次同步，这样端口被占用时会立即报告。页面没有内联脚本和样式（Content-Security-Policy 禁止：给脚本用的文字放在 `<script type="application/json">` 块里），除服务器已转义的摘要之外，所有内容都用 `textContent` 构建。页头显示标志（同一幅图画的两个 `<img>` 元素，`/static/logo.svg` 和 `/static/logo-dark.svg`，样式表显示适合当前主题的那一个），标签页图标是 `/static/favicon.svg`：它们是普通图形，是同源的图像，颜色写在属性里（图像里的样式表会被策略拦截），所以策略允许（见 [logo.md](logo.md)）。同一个图标还作为 Windows 资源链接进了 `maillens.exe`（`cmd/maillens/icon_windows_amd64.syso`，由 `scripts/genicon` 写出）。

附件以下载方式发送，浏览器不会显示它，除非页面要求显示 PDF（`?inline=1`，web.md 6.2）：`Content-Type: application/octet-stream`，`Content-Disposition: attachment`，文件名已处理成适合放进响应头（去掉控制字符，替换路径字符；其他文字的名字按 RFC 2231 编码），`nosniff`，`no-store`。文件通过数据库里的 uid 找到，uid 只接受 `<32 位十六进制>.<类型>` 的形式，所以无法用请求构造出路径。附件没有保存、或它的文件不在这台机器的文件夹里时，请求返回 404（并说明原因）；对这个人不该看到的邮件，回答与不存在的邮件完全一样。支持 Range。

"在 Outlook 中打开"是程序的一个调用，而不是链接：`outlook:<entry id>` 需要一个 Outlook 自己不会注册的协议（这个项目所用的电脑没有，所以按钮什么也不做）。程序连接正在运行的 Outlook，按 entry id 和存储取出项目，再显示它（`Show`）。它只给邮箱主人、在运行程序的那台电脑上，因为窗口是在那块屏幕上打开的；这个调用需要页面自己脚本的请求头，对其他人一律拒绝。批量扫描（表）给出的 entry id 和项目自己报告的不是同一种形式（测试中分别是 48 和 140 个十六进制字符），但 `GetItemFromID` 接受它。被移动过的邮件在下次同步之前有的是新 entry id，数据文件没有在 Outlook 中打开的 `.pst` 里的邮件显示不了；页面会说明是哪种情况。

结果里的标记和给查看面板让出的位置（`search.js`、`search.css`、`shell.css`）。这一页至少有一条结果有身份时（`.ml-results.has-roles`），每条结果有一个单独成列的圆形标记：向外和向内的箭头来自图标集（`icons.svg`，`arrow-out` 和 `arrow-in`，由 `mailLens.icon` 画出），**抄送**和**密送**是页面语言里的字，颜色是 `--role-*`（两种主题下都是白色压在这些颜色上）。打开的邮件的详情上方有同样的标记，它就是被点击的那条结果的标记。查看面板是 `position: fixed`，在右侧，宽 820 像素；窗口宽 1,600 像素以上时，它打开期间 `body.has-viewer` 让装着搜索框和列表的舞台有 `padding-right: 820px`（剩下 250 到 310 像素的一栏和至少 470 像素的列表），于是在剩下的空间里居中的页面，在有空位时向左移动那一半，没有空位时变窄，类去掉后再移回来。这个内边距带动画（`prefers-reduced-motion` 把它关掉）。窗口更窄时，面板和以前一样盖住右侧：1,600 像素以下容不下两者。

## 12. 安全与隐私

- 邮件文本绝不离开本机，只有一个默认关闭的例外：未读邮件通知（第 9 节，`hooks.unread_notify`，见下）。没有登录也没有通知时，除数据库连接外没有其他网络调用，更没有访问互联网。有登录时，登录会与 Dash 应用（人输入的账号和口令，没有任何邮件内容）、Windows 单点登录服务（查询某个令牌的结果）、Redis（会话）以及账号所在的 PostgreSQL 数据库（只读；从不读它的口令列）通信。
- 没有 `auth.enabled` 时，`web.listen` 必须是回环地址（启动时校验），并且只有 `Host` 头是回环名称的请求才会被应答（别的网站把自己的域名解析到 127.0.0.1 的网页会被拒绝）。有 `auth.enabled` 时，页面可以在终结 TLS 的反向代理后面监听任意地址：每个页面和调用都需要会话，`web.allowed_hosts` 限制名称，会话是放在 `HttpOnly`、`SameSite=Lax` 的 Cookie（HTTPS 下带 `Secure`）里的随机 32 字节标识，登录失败按地址和按账号限制次数，登录相关的路由需要 `X-Requested-With` 头并拒绝跨站的请求（不是带主机的 http(s) 地址的 `Origin`，例如 `null`，也包括在内）。登录之后要去的地址，按文字写法和按浏览器的理解都要检查（`%2e%2e`），Host 头按严格的方式解读（`auth.HostOf`），向 Dash API 和单点登录服务发请求时不跟随重定向（口令会跟着去），单点登录服务发来的内容只当作数据读成最多 10,000 个值。再次登录会结束浏览器原来持有的会话。两种情况下页面都只读（登录相关的路由是仅有的 POST），不设置 CORS 头，并发送 `Cache-Control: no-store`、`nosniff`、严格的 Content-Security-Policy、`Referrer-Policy: no-referrer` 和 `X-Frame-Options: DENY`。
- **谁能看哪些邮件只在一个地方决定**（`access.Resolver`，每个请求一次，依据账号在表里最新的一行；表的内容会被记住 60 秒），并且**由存储的每一个读取在 SQL 里应用**。结果是默认拒绝：没有人、没有地址、账号未启用、账号表读不出来，都意味着看不到邮件。范围之外的邮件得到的回答，与不存在的邮件完全一样。密送名单、"在 Outlook 中打开"、索引的状态和总数只给邮箱主人。账号表里不是地址的内容（占位符）视为没有地址。见 [web.md](web.md) 第 4 节。
- **邮件的 HTML 是别人写的标记，却显示在页面里。** 这是唯一把陌生人写的文字当作标记显示的地方，所以有两道墙，两者的测试都会运行。（1）`internal/mailhtml` 只是清理：用自己的词法分析器读取 HTML 再写出来，保留让邮件好看的标签和属性，去掉一切能运行或能加载的东西（脚本、框架、表单、事件属性、`javascript:` 和其他地址、会加载的样式、`@import`、`expression()`）；网页地址变成普通链接，在新标签页中以 `noopener noreferrer` 打开；不加载其他网站的图片；SVG 绝不算图片（图片按内容识别：PNG、JPEG、GIF、WebP、BMP）；去掉内容之后剩下的文字会被转义，使任何东西都无法拼成标签（由模糊测试发现，见 `FuzzRender`）。（2）文档由 `/api/message/{id}/html` 提供，带它自己的策略：`default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`，并显示在带 `sandbox` 属性的 `iframe` 里（没有 `allow-scripts`，没有 `allow-same-origin`）：无论邮件里有什么，浏览器都会拦住每个脚本和每个请求；文档有自己独立的来源，够不到本页面、它的 cookie 和它的 API。正因为是这样的来源，邮件的图片是以 `data:` 地址放进文档的（框架为取本站的图片发出的请求不带 cookie，会被拒绝）。访问规则与邮件相同（范围之外的邮件找不到），文档不缓存，程序的其他每个响应仍然带 `frame-ancestors 'none'` 和 `X-Frame-Options: DENY`。见 [web.md](web.md) 第 6 节。
- **给 Office 的链接是一种权限，并且尽量缩小。** Office 没有会话，所以页面先去要一个链接（`POST`，来自它自己的脚本，对象是这个人能看到的邮件），Office 出示令牌时就不需要会话了。令牌是保存在内存里的 32 个随机字节，十分钟有效，只对一个附件和一个人（他的工号）有效，里面没有任何可以读出或伪造的东西；使用时会再检查一次，所以账号被停用、或者邮件已经不是他的，链接就失效。只发送 `web.office_open` 里的类型，用它们自己的类型或者八位字节流（绝不是浏览器会显示的类型），带 `nosniff`、`no-store` 和 `default-src 'none'; sandbox`。同时最多存在 5,000 个链接。令牌在地址里，所以会出现在代理的日志里：短暂的有效期正是为此。文件原样发送；Office 是否用受保护的视图打开它取决于这台电脑的安全区域设置，而默认的类型包括可能带宏的类型。
- **邮件的深色版本**只改变颜色（`internal/mailhtml/dark.go`），发生在渲染器的清理之后、同样的墙之内：转换器读颜色的值，只写出 `#rrggbb` 或 `rgba()`，别无其他；渲染器的恶意输入表和模糊测试对深色文档也会运行。
- **未读邮件通知是邮件文本离开本机的唯一途径，并且被限制得很小。** 除非 `hooks.unread_notify.enabled`，它是关闭的；设置在程序启动时检查（一个地址、一个服务器、成对出现的用户名和口令）。它只发到设置里的那一个地址，只通过设置里的那个服务器，并且最多发出主邮箱收件箱里未读邮件的发件人、时间、主题和正文的前 `body_chars` 个字符（0：不带正文）：绝不带附件，绝不涉及 `.pst` 里或其他文件夹里的邮件，绝不涉及早于 `max_age_minutes` 的邮件，每封邮件只通知一次，每小时最多 30 次通知，通知发往和发出的那些地址的邮件不通知。邮件里写的东西不能给通知添加头部或一行。`smtp.password` 和其他机密一样是设置文件里的机密，邮件的地址、主题或正文绝不写进日志，也不放进错误里（`mailer.Error`、`hook.Notifier.clean`）。这是主人的决定：谁能读那个另一个邮箱，谁就能读到这些文字，`smtp` 的邮件服务器也看得到。邮件服务器口令的明文登录也是这样：主人决定，自己网络里没有 TLS 的服务器可以带口令使用，程序只把口令发给本机或私有网络的地址（第 9 节）；其他情况下，邮件服务器的口令都走加密的连接。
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

2026-12-03（版本 0.1.5，PostgreSQL 18.7 在同一台机器上；缓存的邮箱存储共 2,222 封邮件，其中 150 封之前已存储，写入临时 schema 和临时附件文件夹；对 Outlook 只读）：

| 项目 | 实测 |
|---|---|
| 5 个文件夹共 2,222 项的完整扫描 | 23 秒 |
| 读取 2,072 封未存储邮件的文本和收件人 | 2 分 57 秒（约每秒 12 封） |
| 248 封邮件的附件：274 个新文件共 749 MB，130 个已存在 | 21 秒 |
| 2,072 封邮件的排版和图片：565 个新图片文件共 93.5 MB，1,234 张图片已存在，没有失败 | 3 分 19 秒（约每秒 10 封） |
| 整个运行 | 7 分钟 |
| 没有新内容的第二次运行（5 个文件夹只看变化） | 0.45 秒 |
| 1,774 封邮件的 HTML（另有 448 封是纯文本） | 26 MB 文本，平均 15 KB，最大 1.7 MB；表 `message` 连同索引占 31 MB |
| 588 封邮件的 HTML 引用的图片 | 1,883 张在附件里找到并已保存；（全部 1,774 份文档中）有 3 个引用没有找到图片 |
| 从 PostgreSQL 读出全部 1,774 份文档、从文件夹读出图片并渲染（一项测试；页面对每封邮件要做的工作） | 23.5 秒，每份约 13 毫秒；127 份文档因图片而超过 1 MB，最大的 9.8 MB |

按每秒约 10 封计算，48,800 封邮件的索引做完排版阶段约需 80 分钟；这没有在大的 `.pst` 上测量过（0.1.1 里从共享读取比从缓存读取慢：每秒 55 到 90 封，缓存约 100 封）。

COM 一次只回答一个调用。完整扫描是没有水位线的版本每次运行都要付的代价：有大的 `.pst` 文件时是几分钟，期间 Outlook 一直忙于应答。只看变化的扫描、每个文件夹的条目数和保持着的连接，让什么都没发现的一次运行只花大约一秒。条目数变了的文件夹，以及每隔 `sync.full_scan_hours`，仍会完整扫描。未测量：大 `.pst` 的只看变化扫描，以及对 `.pst` 附件的第一次运行（测试时文件被别的进程占着；逻辑由使用临时 `.pst` 的测试覆盖）。

## 14. 限制

- 只支持经典版 Outlook（"新版 Outlook"没有 COM）。Outlook 必须在运行（或设置 `start_if_needed`）。
- 只支持主邮箱和已挂载的 `.pst` 文件。没有挂载到配置文件的 `.pst` 读不了；请在 Outlook 里挂载（文件 > 打开和导出 > 打开 Outlook 数据文件）。别的 Outlook 正打开着的共享上的 `.pst`，第二个 Outlook 打不开：这个存储会（带警告）被跳过，直到另一个放手。
- 在缓存 Exchange 模式下，Outlook 只提供已下载的邮件。早于脱机保留范围的邮件，或已移到联机存档的邮件，不会被索引。
- 英文全文检索。其他语言会保存和显示，但不做词干化，中日文也不会切分成词：句子里的中文或日文词语通常搜不到。
- 不索引附件内容（只有文件名）。哪些文件夹不读：见 [adr/0001](adr/0001-which-items-and-folders-are-read.md)。不是邮件的项目按文本显示，即使 Outlook 带排版显示它（例如会议请求）。作为项目附加的邮件，其中的附件在它的 `.msg` 文件里，不会单独保存。
- 隐藏附件（邮件正文里显示的图片）不保存也不列出。什么算隐藏由 Outlook 决定；maillens 在测试里没法造出一个（Outlook 保存时会重新计算这个标志），所以这条规则是读代码核对的，没有用专门做的邮件验证。
- 一个 schema 只放一个邮箱（第 8 节）。
- 在有登录的页面上，一个人只按 SMTP 地址与邮件对应：Outlook 从未解析成 SMTP 地址的收件人无法匹配，通讯组列表的成员不会被展开（只有列表自己的地址会匹配）。在 0.1.4 之前索引的邮件的收件人读完之前（第 5 节），邮箱主人之外的人看到的比最终的少；打不开邮件项的邮件，只有它的发件人和邮箱主人看得到。一个人的文件夹列表会显示含有他能看到的邮件的文件夹的名字。
- 有登录时，页面依赖账号表：读不出来时没有人（连邮箱主人也不行）能进来。读取真实 Exchange 邮箱里收件人的地址，以及这个阶段在大邮箱上要花多久，都没有验证过（[web.md](web.md) 第 9 节）。
- 邮件的文本按 Outlook 为它生成的纯文本建索引；HTML 只用来显示，不用来搜索。
- 邮件连同属于它的图片一起显示；邮件想从其他网站加载的图片绝不会加载（页面会说明）。HTML 超过 `sync.body_max_chars` 的邮件，或 Outlook 给不出 HTML 的邮件，只显示文字。邮件的图片依赖 `attachments.dir`：没有它，每封邮件都只显示文字。
- 未读状态是邮箱所有者在 Outlook 中的状态，只给所有者看。它跟随文件夹的下一次扫描（被阅读的邮件的修改时间预计会变；每隔 `sync.full_scan_hours` 的一次完整扫描是保险）。尚未对真正未读的邮件测量过。
- "在 Outlook 中打开"只在运行程序的那台电脑上对主人有效，要求 Outlook 以相同的权限级别在运行、邮件还在里面；窗口可能在浏览器后面打开。
- Excel、Word、PowerPoint 附件在读邮件的人那台电脑的 Office 里打开，需要一个 Office 能在浏览器所用的主机名之下访问到的链接；Office 是否用受保护的视图显示它、浏览器会问什么，这里不做决定。深色主题下的邮件改变的是颜色，不是图片：透明底上的黑色图片仍然是黑的（出路是"原始颜色"按钮）。
- 副本靠 Message-ID 加送达时间和主题来识别，所以没有 Message-ID 的邮件永远不会被去重（`maillens dedupe` 会把它们数出来）。Outlook 把邮件复制进 `.pst` 时，副本是否保留这三项，没有对着真实 Outlook 验证过。
- 第一次运行，以及 Outlook 缓存大量变化之后的运行，可能要花几个小时；对一个已经建满的索引第一次保存附件的运行也一样。
- 未读邮件通知（第 9 节）只认主邮箱的收件箱（不含它的子文件夹），和发现邮件的那次同步一样晚（`sync.interval_minutes`），Outlook 没在运行时什么也不发。它用带口令的 SMTP 或不登录的 SMTP；不支持 NTLM 和 Kerberos。它的已读状态来自 Outlook 的标志：`TestOutlookInboxAndReadStateOfTheRunningMailbox`（需要主动开启，只读，要用你正在运行的 Outlook）会查看收件箱和它最新几封邮件的已读状态，需要在真实邮箱上运行一次；SMTP 这一侧只对着假服务器试过，没有对着真实的试过。
