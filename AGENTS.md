# Project Engineering Instructions

These instructions apply to all AI-assisted development in this repository.

本说明适用于本代码仓库中的所有 AI 辅助开发工作。

---

# English

## 1. General Principles

Prefer correctness, maintainability and clarity over clever solutions. Keep changes focused on the requested task. Reuse the existing structure: Outlook is reached only through `internal/source`, the database only through `internal/store`, and the question who may see which mail only through `internal/access` (section 2), so the logic stays testable with fakes.

Do not claim that a task, test or verification was completed unless it was actually performed. If something could not be verified, say what and why.

## 2. Mail Data Is Private

The index holds the text of all of the user's mail.

- Mail text never leaves the machine, **with one exception that the owner decided on and that is off by default: the notice of unread mail** (`hooks.unread_notify`, `internal/hook`, `internal/mailer`, 10.33). It sends the sender, the time, the subject and the first `body_chars` characters of the text of the unread mail of the Inbox of the primary mailbox to the one address of the settings, through the SMTP server of the settings (`smtp`), and nothing else: never an attachment, an attachment name, HTML or a picture, never the mail of a `.pst` or of another folder, never to another address, never while `hooks.unread_notify.enabled` is false. The client (0.3.3, docs/client.md) runs the same notice for its person, switched on in its window: it is sent by the client through the mail server the person gives, or by the page through its `smtp` (`clients.notices`), which writes the notice itself from the index of that person's own mailbox (`ingest.noticeSend`) and sends it only to the one address the client names, at most 30 an hour; the page never sends a text that a client hands it. Keep it that narrow, and do not add a second path of the same kind without the owner's decision. The only other network traffic is that of the sign-in (when `auth.enabled`), and it carries no mail: the account and password a person types go to the Dash application (`auth.dash_api_url`) and nowhere else, the Windows sign-on service (`auth.sso_server`) is asked for the result of a token, the sessions are kept in Redis (`auth.redis`), and the accounts are read from their table (`auth.users`). Do not add other network calls, telemetry, cloud services or any other export of mail text.
- The web page only reads. Without `auth.enabled` it listens on a loopback address only (`config.checkLoopback`) and answers loopback host names only. With `auth.enabled` it may listen on another address behind a reverse proxy that ends TLS, and every page and API call needs a signed-in person: `web.guarded` puts `auth.RequirePage` or `auth.Require` in front of every handler. Do not weaken either rule, do not add a route that skips `guarded`, and do not add CORS headers.
- Who may see which mail is decided in one place. `access.Resolver` turns the session of a request into a `model.Scope`: all mail for the administrator (the active account whose address in the account table is `auth.owner_email`), the mail the person is part of (sender, To, Cc or Bcc, matched by e-mail address against `messages.people`) for everybody else, and nothing for a person without an address or when the account table cannot be read. Every read in `internal/store` takes the scope and applies it in SQL (search, message, attachments, folders, counts; the state of the index is refused to any scope but all mail, `store.ErrOwnerOnly`). A handler never builds a scope, and a message outside the scope gets the same 404 as one that does not exist. Do not add a read that takes no scope, and never match people by display name. The read state (`unread`) is the owner's: only the administrator is told which mail is unread (`unread` in the results and in a message) and may filter by it, and `unread=1` of anybody else is ignored. The Bcc list shown for a message (`recipientLists`) follows the same scope: the administrator sees every Bcc recipient, a person only their own address. On a page of the register of the database (several mailboxes, docs/mailboxes.md) the same is decided for every mailbox (`model.Scope.Mailboxes`): its owner (`owner_email` of its row) sees all of it, everybody else the mail they are part of when it is shared and nothing when it is private, and what only the owner gets of a message (the Bcc list, the read state, the reason it could not be read, Open in Outlook) follows the mailbox of that message (`Message.Own`, `asOwnerOf`); a cache of the page is keyed by the whole scope (`scopeKey`), never by "the administrator". From 0.3.0 the owner of a mailbox of the register can share single messages of it (docs/mailboxes.md, section 5): the shares are rows of the table `share` of its index, and they reach a person only as keys of their scope (`model.Scope.Shared`: their address and `*`, given by `access.Resolver` for a mailbox whose index has the table), which `scopeCond` turns into a condition like the people; never add a path that reads shares beside the scope. Only the owner of the mailbox of every message of a request shares or takes back (`Multi.Share` checks `Scope.Owns` for each), from the script of the page, a named address must have an active account, and a share counts in the caches of the page that made it at once (`seenKey`). Without a sign-in a page shows the mailbox of its own process only. The register keeps the mailboxes apart on the pages, not in the database: do not describe it as a protection against a person with the database account.
- The HTML of a mail is somebody else's markup, and the one place where such text is shown as markup. It is only ever shown as the separate document of `GET {base}/api/message/{id}/html` (a policy of its own: `default-src 'none'`, `img-src data:`, `frame-ancestors 'self'`, `sandbox allow-popups allow-popups-to-escape-sandbox`; the scope of the message applies), inside the one `<iframe sandbox>` of the search page, after `internal/mailhtml` cleaned it. The cleaning is hygiene, the wall is the policy and the sandbox. Never add `allow-scripts` or `allow-same-origin` to the sandbox, never loosen the policy, never load a picture of another website, never accept SVG as a picture, and never put the HTML of a mail into another page, into the JSON of the API or into a log (10.22).
- The table of accounts (`auth.users`, `T_USER_ALL` of the Dash application) is read only and its password column is never read. A password goes to the Dash application and nowhere else: it is not logged, not kept and not put in a session.
- Never write subjects, bodies, addresses (not even those of the signed-in person), attachment names or query strings to logs, error messages or test output. Counts, folder paths, error codes, the employee code (`ee`) of a person and the id of a message are fine.
- Tests use invented mail and invented people only (`example.com`). Never put real mail or real people into the repository, a test, a document or a commit message.
- Another agent that is asked for help (a review, a design, a piece of work) gets no mail, no configuration, no logs and no attachments: only a snapshot of files that could be committed to this repository (5.1).
- The attachment folder (`attachments.dir`) holds the files of the user's attachments, which are as private as the mail. It is never inside the repository (the example setting is empty), nothing but the web page hands the files out, only to a person who may see the message they belong to, as a download, as a PDF for the viewer of the browser (only when the file starts like one) or, for the Excel, Word and PowerPoint types, through a link of ten minutes for one attachment and one person that Office presents without a session (web.md 6.2); nothing in this program opens, runs, converts or sends them anywhere else.

## 3. Configuration and Secrets

Do not hard-code credentials, hosts, ports, paths or addresses. Settings come from `config\maillens.json` (git-ignored; only `config\maillens.example.json` is tracked). The database password may be given in the environment variable `MAILLENS_PG_PASSWORD`. Keys of the config file that this version does not know are ignored, not refused, and named (a `WARN` row of `maillens check`, a warning in the log of a command), so that the file of a newer version still starts an older one after a rollback, and a misspelt key is still seen; a known key with a wrong value is an error. Do not make the decoding strict again (`DisallowUnknownFields`): 0.2.4 and earlier refuse a key they do not know, and api 0.3.4 refused an `api.json` with a key of 0.3.5, so settings could not be copied before an update (2026-12-13). All settings are in that file and never in a database, including the `auth` section and its secrets (the salts of the Dash API and of the sign-on service, the passwords of the account database and of Redis) and the `smtp` section with the password of the mail server; the example file leaves them empty (and the notice of unread mail off).

## 4. Database

- Use parameterised queries. Only the schema name is put into a statement, and only after it matched `^[a-z_][a-z0-9_]{0,62}$` and was quoted (`DB.q`).
- Schema changes are new entries at the end of `migrations` in `internal/store/pg/migrate.go`; never edit an entry that was released. Each must leave the previous version working: during an automatic update the previous program serves on the migrated schema for a moment, and after a way back for good (add tables and columns; do not drop, rename or narrow what the previous version uses). An older program on a newer schema applies nothing and runs.
- Do not run destructive statements against a database that is not a scratch database. The integration tests create and drop the schema `maillens_it`; point `MAILLENS_TEST_PG` only at a scratch PostgreSQL.
- Deleting from the index is guarded (section 7 of `docs/design.md`): keep the safeguards when changing the sync. The watermarks of a folder are only moved by a run that saw and applied everything (section 5).
- Only two things remove a stored message: the mirroring of a sync (behind its safeguards) and `maillens dedupe -apply` (a report first, the same safeguard, the lock of the sync, one transaction, and only a copy of a mail that another message holds completely: "The same mail twice" in `docs/design.md`). Do not add a third without the same care, and do not make either run by itself: a sync never touches what it has stored already (leaving out an item that it does not hold yet, `Engine.dropDuplicates` and `Engine.dropTwins`, is not removing).
- One schema holds one mailbox (section 8 of `docs/design.md`): keep the check (`BindMailbox`) in front of every sync.
- `maillens copyindex` (`internal/store/pg/copy.go`) copies an index into another database or schema: a report first, `-apply` only into a new or empty schema, the target created and filled in one transaction, the source read in one snapshot under the locks of its sync and its notices and never changed, and a refusal when the target database already holds the same mailbox (10.35). A migration that adds a table adds it to `copyOrder` too (`TestCopyOrderNamesEveryTable` fails until it does).

## 5. Testing and Verification

Verify in proportion to the risk: unit tests, then the PostgreSQL tests against a scratch server, then a manual run.

- The sync logic (`internal/engine`) is tested with a fake source and a fake database. Add a test for every rule you change, in particular for anything that can delete.
- The SQL is tested against a real PostgreSQL (`MAILLENS_TEST_PG`). A statement that was not run against a server is not verified. The tests of `internal/store/pg`, `internal/web` and `cmd/maillens` share the register of the scratch database (`maillens_registry`, which each creates and drops): run them one package at a time (`go test -p 1 ./...`, which `scripts\build.ps1` does when `MAILLENS_TEST_PG` is set), never two runs at once.
- The rules of access (`internal/access`, the scope in `internal/store/pg`, the guards in `internal/web` and `internal/auth`) are tested for the whole matrix: nobody signed in, the administrator, a person, a person without an address, a deactivated account, an account table that cannot be read; for every kind of request (page, search, message, attachment, folders, status). Change them only together with a test that fails without the change. For a page of the register the matrix runs per mailbox, against a real PostgreSQL (`internal/store/pg/multi_test.go`, `internal/web/register_test.go`): the owner, a shared and a private mailbox, a person who owns one mailbox and is part of mail of another, a mail in two mailboxes (and a copy the person may not see in the first), the read state, the mode that only its owner may change, the status and its cache, the attachment folder of each mailbox, Open in Outlook only for the mailbox of the process. The shares run the same way (`internal/store/pg/share_test.go`, `internal/web/shares_test.go`): a message shared with one person, with somebody else, with everybody (an account without an address included), a share in a private and in a shared mailbox, a share that only the owner of the mailbox of every message of a request may make or take back, a mail in two mailboxes with a share, an index without the table of the shares, and the caches of the page after a share.
- The renderer of mail HTML (`internal/mailhtml`) is tested with hostile and odd input and by fuzzing (`go test -fuzz FuzzRender ./internal/mailhtml`). A rule that is changed needs a case in `TestWhatCanRunIsTakenOut` (or a test of its own), and `problemsIn`, the check of every rendered document, must stay at least as strict as the rules. Real mail may be used for this only in a scratch schema and a scratch attachment folder, and only counts are reported.
- The COM adapter (`internal/source/outlook`) can only be exercised against a running Outlook at the same privilege level; the pure parts (`convert.go`) are unit tested. Say clearly what was run against a real Outlook and what was not.
- Code that writes to Outlook (creating, moving, deleting mail) exists only in `internal/source/outlook/*_windows_test.go`, behind `MAILLENS_TEST_OUTLOOK=1`, and works on the scratch store only (10.9). The program itself only reads Outlook, with one exception: "Open in Outlook" displays an item in a window (`Show`, 10.26).
- The calls that act outside the page, `POST /api/message/{id}/open` and the link for Office (`POST .../attachment/{pos}/office`, `GET /office/{token}/{name}`), are in the access matrix like the reads: nobody signed in, the owner, a person, the owner at another computer, a request without the header of the script of the page or from another site, a message outside the scope, and the page without a sign-in. Take each protection out in turn and see a test fail; a test that stays green proves nothing.
- The dark version of a mail (`internal/mailhtml/dark.go`) is tested with sweeps of colours (contrast, lightness, hue), a table of the ways a colour is written and the hostile inputs on the dark document. The numbers do not show a bad palette: when the mapping changes, look at invented mail (a Word mail, a newsletter) in a browser, in both themes.
- Code that removes rows (`DB.Duplicates`, `removeGone`) is tested by taking each of its protections out in turn: the key (Message-ID, subject and text), the choice of the message that stays, the requirement that it is complete, the people of a copy joining those of the message that stays, the safeguard, the count; the same for what leaves a new item out of a sync (`Engine.dropTwins`, `DB.HeldAsTwin`): the rank, the text, the completeness, that a stored message is never left out. A rule that matters only when two odd cases meet needs a test in which they meet (a failed read and a mail without text: a taken-out filter survived the first version of the tests). A test that stays green when a protection is gone does not test it. Remember that a statement that is skipped when there is nothing to remove (`rep.Remove == 0`) is not reached by a test that has nothing to remove: the test of a condition of the removal needs a copy that goes beside the message that must stay.
- A check that compares the rows a statement changed with the rows that were counted cannot be reached with data: the count and the change are made in one transaction. Test it with a trigger in the scratch schema that keeps one row from changing (`BEFORE UPDATE ... RETURN NULL` for one id); without it, taking the check out leaves every test green.
- The notice of unread mail (`internal/hook`, `internal/mailer`, the notices part of `internal/store/pg`) is tested with a fake Outlook, a fake database and a fake mail server (`internal/mailer/mailertest`), and its SQL against a scratch PostgreSQL. Take each protection out in turn and see a test fail: the edges of the window (the wait is inclusive, the longest age is not), the Inbox and the store, unread, the decision (a mail is told about once, also after a restart and when the record could not be made), the question to Outlook right before the notice and what follows from each answer, the addresses that are left out, the limit of a notice and of an hour, the tries (a failure of the server uses none, only a refusal of the text counts), the wait after a login that the server refused for good, the scope of the read (the owner only), a header that a mail could add, a password over a connection that is not encrypted (it goes in clear text only with the security `none` and to a private address, judged on the connection), STARTTLS that is not offered, and what a log or an error holds (no address, no subject, no text). What only a real Outlook can say (the path of the Inbox as the scan names it, the read state of real items) is `TestOutlookInboxAndReadStateOfTheRunningMailbox` (opt-in, read only: it needs the running Outlook of the person, so ask first, and report counts only); what only a real mail server can say is not verified until it is run (`maillens hook -test`).
- Do not modify or weaken a test to hide a real failure.

### 5.1 Calling other agents

Work may be handed to another AI agent: a command line tool such as the Antigravity CLI `agy` (a sub-agent of the tool you work in follows that tool's own rules for being started). The work can be a review, a design, a plan, test cases, or a piece of implementation. The agent is a helper: you stay responsible for the result, and what comes back is checked like anything else before it is used.

**What.**

- **Analysis**, read-only: a review of a change, a design or a plan, test cases or a check of the coverage, the cause of a failure. The agent reads a snapshot and answers in text.
- **Making files**: a piece of implementation, a test file, a translation, a document. The agent works in a scratch copy, and the result comes back as a patch.

Both are for work that is worth the cost of a snapshot, a brief and a wait of minutes: a large or risky change, a second view on a design, a self-contained piece that can be described completely. Small routine edits are quicker done yourself, and making files suits well-bounded pieces (a function, a test file, a translation), not changes that cut across many files.

A call needs no new permission from the user each time when the instruction file of the tool allows it (for `agy`: `agy.md`). An agent that has no such file is called only when the user asks.

**How.**

- Give it a **snapshot**, not the working tree: a folder outside the repository (the scratchpad), made as a small git repository of its own, with the files the agent needs and `AGENTS.md`, a brief (`_REVIEW_BRIEF_*.md` or `_TASK_BRIEF_*.md`) and, for the review of a change, the diff against the last commit (`_CHANGES.patch`). Take the baseline from `git show HEAD:<path>`; `git archive` converts line endings and makes every file look changed.
- The brief has to say everything, because the agent knows nothing of this machine or of the conversation: the goal, the files to read, change or create, the rules of this project that matter (public repository, standard library only, bilingual documents, ...), what not to touch, the form of the answer, and that it works only inside its folder.
- Run it in the background with a time limit (a call takes minutes), write its answer to a file and read that file afterwards. Independent calls may run in parallel.
- Choose the model, the effort and the mode as the instruction file of the tool says.
- **Making files.** The result is the diff of the scratch copy against its baseline. Read it line by line, apply it to the repository yourself (`git apply` or by hand), run `gofmt`, `go vet` and the tests yourself, and own it like code you wrote: sections 5, 6 and 9 apply to it (tests for the rules it changes, documents in both languages, the standard library).

**Rules.**

- **Nothing private leaves the machine.** Assume that everything in the snapshot can leave it (an agent may search the web). Another agent gets only what could be committed to this public repository: no `config\maillens.json`, no logs, no mail and no attachments (invented test mail is fine, mail from a real run is not), no database password or connection string, no absolute paths or host names of the machine. Check the snapshot the way a commit is checked (sections 2, 3 and 9.1) before the call.
- **The agent never works in the real repository, the deployed folder, the database or Outlook.** Its working folder is the scratch copy. Start it only in a mode in which it cannot run commands (the instruction file names the mode), with rules that refuse writes to the places that matter where the tool has them, and check afterwards that nothing outside the scratch copy changed (`git status` of the real repository is as before, the deployed folder is untouched). Never use a flag or a mode that approves every permission (such as `--dangerously-skip-permissions`), and never add an allow rule that lets it run commands without the user's agreement.
- **Find out what a tool enforces; do not assume it.** Before a mode or a flag that is called read-only or sandboxed is relied on, try it in a scratch folder (a write outside the folder, a command) and put what was seen in the instruction file.
- **Its answer is advice, and its patch is a proposal.** Both are untrusted: do not run a command from them without reading what it does. Check every finding against the real code, and reproduce it when that is cheap, before changing anything: a finding can be real and important, wrong, or only an opinion. Do not weaken a test or drop a statement from a document because an agent said so. What an agent says about something that was not run (a browser, Outlook, Windows) stays "not verified".
- **Report it.** In the final report say which agent, model and effort, what it was asked, what came back, and what was done with each finding or each part of a patch (applied, changed, dropped, and why). The work of an agent is not a test that was run.
- **No loops.** One review round per change: do not keep asking until the answer is "nothing found". A piece that is not right after one new brief is done by yourself.

**Limits.**

- In the modes that are allowed, an agent cannot run commands (headless mode cannot ask for permission, so a command is refused): it cannot compile, run tests or run the program. What it writes is unverified until you run it; give it files and a patch, and tell it not to run anything.
- It cannot look into binary files (images, the `.syso`): check them yourself.
- It knows nothing of this machine or of the conversation: the brief has to say everything it needs.
- A call takes minutes. What is specific to `agy` (path, modes, flags, rules, what was learned) is in `agy.md` in the folder of the repository. That file is not tracked by git (`.gitignore`), and it is also the switch: **if `agy.md` does not exist, the quota of `agy` is used up (the user deletes the file then): do not call `agy`, and do not create the file again.**

## 6. Dependencies

Prefer the standard library. The dependencies are `pgx` (PostgreSQL, also for the account table), `go-ole` (COM), `golang.org/x/sys` and `go-redis` (the sessions of the sign-in; its tests use `miniredis`). Do not add another one when these or the standard library can do the job.

## 7. Documentation Language Requirements

All documentation created or modified by AI agents MUST be bilingual: the complete English version first, then the complete Simplified Chinese version, with the same structure and the same technical content. Identifiers (file names, commands, configuration keys, function names) stay unchanged in both languages. Do not duplicate identical code blocks for translation.

This does not apply to source code, identifiers, log and error messages, inline comments, or Git commit messages (these are English).

## 8. Documentation Quality

Describe the actual implementation, not an assumed one. Do not document a feature as done if it is only planned, and do not invent keys, commands or behaviour. Keep `docs/README.md` (the index) up to date when adding a document.

## 9. Completion

A task is not complete because code was written. Before finishing: tests pass, the build works (`.\scripts\build.ps1`), temporary files are gone, the documentation matches the code, the version is bumped where needed (`VERSION` and `internal/version/version.go`), and open problems are reported. Commit messages are one line: `vX.Y.Z -- summary`. A package for another machine is made with `.\scripts\release.ps1` (it never copies `config\maillens.json`).

### 9.1 Commits and publishing

This repository is public.

- A commit message, pull request description, issue, comment or document must not contain a link to an AI session, for example the line `Claude-Session: https://claude.ai/code/session_...`, or a bare `https://claude.ai/code/session_...` line, which some tools add to commit messages and pull request descriptions automatically. Such a link exposes the identifier of a private session, and that session holds the paths, host names and settings of the developer's machine. Leave the line out; if a tool has inserted it, remove it before committing.
- This rule concerns the link only; other lines such as `Co-Authored-By:` are not affected by it.

## 10. Known Pitfalls

### 10.1 Outlook COM only works at the same privilege level as Outlook

`GetActiveObject("Outlook.Application")` fails with `0x800401E3` (MK_E_UNAVAILABLE), and creating the object with `0x80080005` (CO_E_SERVER_EXEC_FAILURE), when the caller is elevated and Outlook is not (or the other way round), and also when Outlook is simply not running. A caller that dropped admin rights through a restricted token still has the High integrity level, so it fails the same way. `GetActiveObject` also fails with `0x800401E3` for an Outlook that a program started and that has no window, even at the same level.

Rule: run maillens from a normal, non-administrator terminal, started the way Outlook is started. `internal/source/outlook` explains this in the error. Do not try to get around the privilege separation; ask the user to start the program at the right level.

### 10.2 A tsvector cannot be larger than 1 MB

A long mail body made the insert fail with "string is too long for tsvector". The generated column indexes only `left(body, 400000)`; the whole body is still stored and shown. Covered by `TestTextThatCouldBreakTheInsert` (a 3 MB body).

### 10.3 Words such as "the" or "after" are not searchable

The `english` text search configuration drops stop words, so a query made only of them is empty and finds nothing. This is not a bug; the page and the command line say so. Use ordinary words in tests (a test that searched for "after" failed for this reason).

### 10.4 The whole database target goes into ONE connection string

`config.Postgres.DSN()` builds the whole target (host, port, user, password, database, timeouts) as one string and the driver parses that. Never patch `Host` or `Port` of a parsed configuration: its fallback list keeps the defaults and the driver silently tries `localhost:5432` (found in the sister project `dash_go`). `TestDSNSurvivesSpecialCharactersAndTheDriverParser` covers it. Errors that may contain the connection string go through `scrub`.

### 10.5 A PostgreSQL started from PowerShell with a redirect never lets go

`& pg_ctl start *> file` (and `Start-Process -Wait`) makes PowerShell wait until the server, which inherited the output handles, exits. For a scratch server in a test script: start `pg_ctl` with `Start-Process -WindowStyle Hidden` without redirect or wait, wait for `pg_isready`, and stop it with `pg_ctl stop` in a `finally` block. From bash, redirecting to files works. PostgreSQL refuses to run as administrator, but `initdb` and `pg_ctl` drop the rights themselves.

### 10.6 Outlook's bulk table

`Folder.GetTable` returns metadata fast but cuts long values: the body, and every string at 255 characters. Long recipient lists are common (in the first real mailbox more than a third of the To lists were longer), so the body, the subject and the recipients are read from the item. A column name that Outlook does not know fails the whole scan, and some names that look right are unknown (`urn:schemas:httpmail:datelastmodified`, `urn:schemas:httpmail:senderemail`): try a new column against a real Outlook. Its date values are in UTC (`MailItem` properties are local time). Rows are read by column position (`Row.Item(i)`, 1 based) in the order of `tableColumns`; changing a column means changing the constant `col*` list too. An item moved to another folder gets a new entry id, which is why the sync matches moves by Message-ID and time of delivery instead of reading the item again (not by size: see 10.10).

### 10.7 PostgreSQL's parser drops what is between angle brackets

`to_tsvector` reads `<ABC123>` as an HTML tag and drops it, and drops the text between `<script>` and `</script>` as well. Mail often puts part numbers, lot numbers and error codes between brackets (`Lot <ABC123> failed`, `<<<ERROR>>>`), so they were not searchable. The search column and the snippet therefore run the text through `translate(text, '<>', '  ')`; the stored body keeps its brackets. Covered by `TestIdentifiersInAngleBracketsAreSearchable`. Addresses (`<jane@example.com>`) and web addresses survive either way.

### 10.8 System folders have localised names

A Chinese Outlook calls Sync Issues 同步问题 and RSS Feeds RSS 订阅, so a list of English names excludes nothing. Folders that are never indexed are found by their default folder constant (`neverIndexedDefaultFolders`) and by the hidden attribute (`PR_ATTR_HIDDEN`). `alwaysExcludedNames` only backs that up, for the folders that have neither.

### 10.9 A new mail item is saved in the Drafts folder of the REAL mailbox

Whatever folder or store it was created in, `Items.Add(olMailItem)` followed by `Save()` puts the new mail in the Drafts folder of the default store: in the first version of the tests against a real Outlook seven invented mails landed in the real Drafts folder of the user (found at once, deleted by their Message-ID marker, and reported). Rule: mail for tests is built in memory with `Application.CreateItem` (which stores nothing), written to a `.msg` file with `SaveAs`, opened with `Namespace.OpenSharedItem` and moved into a folder of the scratch store; the result is checked to be in the scratch store (`Parent.StoreID`), and the Message-ID of every invented mail ends in `@maillens.test>`. `realMailboxSweep` looks for that marker in the real Drafts and Deleted Items folders after every test and fails if it finds any. Never run a probe that creates an item "to see where it goes".

### 10.10 A move changes the size, not the modification time

Measured with a real Outlook: moving a mail to another folder gives it a new entry id and **a size a few hundred bytes larger** (372 and 432 bytes in the tests), keeps the Message-ID and the time of delivery, and **does not change the modification time**. Consequences: moves are recognised by Message-ID and time of delivery (the size is the fallback when there is no time of delivery), the stored row takes the new size, and a scan for changes cannot see a moved item, which is why the item count of each folder is compared (section 5 of `docs/design.md`). Changing flags or categories moves the modification time and adds a few hundred bytes as well.

### 10.11 The time filter of the table: UTC, whole seconds, rounded

`Folder.GetTable(@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss')` compares in UTC, like the times the table returns, whatever the time zone of the machine (checked on a machine at +08:00). The table reports whole seconds, rounded, while Outlook keeps more, so at the exact second of an item the filter may go either way: a scan for changes starts `timeSlack` before the limit. A filter that is refused must not fail the run: it is `source.ErrNoFilter` and the folder is scanned completely.

### 10.12 go-ole passes a time as text, and Outlook recomputes the hidden flag

`PropertyAccessor.SetProperty` for a time property fails with "Type mismatch" when go-ole passes a `time.Time` (it sends text): hand over `ole.NewVariant(ole.VT_DATE, ...)` by reference. The hidden flag of an attachment (`PR_ATTACHMENT_HIDDEN`) cannot be set by a test: Outlook recomputes it when the item is saved, and it does not survive the trip of a new mail through a `.msg` file. So the rule that leaves out hidden attachments is checked by reading the code only.

### 10.13 An Outlook that maillens started stays after maillens was killed

Outlook without a window that this program started ends with its last client. When maillens is killed, Windows only lets go of its references after some minutes (8 in a test), and `Quit()` is not honoured meanwhile; `GetActiveObject` cannot reach such an Outlook, `CreateObject` can. Never end it with `taskkill`: a network `.pst` that is open can be damaged. `MAILLENS_TEST_OUTLOOK_QUIT=1 go test -run TestOutlookQuitHeadless ./internal/source/outlook` asks it to quit. Ctrl+C and closing the console window end `serve` properly.

### 10.14 A `.pst` that another Outlook has open cannot be opened

On a share the file can be open in another Outlook (another machine): `Session.Stores` then yields an item that fails with "cannot be opened". The store is skipped with a warning and nothing is deleted from it (a store that is not scanned is not judged). This happened during the first real runs of 0.1.2, so the scan for changes and the attachments of the real `.pst` were not measured.

### 10.15 Watermarks belong in the database, and only complete runs move them

A watermark in the configuration file or on the disk would hide every old mail after the database is rebuilt, and a watermark that moved past a message that was not read (a run with `-limit`, an interrupted run, a refused deletion) would hide it from all later runs. `scan_state` is in the schema, and `saveStates` only runs when the run saw everything (no scan error, no limit, no held deletion). Outlook can also show a mail late, with an old modification time (it was downloaded after a time offline): the item count of the folder catches that.

### 10.16 `Attachment.Size` is not the size of the file

For a 26 byte file Outlook reported 7,987. It is good enough for a size limit in megabytes; the size of a saved attachment is the size of the file that was written.

### 10.17 The address of a recipient is not `Recipient.Address`

For a person of the company `Recipient.Address` is an Exchange distinguished name (`/O=.../CN=...`), and for a name that never resolved it is empty. `smtpOfRecipient` takes the SMTP address from `Address` when it is one, then from the `PropertyAccessor` (`PR_SMTP_ADDRESS`, `0x39FE001F` and `0x39FE001E`), then from the address entry (`GetExchangeUser`, `GetExchangeDistributionList`). A recipient without an SMTP address cannot be matched to a person, so the message is invisible to that person: `maillens check` prints how many of the recipients it read have one. A distribution list is one recipient: its members are not expanded, so only the address of the list matches.

Not verified against a real Exchange during development: the pure parts are unit tested, the COM part has the opt-in `TestOutlookRecipients` and the `recipients` row of `maillens check`.

### 10.18 Who may see a message is stored with it, and a failed read must not shrink it

`messages.people` (the sender and every recipient, lower case) and `bcc_addrs` are written with the message or by the recipients pass (`readRecipients`); `recipients_done_at` marks a message whose recipients were read. A message whose recipients could not be read stays pending. A re-read whose recipients cannot be read keeps the known `people` and `bcc_*`, adds the sender the message has now (a union) and clears `recipients_done_at`, so that the pass reads them again and replaces the list with the truth (`Upsert`): a failed read never makes somebody lose a message, and never leaves the message out of the pass. The pass stops after 10 failures in a row (Outlook is not answering); `engine.RetryMemory`, kept by the background sync, leaves the messages that failed out of the next 3 runs, so that a few that fail for good at the front of the queue do not stop every run. Mail indexed before 0.1.4 has only its sender in `people` (migration 3); the others are added by the pass, newest first, in the time slices of `attachments.slice_minutes`, so until the pass is done people see less than they will.

### 10.19 The Content-Security-Policy forbids inline script and style

`default-src 'self'` stops an inline `<script>`, `<style>`, `style=` attribute or `on...=` handler from running. The templates hand data to the scripts in `<script type="application/json">` (the texts of the page are in `ml-i18n`), the colours are in CSS files, and the logo is two `<img>` elements chosen by `data-theme` (a `<picture>` follows the theme of the system, not the one the person picked on the page). `TestNoPageUsesInlineScriptOrStyleOrAnotherSite` and `drawingProblems` in `internal/web` check this. One exception: the search pages hold one hidden `<iframe>` without `src` and with a `sandbox`, in which the document of a mail is shown (10.22); the test allows exactly that and no other frame anywhere.

### 10.20 Behind a reverse proxy the program answers below `web.base_path`

The proxy keeps the prefix (`proxy_pass http://127.0.0.1:8765;` with no path after the address): the program routes by it, and the cookies and links carry it. `X-Forwarded-For` is believed only for a connection that comes from an address in `web.trusted_proxies` (the sign-in by Windows compares the address of the browser with the one the sign-on service recorded); `X-Forwarded-Proto: https` only decides the `Secure` flag of the cookies (the first value of the header counts). A request that shows a proxy (any forwarding header) is never taken for a browser on the computer that runs maillens, whatever address it claims: that rule keeps a proxy that forgets to pass the address of its client from letting a stranger start a Windows sign-in that the person at the computer completes. The sessions are in Redis when `auth.redis.host` is set; otherwise they are in the memory of the process, a restart signs everybody out and only one process can serve the page.

### 10.21 Check that a text is an address before it is lower-cased

`strings.ToLower` turns every invalid UTF-8 byte into U+FFFD, which is a valid character, so a check made after the lower-casing accepts what it should refuse (a test of `model.ValidAddress` found it). Check the raw text first, then normalize. What counts as an address is decided in one place (`model.ValidAddress`) and used for the people of a message, for the scope of a person (`MailOf`, `Matchable`, `scopeCond`) and for the notice that an account has no address: a placeholder such as `-` in the account table is none, and neither is a text with a comma, a space or a second `@`.

### 10.22 Mail HTML needs two walls, and a sandboxed frame sends no cookies

`internal/mailhtml` drops what can run or load, but a sanitizer is never the only wall: the document is served with its own policy (`mailDocumentPolicy` in `internal/web/mailview.go`: `default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`) and is shown in an `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">`. Two things were found while building it. (1) A sandboxed frame has an opaque origin and what it requests carries no cookie, so a picture of this site (`<img src="/api/...">`) would be refused: the pictures are put into the document as `data:` addresses (at most 8 MB each and 24 MB in all). (2) Taking something out can join what is left into something new: `<<!--x-->/script>` becomes `</script>` when the comment goes, and `</st@import a;yle>` in a style becomes `</style>` when the `@import` goes. What is left is therefore escaped (`<` as `&lt;`, and in a style as `\3c `), and `TestWhatCanRunIsTakenOut`, `TestWhatIsTakenOutOfAStyleCannotLeaveItsEndBehind` and `FuzzRender` check it with the cases that were found. The script of the search page gives the frame its address when a message is opened; the page tests allow that one frame, hidden and sandboxed, and no other.

### 10.23 The read state of a mail is in `PR_MESSAGE_FLAGS`

Measured against a real Outlook (the 1,793 rows of the biggest folder): `PR_READ` (`0x0E69000B`) is accepted as a column and gives nothing for any row; `urn:schemas:httpmail:read` gives a number, the message flags and not a Boolean; the name `UnRead` gives a Boolean. `convert.go` reads `PR_MESSAGE_FLAGS` (`0x0E070003`), which gave a number for every row of the mailbox and of a `.pst`, and takes bit 0 (`MSGFLAG_READ`): a number with that bit clear is unread; no value, or a value of another kind, counts as read (`isUnread`), so that a mail is never called unread by a guess. None of 50,636 real rows was unread, so a clear bit has never been seen in real data: before trusting more than the code, mark a mail unread in Outlook and run `maillens check` (its `layout` row counts the unread mail among the messages it reads). The read state is the owner's and is shown to the administrator only (section 2).

### 10.24 A picture of a mail is found by its content id, or by its name

The HTML refers to a picture as `cid:<id>`, and the attachment that has that id (`PR_ATTACH_CONTENT_ID`, `0x3712001F`) is the picture. Old mail and mail from other programs have attachments without an id, and then the reference is `name@01D9...`: the attachment whose file name is the part before the `@` (`image001.png`) is the picture, as Outlook itself matches it (in a sample of 250 messages of a `.pst`: 575 different references, 409 found by content id, 96 more by name, 70 found no picture). A name never takes a picture that has an id of its own (`matchInline`). The pictures of a mail are mostly hidden attachments (10.12), so they are not in the list of attachments: they are saved separately (`message_inline`), and `maillens gc` knows that table, so a file that a layout shows is never removed. A picture is accepted by its content and not by its name (`mailhtml.DetectImage`: PNG, JPEG, GIF, WebP, BMP; never SVG).

### 10.25 Migration 4 makes the next run scan everything, and the layout pass takes hours

The last statement of migration 4 clears the watermarks and the time of the last complete scan, so that the next run scans every folder completely and learns which mail is unread; with a large `.pst` that is the cost of the first run (minutes of Outlook being busy answering). The layout of the mail that is indexed already is read by a pass of the sync afterwards (about 10 messages per second on a cached mailbox, hours for a large index), newest first, in the time slices of `attachments.slice_minutes`; until then a mail is shown as text. The HTML is kept in the database (15 KB on average per mail) and the pictures in the attachment folder, so look at the free space before an update. Without `attachments.dir` the pass does not run.

### 10.26 Opening a message in Outlook is not reading it

`Show` (`internal/source/outlook/show_windows.go`) takes the item with `GetItemFromID` and calls `Display`. (1) The window is a real window on the screen of the computer that runs the program, so the button is for the owner, on that computer, and a test of it must not leave windows behind: a live test counts the windows in `Application.Inspectors` before and after, finds the new one by the entry id that **the item reports**, and closes only a window that was not there before; the windows of the person are never touched (a first version of the test could not find its window, left it open, and had to clean up after itself). (2) The entry id of the bulk table (48 hexadecimal characters in the test) and the one an item reports (140) are not the same text; `GetItemFromID` takes the first, and a comparison of ids has to use the second. (3) Outlook may treat the opening as the person reading the message: an unread message may be marked read (not tried: the live test used a mail that was read already; do the same, and never open an unread mail to test). (4) Outlook must be running at the privilege level of the program; the button never starts it. (5) The window may come up behind the browser; the program only asks the inspector to activate.

### 10.27 Office fetches a file by itself, and has no cookie

The Dash application opens a file in Office by handing it an address through `ms-excel:ofe|u|<address>`, and Office downloads the file itself. The download of this program needs a session, which Office does not have, so the page first asks for a link (`POST`) and the program keeps a random token in memory for ten minutes, for one attachment and one person. Things that matter: the last part of the address must be the file name with its extension (Office finds the type by it; the server ignores it); the address goes through the reverse proxy and into its log, which is why the token lives for ten minutes only; the answer has no `Content-Disposition`, like the files of the Dash application (whether Office refuses one with `attachment` was not tried); the type of the answer comes from a table of the Office types and is an octet stream for everything else, never `text/html`, `text/xml` or `image/svg+xml`, whatever the list in the configuration says; the link is checked again against the account when it is used. The address scheme is registered by Office on the computer of the reader (`ms-excel`, `ms-word`, `ms-powerpoint`); `outlook:` is not registered by Outlook, which is why the first "Open in Outlook" did nothing.

### 10.28 The dark version of a mail changes colours by what they are used for

Colours are changed in OKLab, as text, background or border (`internal/mailhtml/dark.go`). Things that were found while building it: (1) a colour that suits the dark page already has to come back **exactly** as it was; a first version that rebuilt every colour turned a navy `#003366` into `#093461`. (2) The lightness of OKLab is not the contrast of WCAG: a violet or a blue at the same lightness as a grey is a good deal darker, so the text colours keep a contrast of 4.7 against the page as well (the sweep of the tests found `#e10fff` at 4.34). (3) Keep the page colour out of a cycle: the text function needs it and it is made by the background function, so the background is a function of its own (Go refuses an initialisation cycle). (4) The attributes of old HTML (`bgcolor="FFFFFF"` without the sign) are read the way a browser reads them (the rules for a legacy colour value), or the colour that is changed is not the one that was shown. (5) A picture is not a colour: a black logo on a transparent ground stays black on the dark page; the button for the original colours is the answer, not a filter.

### 10.29 The same mail twice: what makes it one, which copy stays, and why a removal needs the sync's help

A mail that is backed up into a `.pst` is two messages in the index, and so is a mail that was delivered to its own sender (10.31). (1) The key is the Message-ID, the first 255 characters of the subject and the whole text (`internal/store/pg/duplicates.go`); not the size, which a copy does not keep (a moved item does not either: `moveKey`), and not the time of delivery, which a delivered copy has later than the sent one. Until 0.1.7 the key was the Message-ID, the time to the second and the subject, and messages of one store were never matched with each other; a mail that is filed twice in one store is one mail now too. A key needs all of it: two messages without a Message-ID, or without a time, that are alike otherwise are two mails (the first version of the test did not have such a pair, so a changed `WHERE` survived), and a message that could not be read has no text to compare and takes no part (its empty text is not the empty text of a mail that has none). (2) The mailbox keeps the mail, then the message that arrived first, then the lowest id. A message that keeps a mail must be read completely (`completeCond`): the text, the recipients (who may see the mail) and, in a data file, the layout and the attachments, because a data file can leave Outlook and then nothing can be read from it. (3) **A removal alone does not last.** The rows that were removed look like new items to the next scan of a `.pst` that Outlook still has open (the count of the folder no longer matches what the last run left, so the folder is scanned completely), and the sync would read and index them again, hours of work for a large backup. So the sync leaves out a new item of a data file when the index holds its mail completely from another store (`Engine.dropDuplicates`), decides again in every complete scan, and indexes the item when the question cannot be answered or the other copy is gone. It never leaves out an item that is stored already, and never a mailbox item for a message of a data file. Since 0.1.9 a second rule, `Engine.dropTwins`, also leaves out a new item of the mailbox when the index holds the same mail (the same Message-ID, subject and text) in a message that arrived first (10.31). (4) A removal is a deletion of mail text: it reports first (`maillens dedupe` changes nothing without `-apply`), holds the lock of the sync, uses the safeguard of the sync (the same numbers: `engine.MassDelete`), runs as one transaction and checks that it removed what it counted. (5) What it cannot do: it cannot know whether Outlook keeps the Message-ID, the time and the subject when it copies a mail into a `.pst` (a move was found to keep the first two; copying was not tried against a real Outlook), and a mail without a Message-ID is never matched. If the real index shows many copies left after a removal, look at the report's lines for near misses and lookalikes before changing the key. (6) The attachment files that only the removed copies used stay until `maillens gc`; do not delete them from the removal, because a file is shared by every message that carries it.

### 10.30 The mail the account sent itself has no sender address: how it is told, and what must not be guessed

Outlook records no `PR_SENDER_SMTP_ADDRESS` on most of the items that the account sent itself (the copies in Sent Items), only the Exchange distinguished name as the plain sender address (measured against a real Outlook, counts only: 126 of 138 items of Sent Items, and none of the 2,089 items of the other folders). (1) The only safe rule is the one of `senderAddress` in `internal/source/outlook/convert.go`: the SMTP property wins, then a plain SMTP address, and only an Exchange address that is **the account's own** (`Session.CurrentUser.AddressEntry.Address`, compared without regard to case) gets the account's `PrimarySmtpAddress`. Never fill in by the display name in the scan: a name is not an identity. `maillens fixsenders` has to go by the name, because a data file that Outlook no longer has open cannot be scanned again; that is the weaker rule, so it changes only the messages whose name the owner's address has in the index already, unless `-all` is given, and its report lists the other names. (2) `search` is a generated column made from `sender_name` and `sender_email`: every update of `sender_email` makes the tsvector of the row again, body included. It is right (the address becomes searchable) and it is the cost of the command (a few minutes for tens of thousands); `UpdateMeta` does not touch the column and must stay that way. (3) `people` must hold the sender: a restricted person is matched on it. An update of the sender adds the lower case address and removes nobody (`UpdateSenders`, `FixSenders`). (4) A read that has no sender must not take it away: the upsert writes `sender_email = EXCLUDED.sender_email` and, when the recipients were read, replaces `people`, so `fetchAll` keeps the stored sender when the scan has none (an Outlook that was too busy to say which account it is, a row that `fixsenders` changed). (5) The fill-in of the sync is made only for the items that a scan lists: a scan for changes lists the changed ones and the ones near the watermark, so a stored message that did not change waits for the next complete scan. That is why there is a command. (6) What the page says a person is in a message (`roleCol`, `Hit.Role`) is decided in SQL for the page of results, in the order sender, To, Cc, Bcc, named, from the recipients that are kept as JSON **to show** and from `bcc_addrs`; it is about the person who asks and about nobody else, and it never decides what the person may see (the scope does). A message whose JSON is empty (the content pass has not read it, or cannot) is "named" at best. (7) The viewer makes room for itself with `padding-right` on `.ml-stage` (search.css) while `body.has-viewer` is set, on a window of at least 1,600 pixels; its width is the 820 pixels of `.ml-viewer`. Change both together (a test checks that the number is there once), and look at it in a browser: whether the page is centred in what is left, and whether it narrows, cannot be seen in a unit test.

### 10.31 A mail that was sent to a group that includes the sender is in the store twice, with the same Message-ID

Measured against a real mailbox (counts only: no name, address or text): of 2,228 items, 10 mails were there twice, always the copy in Sent Items and a copy that was delivered to another folder of the same mailbox. The Message-ID, the subject and the text of every pair were equal; the delivered copy came 0 to 81 seconds after the sent one (the time of a sent item is the time it was sent), and the sizes were never the same (in the pair that was looked at the delivered copy was twice as large). Another 11 groups of items with the same sender, subject and minute but different Message-IDs were different mails (in 10 of 11 the text differed), so a rule by sender, subject and time is no rule. (1) The key has the text and not the time and not the size (10.29): a key with the time left exactly these pairs in the results, and a sent copy and a delivered copy are never the same in size. (2) The copy that arrived first stays: in Sent Items that is the copy with the Bcc list, and the mailbox beats a data file. A removal adds the people of the copies to the people of the message that stays, so that a person who was in the Bcc list does not lose a mail because the copy that named them went. (3) The sync has to leave the second copy out, or the next complete scan brings a removed copy back (its row looks new). The pair is mostly new in the same run (the delivered copy comes seconds after the sent one, and a run is minutes), so `dropTwins` also looks among the new items of the run and keeps the first to arrive whatever the order of the scan (the plan is newest first, so the delivered copy comes before the sent one). The text of an item is read for that, only for the items that have a twin by Message-ID and subject: the Message-ID alone is not trusted. (4) The folder of the copy that is left out is lost for that mail (a search restricted to it does not find it), and so is its unread state; that is the price of one copy, and the README says so. (5) Not known: whether the pairs in the real data file have equal text too (the 10 in the mailbox had), and what a mail that was filed in two folders on purpose looks like in the real index (0.1.7 left those alone, 0.1.9 removes them as well when the Message-ID, subject and text are the same).

### 10.32 The number of results: counted inside the scope, counted only when the page cannot say it, and corrected by the page

(1) The number of messages that a search found (`SearchResult.Total`, `total` and `pages` of `/api/search`) is a read of mail like the results, and has the scope in its own statement: `buildCountSQL` takes its conditions from `searchWhere`, the one place that builds them, the scope first. A count that forgets the scope tells a person how much mail there is that is not theirs; `TestTheTotalCountsInsideTheScope` and `TestTheCountIsLimitedToTheScope` fail when it does. (2) Most searches fit on a page, so the number is taken from the page when the page says it (nothing found; the page that holds the end of the results; the candidates that a search by relevance returns with every row), and a statement counts only when another page follows or the page lies beyond the end (`DB.totalOf`). A test that has no connection proves that no statement is run for the others; do not make it count every time. (3) A search by relevance ranks the newest `search.max_candidates` matches: its total is what was ranked (`Truncated` says that it was cut and the page says `5,000+`), its count has the same limit, and its last page is the last ranked page. A figure such as "40,000 matches" would offer pages that cannot be shown. (4) A page past the end has no rows, so nothing on it says how far the results reach: the count says it, and the response of a page without results must not take the position of the page for a sign of it (`pagesOf`, `shown > 0`: a first version said 25,000 messages for page 1,001 of a search that found none). The page and the count are two statements and a sync may add mail between them, so the page that was served wins where they disagree. (5) The page number of the address is limited by `maxPage` (20,000). It must stay above the last page of the biggest index (a million messages at 50 a page): the limit of 1,000 pages that it replaced would have turned **Last** into an error from 50,000 messages. (6) The script of the page (`search.js`) has no Go test. What matters in it (a typed number is made whole and kept between the first and the last page, the page that is open is not asked for again, an address past the end shows the last page, both pagers are hidden for one page, the number is not used when it is not a number) was looked at in Edge, in both languages and both themes, with invented mail, and was verified by hand only: look at it again when you change it (a throw-away test in `internal/web` that serves the real handler with a reader of invented mail is enough for that; delete it afterwards).

### 10.33 The notice of unread mail: what it must stay, and what was found building it

(1) It is the one place where mail text leaves this computer (section 2), so every part of it is narrow, and each narrowing has a test that fails without it (section 5): the Inbox of the primary mailbox only (not its subfolders, not a `.pst`), unread, received at least `after_minutes` and less than `max_age_minutes` ago (the second limit is what keeps the backlog of a weekend, or of the day the notice is switched on, from going out), one decision per message and hook, the addresses that are left out (the notice's own and the account's: a notice that comes back would make a notice about the notice), at most 20 mails to a notice, at most 30 notices an hour. (2) The index is as old as the last sync, so Outlook is asked about each mail right before the notice (`Watcher.Unread`): the flags of the item, as the scan reads them, and the `UnRead` property when the flags are not there; an answer that is not known is an error and never "read" (`flagsUnread` says whether it was known, `isUnread` of the scan does not need to). The read state of real mail has never been seen clear (10.23): the opt-in `TestOutlookInboxAndReadStateOfTheRunningMailbox` compares the table and the item for the newest mail of the real Inbox, and says when it only saw read mail. (3) The Inbox is not a name (a Chinese Outlook calls it 收件箱) but the default folder of the store, and what matters is that its path is **exactly** what the scan gives the folder (`RelFolderPath` of `FolderPath`), because the index is asked for that path and nothing else: a path that differs by a character finds no mail and says nothing. The live test checks that the Inbox is one of the folders that `Folders` lists. (4) A conversation with a mail server has a deadline from the real clock: a first version took it from the clock that dates the mail, and a test that fixed that clock in the past made every send time out at once. (5) The answer of an SMTP server repeats the address it refused (`550 5.1.1 <jane@...>`), so `mailer.Error` holds the phase and the code and nothing of the answer, and `Notifier.clean` takes the known addresses (the notice's, the account's, the ones that are left out) out of every error text before it is logged; the tests give it error texts that hold them in two cases. (6) Tries: a mail that Outlook cannot answer for uses up a try only when Outlook answers for other mail in the same check; otherwise a busy Outlook would give up the oldest mails three at a time. The tries of a mail that Outlook answered for stay, because a notice that the server refuses counts them too: a first version forgot them at every answer, so a mail that the server refused was never given up. What the server does is not the mail's fault (0.2.3): the first versions counted every failed send, so a mail server that was down for three minutes, or a setting that was wrong (the owner's first real run: STARTTLS missing), gave up the mails of that time for good, and nothing brought them back. Now `mailer.Error.ServerTrouble` decides: failures of the connection, the security, the greeting, the login, the sender and the recipient, and temporary answers, use no try and the mails wait for as long as they are younger than `max_age_minutes`; only a permanent refusal of the text (5xx to the data), or an error that is not known to be about the server (the safe default: a failure that repeats for ever must end), counts. Keep that classification in the mailer, which defines the phases, and test it with a table that has both sides of every edge and with the conversations that the fake server really makes. A login that was refused for good holds the server back for `LoginRetryEvery` (a wrong password tried every minute can lock an account or get an address blocked), and the hold is for sending only: reading what Outlook says goes on. (7) A notice that the server took and that could not be recorded is remembered in the process and recorded at the start of the next check, which ends before it asks for anything else when it cannot (`settle`); a crash in between can tell once more, and that is chosen over losing a mail. (8) A password goes over an encrypted connection, with one exception that the owner decided on (0.2.2: his own mail server on the local network has no TLS and asks for a login): with the security `none` it goes in clear text, to an address that is this computer or on a private network and to no other. `starttls` that is not offered still ends the conversation before a login (no fallback to the clear). The decision is made on the address that the connection really has (`remoteOnOwnNetwork`) and never on `smtp.host`, because a name can point anywhere; it is made once in `send` and handed to `plainAuth` and `loginAuth` (`clearOK`), which refuse before a byte of the password is written (the standard library's `smtp.PlainAuth` only knows this computer by name, so the program has its own two). A test cannot reach a public address, so the mailer has a seam (`Mailer.dial`) through which a test gives the connection to its server the remote address it is meant to have; the classification has a table with both sides of every edge (172.15 and 172.32, 100.63 and 100.128, 192.167 and 192.169, IPv4 written as IPv6, an address that is no network address). The test that the check must not be skipped for a client of another name (a client made with the name `mail.example.com`) remains: `auth` is asked for with `clearOK` false. (9) What a mail says goes into the text of the notice on one line each (control characters, separators and the characters that reorder text become spaces; subject 300, name 120, address 200 characters), never into a header: the subject line is a count, and a header value with a line break is refused. (10) `maillens hook -dry-run` reads the real index and Outlook and prints counts, and `-test` sends one fixed test mail: those two are how a person tries the notice before switching it on, and neither is run by the tests against anything real. (11) A flag that only the command sets (`-dry-run`) is not reached by the tests of the library, and taking it out left every test green: the notifier of a dry run (`newDryRunNotifier`) is therefore given no mail server at all, so that sending is impossible and not just switched off, and a test looks at the notifier the command builds. (12) A PostgreSQL advisory lock of a session can be taken again by the same session, and the pool hands back the connection that holds it: a release that leaves the lock behind only shows to another session, so the test of `LockNotices` tries the lock from three connections at once after the release. (13) The first mutation round of the notice found 11 gaps in a test suite that was green and had been written for exactly these protections (a cut that only the unit test of the composer saw, a lookup that failed at every check, a header check that the standard library made redundant): run the round again after fixing them, and look at the survivors before calling a survivor a mistake of the script. (14) A fake server written by the same person as the client agrees with it, also where both are wrong: the built program was therefore also tried against a small SMTP responder written separately from the RFCs, in another language (PLAIN, LOGIN, a wrong password, no login offered, a login that is required). That is not a test of the repository, and it is worth doing once for anything that speaks a protocol. (15) The first real run (the owner's log, 2026-12-04) showed what the fakes could not. The path from the index through the Inbox path, the unread flag and the question to Outlook works on real mail: the notice found three real unread mails and Outlook confirmed them. A mail server that could not be used gave up those three mails within three minutes, for good (so a failure of the server is no try of a mail, see (6)). And the same warning was logged at every check: an error that a check returns is reported after `Tick` has ended, so the reset of the last problem at the end of `Tick` made it look new each time (`Tick` now counts a returned error as trouble). Whatever retries for long needs a test of the log of a failure that repeats, not only of its first line. (16) The login of the mail server is not an address to leave out (0.2.4). Until 0.2.3 `newUnreadNotifier` also left out the mail of `smtp.user` (when it is an address), as one more address that a notice could come from; but a login is often a service account, and on 2026-12-06 an unread mail in the Inbox of the owner's real mailbox, from the login of the owner's mail server, was left out and nobody was told (found with a query of the index that printed only the kind of sender and the outcome). What a notice that comes back says it is from is `smtp.from`, which stays in the list; a mail server that rewrites the sender of a notice to the login would let a forwarded notice through, and only `MaxNoticesPerHour` ends such a loop. `TestTheLoginOfTheMailServerIsNotLeftOut` and the changed test of the list fail when the login is put back (it was put back to see them fail); do not add an address to the list that is neither the notice's own nor the owner's without the owner's decision.

### 10.34 The automatic update: what it must stay

`maillens serve` with `update.enabled` (docs/auto_update.md; the code is `internal/selfupdate`, copied from two other programs of the author, and `cmd/maillens/update.go`). (1) The launcher opens no port and no database, and never replaces itself; it talks to the service over the standard input (one command a line) and output (one JSON object a line with an `event` key; every other line of the service is passed through to the console), so `serve` must not print such a JSON line. (2) A service that took the port over starts the sync and the notice only on `confirmed`, and a retired one stops them: never let both run in two processes. (3) The health route (`<base>/api/health`) is outside the sign-in and the Host check and says the status and the version only. (4) `check -update` is what a new program has to pass before it is put in place: it must not touch Outlook and must not change anything. (5) A release is accepted only with a manifest signed with `update.hmac_key` and a program next to it; the key never reaches a log, a test output or the package. (6) A retired service waits for its kept connections up to the idle timeout of the web server (2 minutes): a test of the retirement needs a short idle timeout, or it waits. (7) After a successful exchange the downloaded `maillens.new.exe` is removed; the copy that took the place of `maillens.exe` is made by `PrepareNext` because a virus scanner or a folder window may hold the downloaded file. (8) A rehearsal with real programs (two builds that differ by `-ldflags "-X maillens/internal/version.Version=..."`, a stand-in broken program, a scratch PostgreSQL, clients that send requests all the time) is how a change of the switch is verified: unit tests do not show a refused connection.

### 10.35 Copying an index: what PostgreSQL does not say

(1) `CREATE SCHEMA IF NOT EXISTS` checks the CREATE privilege on the database before it looks whether the schema exists: a user that an administrator gave a schema (and no CREATE on the database) is refused by it. `migrateTx` therefore creates the schema only when it does not exist (0.2.8; before, `migrate`, `sync` and `serve` failed on such a schema). (2) A name in a schema without USAGE (`to_regclass('"s"."t"')`, a cast to `regclass`) is an error, not a NULL: look another schema up through `pg_class` and `has_schema_privilege`, as the check for the same mailbox does. (3) COPY cannot write a generated column (`message.search`): the columns come from `pg_attribute` without `attgenerated`, and the target computes the column. (4) The ids are copied, so the sequences are set with `setval` to the position of the source (`last_value`, `is_called`), which can be ahead of the highest id. (5) The checks of the numbers of rows (the rows COPY wrote, the rows the target holds before the commit) cannot be reached with data: `TestCopyIndexChecksTheRowsItWrote` gives the tables of the new schema triggers through an event trigger of the scratch database.

### 10.36 The register: what PostgreSQL and the planner do with it

(1) `INSERT ... ON CONFLICT` takes a number of an identity column even when it updates: the register has 4095 numbers and every start registers, so `Register` updates first and inserts only when nothing was updated. (2) A search of several mailboxes is a `UNION ALL` of one part per mailbox. The page is chosen in the order of the index of the time (`received_at DESC NULLS LAST, id DESC`): a constant column of the part (the number of the mailbox) in that `ORDER BY` makes the planner sort every message instead of merging the indexes. The rows of the page are described by `LATERAL` parts that each look at their own mailbox (`outer.mb = n AND m.id = outer.id`); joining the page with the union itself made the planner sort the whole union (330 ms for 70,000 messages instead of 13). (3) The copy of a mail in a mailbox before this one is left out with a `NOT EXISTS` that has `OFFSET 0`: without it the planner turns it into a hash anti-join of the two whole tables. (4) A cache that answers "the administrator" (`"*"`) is wrong on such a page: the owner of one mailbox is not the owner of another (`scopeKey` names every mailbox). (5) A nil `*pg.Multi` or `*attach.Dir` put into an interface is not nil: `serve` and `mailboxFiles.of` return a nil interface.

### 10.37 Shares: the scope, the planner, the label

(1) The condition of a share is `m.id = ANY (ARRAY (SELECT message_id FROM share WHERE grantee = ANY ($keys)))`: the ARRAY of a subquery that does not depend on the row is an init plan, read once per statement, also inside the `NOT EXISTS` of the copies; an `EXISTS` per row instead would look into the table of the shares for every message of the mailbox (three mailboxes of 70,000 invented messages: 4 to 43 ms a page with shares, 2 to 15 ms without). (2) With the keys every signed-in person can see something of every mailbox that holds shares: `Scope.Nothing` is false for them, so "a person sees more than one mailbox" for the label "Mailbox: …" counts the mailboxes where the person sees all or the mail they are part of (`mailboxLabels`), not the ones where they could see a share; a shared result says "Shared by …" instead. (3) The keys must only reach an index that has the table: the resolver gives none for a mailbox whose `Shares` is false, and `Multi.branches` and `Multi.route` take them away again, as the register is read at two moments (a statement on a missing table fails the whole search). (4) Whether a result is shared is a column of the `LATERAL` description of the page (`pageRowsOf` with `sharedCol`), never of the union, or every message of the union would look into the table. (5) `cleanKeys` refuses a whole request with one bad key: it is not filtered, so that a typo never shares with fewer people than the owner thinks.

### 10.40 The notice of a client and the look of its window (0.3.3)

(1) The notice runs under a lease of its own kind (`leaseNotice`): `leaseOf` checks the kind, so the lease of the notice opens no store operation or upload and the lease of the sync no request of the notice; a lock of one kind ends only expired leases of its kind. (2) The page sends a client's notice only as it writes it itself: `DueByID` reads the named mails from the index of the client's own schema (unread, with no decision of the hook), `hook.Compose` writes the text, the address is the one `to` of the request, the mail of `smtp.from` and of `to` is recorded as skipped, a sent notice is recorded by the page, and at most `hook.MaxNoticesPerHour` go out an hour per mailbox; a test mail is the fixed sample, at most `ingest.MaxTestsPerHour` an hour per client. Never add a request that sends a text or a subject a client hands in. (3) A notifier with a `Relay` reads no text of the mail (`BodyChars` 0): the page has it. (4) The password of the mail server of a client is DPAPI-protected in `client.json`, never handed to the window (`NoticeChoice.PasswordSet` says only that there is one) and kept only for the same host and user (`Settings.keepsPassword`); what the window says about a kept password is never believed (`StartSync` and `TestNotice` work it out again). (5) The page of the window allows no inline script or style (its policy): the look reaches the first paint as attributes of `<html>` that `UI.index` writes (`data-theme`, `data-size`), and the script changes them through the DOM; do not add a `style` attribute or an inline script. (6) The notice starts after the first run of the sync (`runner.firstRun`) and ends with the sync (the same context; a sync that ends by itself cancels it).

### 10.39 The client: what must stay as it is

(1) The tag `e2efake` (`internal/client/source_e2efake.go`) swaps Outlook for a JSON file and the name of the autostart entry: it is for the end-to-end tests only; `scripts\build.ps1` and `scripts\release.ps1` never pass it. (2) The page decides everything that matters about a client's mailbox: the schema (`clients.SchemaOf` of the employee code of the token), the owner (the address of the account), the policy; a request never names a schema. (3) Every store operation but `lock` needs the lease of that schema (`leaseOf` checks the schema too); an upload too. (4) The folder a client names for the pages must be a share (`isShare`): the pages open it to hand files out, and a path of a disk would be a folder of the page's own computer. (5) The window is a page on 127.0.0.1: keep the three locks of `ui.guard` (Host, the secret cookie, the header of a change). (6) The tray and WebView2 share one thread: `winUI.run` pumps the messages between two windows, `webview.Run` while one is open; anything from another goroutine goes through `PostMessage` to the tray window. (7) An update renames the running program to `.old` and starts the new one with `-restart`, which waits for the single-instance mutex instead of showing the old window. (8) Never kill `maillens.exe` by name in a test: the computer may run the real MailLens; end the processes by their path or id.

### 10.38 A whole mailbox: Whole is not All

`model.Scope.Whole` (a person the owner shared the whole mailbox with) lets all mail through and nothing more: `All` alone means the owner. Every check of ownership (`Scope.Owns`, `Message.Own`, `branch.own`, `Status`, `shareTargets`, the Bcc list, the read state, Open in Outlook) must keep looking at `All`; every condition of visibility must use `Scope.SeesAll()`. Forgetting `Whole` in a check of ownership is safe; using `SeesAll` there would give a reader the owner's rights. The cache key of such a scope is `w` (`scopeKey`): two scopes that see different mail must never share a key. The people are rows of the register (`mailbox_reader`), so a change must empty the cache of the register (`Multi.Refresh`) and bump `shareGen`, or the page keeps the old answer for 30 seconds.

---

# 中文

## 1. 通用原则

优先考虑正确性、可维护性和清晰度，不追求炫技。修改范围聚焦于当前任务。复用现有结构：只通过 `internal/source` 访问 Outlook，只通过 `internal/store` 访问数据库，谁能看哪些邮件只由 `internal/access` 回答（第 2 节），这样逻辑才能用假对象测试。

除非实际执行过，否则不得声称任务、测试或验证已经完成。无法验证的内容要说明是什么、为什么。

## 2. 邮件数据属于隐私

索引里有用户全部邮件的正文。

- 邮件文本绝不离开本机，**只有一个由主人决定、默认关闭的例外：未读邮件通知**（`hooks.unread_notify`、`internal/hook`、`internal/mailer`，10.33）。它把主邮箱收件箱里未读邮件的发件人、时间、主题和正文的前 `body_chars` 个字符，通过设置里的 SMTP 服务器（`smtp`）发到设置里的那一个地址，别的什么都不发：绝不发附件、附件名、HTML 或图片，绝不发 `.pst` 或其他文件夹里的邮件，绝不发到别的地址，`hooks.unread_notify.enabled` 为 false 时绝不发。客户端（0.3.3，docs/client.md）为它的使用者运行同样的提醒，在窗口里打开：由客户端通过本人填写的邮件服务器发送，或者由网页通过它的 `smtp`（`clients.notices`）发送；后者由网页自己从这个人自己邮箱的索引写出提醒（`ingest.noticeSend`），只发到客户端指定的那一个地址，每小时最多 30 封；网页从不发送客户端交给它的文本。保持它这么窄，没有主人的决定，不要再加第二条同类的途径。除此之外唯一的网络流量是登录（`auth.enabled` 时）产生的，其中不含邮件：人输入的账号和口令只发给 Dash 应用（`auth.dash_api_url`），不发给别处；Windows 单点登录服务（`auth.sso_server`）只会被问到某个令牌的结果；会话保存在 Redis（`auth.redis`）；账号从它们的表（`auth.users`）里读取。不要加入其他网络调用、遥测、云服务，也不要用别的方式导出邮件文本。
- Web 页只读。没有 `auth.enabled` 时，它只监听回环地址（`config.checkLoopback`），也只回应回环的主机名。有 `auth.enabled` 时，它可以在终结 TLS 的反向代理后面监听其他地址，并且每一个页面和 API 调用都需要已登录的人：`web.guarded` 把 `auth.RequirePage` 或 `auth.Require` 放在每个处理函数前面。不要削弱这两条规则，不要加绕过 `guarded` 的路由，也不要加 CORS 头。
- 谁能看哪些邮件，只在一个地方决定。`access.Resolver` 把一个请求的会话变成 `model.Scope`：管理员（账号表中地址等于 `auth.owner_email` 且已启用的账号）看全部邮件；其他人看与自己有关的邮件（发件人、To、Cc 或 Bcc，用邮箱地址与 `messages.people` 匹配）；没有邮箱地址的人，或账号表读不出来时，什么也看不到。`internal/store` 里的每一个读取都带着这个范围，并在 SQL 里应用它（搜索、邮件、附件、文件夹、计数；整个索引的状态对全部邮件之外的任何范围都会被拒绝：`store.ErrOwnerOnly`）。处理函数自己绝不构造范围，范围之外的邮件得到的 404 与不存在的邮件完全一样。不要加不带范围的读取，也绝不用显示名匹配人。已读状态（`unread`）是所有者的：只有管理员会被告知哪些邮件未读（结果和邮件里的 `unread`），也只有管理员能按它过滤，其他人发来的 `unread=1` 会被忽略。邮件显示的密送名单（`recipientLists`）遵循同样的范围：管理员看到每一个密送收件人，其他人只看到自己的地址。在数据库登记表的页面上（多个邮箱，docs/mailboxes.md），每个邮箱都这样分别决定（`model.Scope.Mailboxes`）：它的所有者（它那一行的 `owner_email`）看到全部，其他人在共享时看到与自己相关的邮件、在私有时什么也看不到；一封邮件中只有所有者才能得到的内容（密送名单、已读状态、读不出来的原因、在 Outlook 中打开）跟着这封邮件所在的邮箱走（`Message.Own`、`asOwnerOf`）；页面的缓存按完整的范围作键（`scopeKey`），从不按"管理员"作键。从 0.3.0 起，登记表里邮箱的所有者可以分享邮箱里的单封邮件（docs/mailboxes.md 第 5 节）：分享是邮箱索引里 `share` 表的行，只能以范围里的对象到达一个人（`model.Scope.Shared`：他的地址和 `*`，由 `access.Resolver` 给索引里有这张表的邮箱），`scopeCond` 把它们和 people 一样变成条件；绝不要在范围之外另加读取分享的路径。只有请求里每封邮件所在邮箱的所有者才能分享或取消（`Multi.Share` 对每个邮箱检查 `Scope.Owns`），只能来自页面自己的脚本，指定的地址必须有有效账号，分享在做出它的页面的缓存里立刻生效（`seenKey`）。没有登录时，页面只显示本进程自己的邮箱。登记表是在页面上把邮箱分开，不是在数据库里分开：不要把它说成能防住拥有数据库账号的人。
- 邮件的 HTML 是别人写的标记，也是唯一把这种文字当作标记显示的地方。它只会作为 `GET {base}/api/message/{id}/html` 这个独立的文档显示（它有自己的策略：`default-src 'none'`、`img-src data:`、`frame-ancestors 'self'`、`sandbox allow-popups allow-popups-to-escape-sandbox`；邮件的范围同样适用），显示在搜索页里唯一的那个 `<iframe sandbox>` 中，并且在这之前已经被 `internal/mailhtml` 清理过。清理只是卫生措施，真正的墙是策略和沙箱。绝不要给沙箱加 `allow-scripts` 或 `allow-same-origin`，绝不要放宽策略，绝不要加载其他网站的图片，绝不要把 SVG 当作图片，也绝不要把邮件的 HTML 放进别的页面、API 的 JSON 或日志里（10.22）。
- 账号表（`auth.users`，Dash 应用的 `T_USER_ALL`）只读，它的口令列从不读取。口令只发给 Dash 应用，不发给别处：不写日志、不保存、不放进会话。
- 不要把主题、正文、地址（包括已登录者自己的地址）、附件名或查询字符串写进日志、错误信息或测试输出。数量、文件夹路径、错误码、某人的工号（`ee`）和邮件的 id 可以写。
- 测试只用虚构的邮件和虚构的人（`example.com`）。不要把真实邮件或真实的人放进仓库、测试、文档或提交信息。
- 被请求帮忙（审查、设计、做一部分工作）的其他 agent 拿不到邮件、配置、日志和附件：只能拿到可以提交到本仓库的文件的快照（5.1）。
- 附件文件夹（`attachments.dir`）里是用户附件的文件，与邮件一样属于隐私。它绝不放在仓库里（示例配置里是空的），只有网页能把文件交出去，只交给能看到所属邮件的人，方式是：作为下载，作为给浏览器查看器的 PDF（只在文件开头确实像 PDF 时），或者（Excel、Word、PowerPoint 类型）通过一个十分钟有效、只对一个附件和一个人有效、由 Office 不带会话出示的链接（web.md 6.2）；本程序里没有任何东西会在别处打开、运行、转换或发送它们。

## 3. 配置与机密

不要硬编码凭据、主机、端口、路径或地址。设置来自 `config\maillens.json`（被 git 忽略，只跟踪 `config\maillens.example.json`）。数据库密码可以放在环境变量 `MAILLENS_PG_PASSWORD` 中。配置文件里本版本不认识的键会被忽略，不会被拒绝，并且会被列出（`maillens check` 的一行 `WARN`、命令日志里的一条警告），这样回退之后，较新版本的文件仍能让旧版本启动，拼错的键也仍然看得到；认识的键如果值不对，仍然是错误。不要把解析改回严格模式（`DisallowUnknownFields`）：0.2.4 及更早的版本会拒绝不认识的键，而 api 0.3.4 曾拒绝含有 0.3.5 新键的 `api.json`，导致不能在更新之前先复制设置（2026-12-13）。所有设置都在这个文件里，绝不放进数据库，包括 `auth` 部分和其中的机密（Dash API 与单点登录服务的盐、账号库和 Redis 的口令），以及带着邮件服务器口令的 `smtp` 部分；示例文件里这些都是空的（未读邮件通知也是关闭的）。

## 4. 数据库

- 使用参数化查询。只有 schema 名会被放进语句，并且必须先匹配 `^[a-z_][a-z0-9_]{0,62}$` 并加引号（`DB.q`）。
- 表结构变更是在 `internal/store/pg/migrate.go` 的 `migrations` 末尾追加新条目；不要修改已发布的条目。每一条都必须让之前的版本还能工作：自动更新时之前的程序会在迁移后的表结构上运行一小会儿，退回之后则一直如此（只加表和列；不删除、不改名、不收窄之前版本用到的东西）。旧程序遇到更新的表结构时什么也不执行，照常运行。
- 不要对非临时库执行破坏性语句。集成测试会创建并删除 schema `maillens_it`；`MAILLENS_TEST_PG` 只能指向临时的 PostgreSQL。
- 从索引里删除是有保护的（`docs/design.md` 第 7 节）：修改同步逻辑时要保留这些保护。文件夹的水位线只有在一次运行看全并应用完之后才会移动（第 5 节）。
- 只有两件事会删除已存储的邮件：同步的镜像删除（受它的保护措施约束），以及 `maillens dedupe -apply`（先出报告、同一套保护措施、同步的锁、一个事务，并且只删除另一条记录完整持有的那封邮件的副本：`docs/design.md` 的"同一封邮件出现两次"）。不要在没有同样谨慎的情况下加第三种，也不要让其中任何一种自己运行：同步绝不会去动它已经存储的邮件（漏掉一个它还没有的项目，`Engine.dropDuplicates` 和 `Engine.dropTwins`，不算删除）。
- 一个 schema 只放一个邮箱（`docs/design.md` 第 8 节）：每次同步之前都要保留这项检查（`BindMailbox`）。
- `maillens copyindex`（`internal/store/pg/copy.go`）把一个索引复制到另一个数据库或 schema：先出报告；`-apply` 只往新的或空的 schema 里复制；目标在一个事务里创建并填好；源在持有它的同步锁和通知锁的情况下用一个快照读取，并且从不被改动；目标数据库里已经有同一个邮箱时拒绝（10.35）。新增表的迁移也要把表加进 `copyOrder`（不加的话 `TestCopyOrderNamesEveryTable` 会失败）。

## 5. 测试与验证

按风险程度验证：先单元测试，再对临时服务器跑 PostgreSQL 测试，最后手工运行。

- 同步逻辑（`internal/engine`）用假数据源和假数据库测试。修改任何规则都要加测试，尤其是可能删除数据的部分。
- SQL 要对真实的 PostgreSQL 测试（`MAILLENS_TEST_PG`）。没有在服务器上运行过的语句不算已验证。`internal/store/pg`、`internal/web` 和 `cmd/maillens` 的测试共用临时数据库的登记表（`maillens_registry`，各自创建并删除）：一次只跑一个包（`go test -p 1 ./...`，设置了 `MAILLENS_TEST_PG` 时 `scripts\build.ps1` 就是这样跑的），绝不同时跑两次。
- 访问规则（`internal/access`、`internal/store/pg` 里的范围、`internal/web` 和 `internal/auth` 里的守卫）要对整个矩阵测试：没有登录的人、管理员、普通人、没有地址的人、已停用的账号、读不出来的账号表；对每一种请求（页面、搜索、邮件、附件、文件夹、状态）。修改它们时，必须同时带一个没有这次修改就会失败的测试。对登记表的页面，这个矩阵按邮箱跑，连接真实的 PostgreSQL（`internal/store/pg/multi_test.go`、`internal/web/register_test.go`）：所有者、共享邮箱和私有邮箱、拥有一个邮箱又参与另一个邮箱邮件的人、在两个邮箱里的同一封邮件（以及排在前面的邮箱里这个人看不到的副本）、已读状态、只有所有者能改的模式、状态和它的缓存、每个邮箱的附件文件夹、只对本进程邮箱提供的在 Outlook 中打开。分享也这样测试（`internal/store/pg/share_test.go`、`internal/web/shares_test.go`）：分享给一个人、分享给别人、分享给所有人（包括没有地址的账号），私有邮箱和共享邮箱里的分享，只有请求里每封邮件所在邮箱的所有者才能分享或取消，在两个邮箱里且有分享的同一封邮件，没有分享表的索引，以及分享后页面的缓存。
- 邮件 HTML 的渲染器（`internal/mailhtml`）用敌意的和怪异的输入以及模糊测试（`go test -fuzz FuzzRender ./internal/mailhtml`）来测试。修改一条规则，要在 `TestWhatCanRunIsTakenOut` 里加一个用例（或写一个单独的测试），而检查每一份渲染结果的 `problemsIn` 至少要和这些规则一样严格。真实邮件只能在临时 schema 和临时附件文件夹里用于这件事，而且只报告数量。
- COM 适配层（`internal/source/outlook`）只能在与 Outlook 相同权限级别、且 Outlook 正在运行时才能实际运行；纯逻辑部分（`convert.go`）有单元测试。要明确说明哪些对真实 Outlook 运行过，哪些没有。
- 会写入 Outlook 的代码（创建、移动、删除邮件）只存在于 `internal/source/outlook/*_windows_test.go`，需要 `MAILLENS_TEST_OUTLOOK=1`，并且只对临时存储操作（10.9）。程序本身只读取 Outlook，只有一个例外："在 Outlook 中打开"会把一个项目显示在窗口里（`Show`，10.26）。
- 在页面之外起作用的调用，`POST /api/message/{id}/open` 和给 Office 的链接（`POST .../attachment/{pos}/office`、`GET /office/{token}/{name}`），像读取一样放进访问矩阵：没有登录的人、主人、其他人、在另一台电脑上的主人、没有页面脚本请求头或来自其他网站的请求、范围之外的邮件，以及没有登录的页面。把每一项保护逐个拿掉，看有测试失败；一个一直是绿色的测试什么也证明不了。
- 邮件的深色版本（`internal/mailhtml/dark.go`）用对颜色的扫描（对比度、亮度、色相）、颜色写法的表，以及深色文档上的恶意输入来测试。数字看不出一个糟糕的配色：映射改变时，要在浏览器里、在两种主题下看虚构的邮件（一封 Word 邮件、一封通讯邮件）。
- 会删除行的代码（`DB.Duplicates`、`removeGone`）用逐个拿掉它的保护来测试：匹配的依据（Message-ID、主题和正文）、留下哪一条的选择、它必须完整的要求、副本的相关人并入留下那条记录的相关人、保护措施、计数；同步里漏掉新项目的部分（`Engine.dropTwins`、`DB.HeldAsTwin`）也一样：排序、正文、是否完整、已存储的记录绝不会被漏掉。只有两种特殊情形碰到一起才起作用的规则，需要一个让它们碰到一起的测试（读取失败和没有正文的邮件：第一版测试里，拿掉的过滤条件居然没被发现）。拿掉保护后仍然是绿色的测试，并没有测到这项保护。注意，没有东西可删时会被跳过的语句（`rep.Remove == 0`）不会被一个没有东西可删的测试执行到：测试删除的某个条件，需要在必须保留的邮件旁边放一份会被删除的副本。
- 把一条语句改动的行数与数出来的行数相比较的检查，用数据是触发不了的：数数和改动是在同一个事务里做的。要测它，在临时 schema 里放一个触发器，让某一行改不了（对某个 id 用 `BEFORE UPDATE ... RETURN NULL`）；没有它，拿掉这个检查后所有测试仍然是绿色的。
- 未读邮件通知（`internal/hook`、`internal/mailer`、`internal/store/pg` 里关于通知的部分）用假 Outlook、假数据库和假邮件服务器（`internal/mailer/mailertest`）来测试，它的 SQL 对临时 PostgreSQL 测试。把每一项保护逐个拿掉，看有测试失败：时间窗口的两端（等待的时间含端点，最长的时间不含）、收件箱和存储、未读、决定（一封邮件只通知一次，重启之后也一样，记录没能做成时也一样）、发出通知之前对 Outlook 的询问以及每种回答之后的处理、被排除的地址、一次通知和一个小时的上限、尝试次数（服务器的故障不消耗，只有对正文的拒绝才算）、服务器永久拒绝登录之后的等待、读取的范围（只有主人）、邮件可能加进去的头部、在没有加密的连接上发出的口令（只有 `none` 并且是私有网络的地址时才以明文发出，按连接的地址判断）、没有提供的 STARTTLS，以及日志和错误里有什么（没有地址、没有主题、没有正文）。只有真实的 Outlook 才能回答的（扫描给收件箱起的路径、真实邮件的已读状态）由 `TestOutlookInboxAndReadStateOfTheRunningMailbox` 来看（需要主动开启，只读：它要用这个人正在运行的 Outlook，所以先问过再运行，而且只报告数量）；只有真实的邮件服务器才能回答的，在运行过（`maillens hook -test`）之前都没有验证。
- 不要为了掩盖真实失败而修改或削弱测试。

### 5.1 调用其他 agent

可以把工作交给另一个 AI agent：命令行工具，例如 Antigravity CLI `agy`（你所用工具自己的子 agent，按该工具自己的规则来启动）。工作可以是审查、设计、plan、测试用例，或者一部分实现。agent 是帮手：结果仍由你负责，它交回来的东西，和其他任何东西一样，要先检查才能使用。

**做什么。**

- **分析**，只读：审查一个改动、设计或 plan、测试用例或覆盖情况的检查、故障的原因。agent 读一个快照，用文字回答。
- **产出文件**：一部分实现、一个测试文件、一份翻译、一份文档。agent 在一个草稿副本里工作，结果以补丁的形式交回来。

两者都用于值得付出快照、任务书和几分钟等待这些成本的工作：大的或有风险的改动、对设计的第二种看法、可以完整描述的自成一体的部分。日常的小修改自己做更快；产出文件适合边界清楚的小块（一个函数、一个测试文件、一份翻译），不适合横跨很多文件的改动。

如果该工具的说明文件允许（`agy` 是 `agy.md`），每次调用都不需要再向用户要许可。没有这种说明文件的 agent，只有在用户要求时才调用。

**怎么用。**

- 给它一个**快照**，而不是工作目录：仓库之外的一个文件夹（scratchpad），做成它自己的小 git 仓库，里面有 agent 需要的文件和 `AGENTS.md`、一份任务书（`_REVIEW_BRIEF_*.md` 或 `_TASK_BRIEF_*.md`），审查改动时再加上相对上次提交的差异（`_CHANGES.patch`）。基线用 `git show HEAD:<path>` 取，不要用 `git archive`：它会转换换行符，让每个文件看起来都改过。
- 任务书必须写清一切，因为 agent 对这台机器和这次对话一无所知：目标、要读、要改或要创建的文件、本项目中相关的规则（仓库是公开的、只用标准库、文档是双语的……）、不要碰什么、回答的形式，以及它只在自己的文件夹里工作。
- 放在后台运行并设置时间上限（一次调用要几分钟），把它的回答写进文件，之后再读该文件。互相独立的调用可以并行。
- 模型、强度和模式按该工具的说明文件来选。
- **产出文件。** 结果是草稿副本相对其基线的差异。逐行读它，自己把它应用到仓库里（`git apply` 或手工），自己运行 `gofmt`、`go vet` 和测试，并像对待自己写的代码一样对它负责：第 5、6 和 9 节同样适用于它（改动的规则要有测试、文档要有两种语言、只用标准库）。

**规则。**

- **私有的东西不能离开这台机器。** 要假定快照里的一切都可能离开这台机器（agent 可能会搜索网页）。其他 agent 只能拿到本来就可以提交到这个公开仓库的内容：没有 `config\maillens.json`，没有日志，没有邮件和附件（虚构的测试邮件可以，真实运行里的邮件不行），没有数据库密码或连接字符串，没有这台机器的绝对路径或主机名。调用之前，像检查一次提交那样检查快照（第 2、3 和 9.1 节）。
- **agent 绝不在真实的仓库、部署文件夹、数据库或 Outlook 里工作。** 它的工作目录是草稿副本。只在它不能运行命令的模式下启动它（说明文件里会写明是哪种模式），工具有这类规则的话就用规则拒绝它写入重要的地方，并在之后检查草稿副本之外没有任何变化（真实仓库的 `git status` 和之前一样，部署文件夹没有被碰过）。绝不使用批准所有权限的开关或模式（例如 `--dangerously-skip-permissions`），未经用户同意也绝不添加允许它运行命令的规则。
- **要查明工具真正强制了什么，不要想当然。** 一个被称为只读或沙箱的模式或开关，在依赖它之前，先在草稿文件夹里试一试（往文件夹之外写、运行一条命令），并把看到的结果写进说明文件。
- **它的回答是建议，它的补丁是提议。** 两者都不可信：没看懂其中的命令做什么，就不要运行。改动之前，要对着真实代码核对每一条意见，成本低的话就复现一下：意见可能是真的而且重要，可能是错的，也可能只是个人看法。不要因为某个 agent 这么说，就削弱测试或删掉文档里的某句话。agent 对没有运行过的东西（浏览器、Outlook、Windows）说的话，仍然是"未验证"。
- **要在报告里说明。** 最终报告里写明用了哪个 agent、模型和强度，问了什么，交回了什么，每条意见或补丁的每一部分怎么处理（已应用、已修改、已舍弃，以及原因）。agent 的工作不等于运行过的测试。
- **不要循环。** 每个改动只审一轮：不要一直问到回答变成"没发现问题"为止。换一份任务书重来一次之后还不对的部分，自己来做。

**限制。**

- 在允许使用的模式下，agent 不能运行命令（无头模式不能请求权限，所以命令会被拒绝）：它不能编译、不能运行测试、也不能运行程序。它写的东西在你运行之前都是没验证过的；给它文件和补丁，并告诉它不要运行任何东西。
- 它不能查看二进制文件（图片、`.syso`）：这些要自己检查。
- 它对这台机器和这次对话一无所知：任务书必须写清它需要的一切。
- 一次调用要几分钟。专属于 `agy` 的内容（路径、模式、参数、规则、积累的经验）在仓库文件夹里的 `agy.md` 中。该文件不受 git 跟踪（`.gitignore`），同时它也是开关：**如果 `agy.md` 不存在，就说明 `agy` 的额度用完了（用户会把文件删掉）：不要调用 `agy`，也不要重新创建这个文件。**

## 6. 依赖

优先使用标准库。依赖有 `pgx`（PostgreSQL，账号表也用它）、`go-ole`（COM）、`golang.org/x/sys` 和 `go-redis`（登录的会话；其测试使用 `miniredis`）。这些和标准库能完成的事，不要再加新依赖。

## 7. 文档语言要求

所有由 AI Agent 创建或修改的文档都必须是双语：先是完整的英文版，再是完整的简体中文版，结构和技术内容相同。标识符（文件名、命令、配置键、函数名）在两种语言中保持不变。不要仅为翻译而重复相同的代码块。

此要求不适用于源代码、标识符、日志和错误信息、行内注释以及 Git 提交信息（这些使用英文）。

## 8. 文档质量

描述真实的实现，而不是假设的实现。不要把仅在计划中的功能写成已完成，也不要虚构配置键、命令或行为。新增文档时同步更新 `docs/README.md`（索引）。

## 9. 完成标准

写完代码不等于完成。结束前：测试通过，构建可用（`.\scripts\build.ps1`），临时文件已清理，文档与代码一致，需要时已升版本号（`VERSION` 和 `internal/version/version.go`），并报告未解决的问题。提交信息是一行：`vX.Y.Z -- 摘要`。给另一台机器用的包用 `.\scripts\release.ps1` 制作（它绝不会复制 `config\maillens.json`）。

### 9.1 提交与发布

本仓库是公开的。

- 提交信息、拉取请求描述、issue、注释或文档中，不得包含指向 AI 会话的链接，例如 `Claude-Session: https://claude.ai/code/session_...` 这一行，或单独一行的 `https://claude.ai/code/session_...`（某些工具会自动把它加进提交信息和拉取请求描述）。这样的链接会暴露一个私有会话的标识，而该会话里有开发者机器的路径、主机名和设置。请不要写这样的行；如果工具已经插入，提交前要删掉。
- 这条规则只针对链接；`Co-Authored-By:` 等其他署名行不受影响。

## 10. 已知问题与经验

### 10.1 Outlook 的 COM 只有在与 Outlook 相同的权限级别时才能用

调用方是提权的而 Outlook 不是（或相反），以及 Outlook 根本没在运行时，`GetActiveObject("Outlook.Application")` 会失败并返回 `0x800401E3`（MK_E_UNAVAILABLE），创建对象则返回 `0x80080005`（CO_E_SERVER_EXEC_FAILURE）。通过受限令牌去掉管理员权限的进程，完整性级别仍是 High，同样会失败。对于由程序启动、没有窗口的 Outlook，即使权限级别相同，`GetActiveObject` 也会返回 `0x800401E3`。

规则：从普通的、非管理员的终端运行 maillens，启动方式与启动 Outlook 的方式相同。`internal/source/outlook` 会在错误信息里说明这一点。不要试图绕过权限隔离；请用户以正确的级别启动程序。

### 10.2 tsvector 不能超过 1 MB

很长的邮件正文曾让插入失败，报错 "string is too long for tsvector"。生成列只对 `left(body, 400000)` 建索引；完整正文仍然会保存并显示。由 `TestTextThatCouldBreakTheInsert`（3 MB 的正文）覆盖。

### 10.3 "the"、"after" 这类词搜不到

`english` 全文检索配置会丢掉停用词，所以只由这些词组成的查询是空的，什么也找不到。这不是缺陷；网页和命令行都会提示。测试里要用普通的词（曾有一个搜 "after" 的测试因此失败）。

### 10.4 数据库的完整目标要放进同一个连接字符串

`config.Postgres.DSN()` 把完整目标（主机、端口、用户、密码、数据库、超时）构造成一个字符串，由驱动解析。绝不要修改已解析配置的 `Host` 或 `Port`：它的 fallback 列表仍是默认值，驱动会悄悄尝试 `localhost:5432`（在姊妹项目 `dash_go` 中发现）。由 `TestDSNSurvivesSpecialCharactersAndTheDriverParser` 覆盖。可能包含连接字符串的错误要经过 `scrub`。

### 10.5 在 PowerShell 里带重定向启动 PostgreSQL，会一直等下去

`& pg_ctl start *> file`（以及 `Start-Process -Wait`）会让 PowerShell 一直等到服务器退出，因为服务器继承了输出句柄。测试脚本里的临时服务器：用 `Start-Process -WindowStyle Hidden` 启动 `pg_ctl`，不重定向也不等待，用 `pg_isready` 等待就绪，并在 `finally` 里用 `pg_ctl stop` 停止。在 bash 里重定向到文件则没有问题。PostgreSQL 拒绝以管理员身份运行，但 `initdb` 和 `pg_ctl` 会自己去掉权限。

### 10.6 Outlook 的批量表

`Folder.GetTable` 读元数据很快，但会截断长值：正文，以及所有超过 255 个字符的字符串。很长的收件人列表很常见（第一个真实邮箱里超过三分之一的 To 列表更长），所以正文、主题和收件人都从邮件对象读取。Outlook 不认识的列名会让整个扫描失败，而有些看起来正确的名字并不被认识（`urn:schemas:httpmail:datelastmodified`、`urn:schemas:httpmail:senderemail`）：新增列要在真实的 Outlook 上试过。它的日期值是 UTC（`MailItem` 的属性是本地时间）。行按列位置读取（`Row.Item(i)`，从 1 开始），顺序与 `tableColumns` 一致；改一列就要同时改 `col*` 常量。邮件移到另一个文件夹后会得到新的 entry id，所以同步按 Message-ID 和送达时间识别"移动"，而不是重新读取（不按大小：见 10.10）。

### 10.7 PostgreSQL 的解析器会丢掉尖括号之间的内容

`to_tsvector` 会把 `<ABC123>` 当成 HTML 标签丢掉，`<script>` 和 `</script>` 之间的文字也会丢掉。邮件里常把型号、批号和错误代码放在尖括号里（`Lot <ABC123> failed`、`<<<ERROR>>>`），所以它们原先搜不到。因此搜索列和摘要都会先对文本执行 `translate(text, '<>', '  ')`；保存的正文仍保留尖括号。由 `TestIdentifiersInAngleBracketsAreSearchable` 覆盖。邮箱地址（`<jane@example.com>`）和网址不受影响。

### 10.8 系统文件夹的名字是本地化的

中文版 Outlook 把 Sync Issues 叫"同步问题"，把 RSS Feeds 叫"RSS 订阅"，所以一份英文名单什么也排除不了。永不索引的文件夹靠默认文件夹常量（`neverIndexedDefaultFolders`）和隐藏属性（`PR_ATTR_HIDDEN`）识别。`alwaysExcludedNames` 只是补充，用于两者都没有的文件夹。

### 10.9 新建的邮件项会保存到**真实邮箱**的草稿箱

无论它是在哪个文件夹或存储里创建的，`Items.Add(olMailItem)` 加 `Save()` 都会把新邮件放进默认存储的草稿箱：针对真实 Outlook 的测试的第一个版本，把七封虚构邮件放进了用户真实的草稿箱（当场发现，按它们的 Message-ID 标记删除，并已报告）。规则：测试用的邮件在内存里用 `Application.CreateItem` 构造（它不存储任何东西），用 `SaveAs` 写成 `.msg` 文件，用 `Namespace.OpenSharedItem` 打开，再移进临时存储的文件夹；然后检查结果确实在临时存储里（`Parent.StoreID`），每封虚构邮件的 Message-ID 都以 `@maillens.test>` 结尾。`realMailboxSweep` 在每个测试之后到真实的草稿箱和已删除邮件里找这个标记，找到就让测试失败。绝不要为了"看看它去哪儿"而运行会创建项目的探测。

### 10.10 移动会改变大小，不会改变修改时间

用真实 Outlook 测得：把邮件移到另一个文件夹，会得到新的 entry id 和**多几百字节的大小**（测试中是 372 和 432 字节），Message-ID 和送达时间不变，而且**修改时间不变**。后果：移动按 Message-ID 和送达时间识别（没有送达时间时才退回用大小），已存储的行采用新的大小，只看变化的扫描看不到被移动的项目，所以要比较每个文件夹的条目数（`docs/design.md` 第 5 节）。改标记或分类会更新修改时间，也会多几百字节。

### 10.11 表的时间过滤：UTC、整秒、四舍五入

`Folder.GetTable(@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > 'yyyy-mm-dd hh:mm:ss')` 按 UTC 比较，与表返回的时间一样，与本机时区无关（在 +08:00 的机器上验证过）。表报告的是四舍五入的整秒，而 Outlook 保存的更精确，所以恰好在某个项目的那一秒，过滤可能偏向任一边：只看变化的扫描从下限之前 `timeSlack` 开始。被拒绝的过滤条件不能让运行失败：它是 `source.ErrNoFilter`，该文件夹改为完整扫描。

### 10.12 go-ole 把时间当文本传，Outlook 会重新计算隐藏标志

go-ole 传 `time.Time`（它发送的是文本）时，对时间属性调用 `PropertyAccessor.SetProperty` 会报 "Type mismatch"：要按引用传 `ole.NewVariant(ole.VT_DATE, ...)`。附件的隐藏标志（`PR_ATTACHMENT_HIDDEN`）测试里设不了：Outlook 保存项目时会重新计算它，而且它撑不过新邮件经由 `.msg` 文件的往返。所以跳过隐藏附件的规则只是读代码核对的。

### 10.13 maillens 启动的 Outlook，在 maillens 被杀掉之后还会留着

由本程序启动的无窗口 Outlook 随它的最后一个客户端结束。maillens 被杀掉后，Windows 要过几分钟（测试中是 8 分钟）才放开它的引用，期间 `Quit()` 不会生效；`GetActiveObject` 找不到这样的 Outlook，`CreateObject` 能连上。绝不要用 `taskkill` 结束它：打开着的网络 `.pst` 可能被损坏。`MAILLENS_TEST_OUTLOOK_QUIT=1 go test -run TestOutlookQuitHeadless ./internal/source/outlook` 会请它退出。Ctrl+C 和关闭控制台窗口都能让 `serve` 正常结束。

### 10.14 别的 Outlook 打开着的 `.pst` 打不开

共享上的文件可能被另一个 Outlook（另一台机器）打开着：这时 `Session.Stores` 里的这一项会以 "cannot be opened" 失败。这个存储会带警告被跳过，不会从中删除任何东西（没有扫描的存储不会被判断）。0.1.2 的第一次真实运行就遇到了，所以真实 `.pst` 的只看变化扫描和附件没有测量。

### 10.15 水位线属于数据库，只有完整的运行才能移动它

放在配置文件或磁盘上的水位线，会在数据库重建之后让所有旧邮件看不见；越过某封没读到的邮件的水位线（使用 `-limit` 的运行、被中断的运行、被拒绝的删除），会让之后的所有运行都看不到它。`scan_state` 在 schema 里，`saveStates` 只在运行看全了时才执行（没有扫描错误、没有 limit、没有被拦下的删除）。Outlook 还可能迟迟才显示某封邮件，带着很旧的修改时间（离线一段时间后才下载）：文件夹的条目数能发现这种情况。

### 10.16 `Attachment.Size` 不是文件的大小

对一个 26 字节的文件，Outlook 报告 7,987。拿它来做以 MB 为单位的大小限制足够了；保存下来的附件的大小，是写出的文件的大小。

### 10.17 收件人的地址不是 `Recipient.Address`

对公司里的人，`Recipient.Address` 是 Exchange 的可分辨名称（`/O=.../CN=...`）；对从未解析成功的名字，它是空的。`smtpOfRecipient` 先在 `Address` 本身就是 SMTP 地址时取它，然后从 `PropertyAccessor` 取（`PR_SMTP_ADDRESS`，`0x39FE001F` 和 `0x39FE001E`），再从地址条目取（`GetExchangeUser`、`GetExchangeDistributionList`）。没有 SMTP 地址的收件人无法对应到某个人，这封邮件对那个人就是看不见的：`maillens check` 会打印它读到的收件人里有多少有 SMTP 地址。通讯组列表是一个收件人：它的成员不会被展开，所以只有列表自己的地址能匹配。

开发期间没有对真实的 Exchange 验证：纯逻辑部分有单元测试，COM 部分有需要主动开启的 `TestOutlookRecipients` 和 `maillens check` 的 `recipients` 行。

### 10.18 谁能看一封邮件是和邮件一起保存的，读取失败不能让它变少

`messages.people`（发件人和所有收件人，小写）和 `bcc_addrs` 随邮件写入，或由收件人阶段（`readRecipients`）写入；`recipients_done_at` 标记收件人已读过的邮件。收件人没读到的邮件保持待处理。重新读取时读不到收件人，会保留已知的 `people` 和 `bcc_*`，加上邮件现在的发件人（取并集），并清除 `recipients_done_at`，让这个阶段重新读取，并用真实的名单替换（`Upsert`）：读取失败绝不会让任何人失去一封邮件，也不会让这封邮件逃出这个阶段。这个阶段连续失败 10 次就停下（Outlook 没在应答）；后台同步保存的 `engine.RetryMemory` 会让失败过的邮件在接下来的 3 次运行里被排除，这样队伍最前面几封永远失败的邮件就不会让每一次运行都停下来。0.1.4 之前索引的邮件在 `people` 里只有发件人（迁移 3）；其余的由这个阶段补上，从最新的开始，按 `attachments.slice_minutes` 的时间片进行，所以在它完成之前，人们能看到的比最终的少。

### 10.19 Content-Security-Policy 禁止内联脚本和样式

`default-src 'self'` 会让内联的 `<script>`、`<style>`、`style=` 属性和 `on...=` 处理器不执行。模板把数据放在 `<script type="application/json">` 里交给脚本（页面的文字在 `ml-i18n` 里），颜色放在 CSS 文件里，标志是由 `data-theme` 选择的两个 `<img>`（`<picture>` 跟随的是系统的主题，不是人在页面上选的主题）。`internal/web` 里的 `TestNoPageUsesInlineScriptOrStyleOrAnotherSite` 和 `drawingProblems` 会检查这一点。有一个例外：搜索页里有一个隐藏的、没有 `src` 的、带 `sandbox` 的 `<iframe>`，用来显示一封邮件的文档（10.22）；测试恰好只允许这一个，任何地方都不允许其他框架。

### 10.20 在反向代理后面，程序在 `web.base_path` 之下应答

代理要保留前缀（`proxy_pass http://127.0.0.1:8765;`，地址后面不带路径）：程序按它路由，Cookie 和链接里也带着它。`X-Forwarded-For` 只对来自 `web.trusted_proxies` 里地址的连接才被相信（Windows 登录要把浏览器的地址与单点登录服务记录的地址比较）；`X-Forwarded-Proto: https` 只决定 Cookie 的 `Secure` 标志（取这个头的第一个值）。带有代理痕迹（任何转发头）的请求，无论它声称的地址是什么，都绝不会被当成运行 maillens 的那台电脑上的浏览器：这条规则防止一个忘了传递客户端地址的代理，让陌生人发起一次由坐在电脑前的人来完成的 Windows 登录。设置了 `auth.redis.host` 时会话在 Redis 里；否则在进程的内存里，重启会让所有人退出登录，而且只有一个进程能提供这个页面。

### 10.21 先检查一段文本是不是地址，再转成小写

`strings.ToLower` 会把每个无效的 UTF-8 字节变成 U+FFFD，那是一个有效字符，所以在转小写之后才做的检查，会接受它本该拒绝的东西（`model.ValidAddress` 的一个测试发现了这一点）。先检查原始文本，再规范化。什么算地址只在一个地方决定（`model.ValidAddress`），并用于一封邮件的人、一个人的范围（`MailOf`、`Matchable`、`scopeCond`）以及"账号没有地址"的提示：账号表里的占位符（如 `-`）不是地址，带逗号、空格或第二个 `@` 的文本也不是。

### 10.22 邮件的 HTML 需要两道墙，沙箱里的框架不发送 Cookie

`internal/mailhtml` 去掉能运行或能加载的东西，但清理器绝不是唯一的墙：文档带着它自己的策略提供（`internal/web/mailview.go` 里的 `mailDocumentPolicy`：`default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`），并显示在 `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">` 里。做的过程中发现了两件事。（1）沙箱里的框架拥有不透明的来源，它发出的请求不带 Cookie，所以对本站图片（`<img src="/api/...">`）的请求会被拒绝：图片是以 `data:` 地址放进文档的（每张最多 8 MB，总共最多 24 MB）。（2）去掉一些东西，剩下的可能拼成新的东西：注释去掉后 `<<!--x-->/script>` 会变成 `</script>`，样式里的 `@import` 去掉后 `</st@import a;yle>` 会变成 `</style>`。所以剩下的文字会被转义（`<` 写成 `&lt;`，在样式里写成 `\3c `），`TestWhatCanRunIsTakenOut`、`TestWhatIsTakenOutOfAStyleCannotLeaveItsEndBehind` 和 `FuzzRender` 用发现过的用例检查这一点。搜索页的脚本在打开一封邮件时给框架设置地址；页面测试允许这一个隐藏的、带沙箱的框架，不允许其他框架。

### 10.23 邮件的已读状态在 `PR_MESSAGE_FLAGS` 里

对真实 Outlook 测得（最大文件夹的 1,793 行）：`PR_READ`（`0x0E69000B`）作为列被接受，但对每一行都给不出值；`urn:schemas:httpmail:read` 给出一个数字，就是邮件标志，不是布尔值；名字 `UnRead` 给出布尔值。`convert.go` 读取 `PR_MESSAGE_FLAGS`（`0x0E070003`；它对邮箱和 `.pst` 的每一行都给出了数字）并取第 0 位（`MSGFLAG_READ`）：该位清零的数字表示未读；没有值，或者值是别的类型，都按已读处理（`isUnread`），这样就绝不会凭猜测把邮件说成未读。真实的 50,636 行里没有一行是未读的，所以清零的位从未在真实数据里见过：在只相信代码之外再多信一点之前，请在 Outlook 里把一封邮件标为未读，再运行 `maillens check`（它的 `layout` 行会在读到的邮件中数出未读的邮件）。已读状态是所有者的，只给管理员看（第 2 节）。

### 10.24 邮件里的图片按 content id 找，或者按名字找

HTML 用 `cid:<id>` 引用图片，具有该 id（`PR_ATTACH_CONTENT_ID`，`0x3712001F`）的附件就是这张图片。旧邮件和其他程序发出的邮件，附件没有 id，这时引用是 `name@01D9...`：文件名等于 `@` 之前那部分（`image001.png`）的附件就是这张图片，Outlook 自己也是这样匹配的（在一个 `.pst` 的 250 封邮件样本里：575 个不同的引用，409 个按 content id 找到，另有 96 个按名字找到，70 个没有找到图片）。名字绝不会抢走有自己 id 的图片（`matchInline`）。邮件里的图片大多是隐藏附件（10.12），所以不在附件列表里：它们单独保存（`message_inline`），`maillens gc` 认识这张表，所以排版正在显示的文件绝不会被删除。图片按内容而不是按名字接受（`mailhtml.DetectImage`：PNG、JPEG、GIF、WebP、BMP；绝不接受 SVG）。

### 10.25 迁移 4 让下一次运行扫描一切，排版阶段要花几个小时

迁移 4 的最后一条语句清除水位线和上次完整扫描的时间，所以下一次运行会完整扫描每个文件夹，并得知哪些邮件未读；对于大的 `.pst`，这就是第一次运行的代价（Outlook 要忙于应答几分钟）。已经索引的邮件的排版，随后由同步的一个阶段读取（缓存邮箱上约每秒 10 封，大的索引要几个小时），最新的在前，按 `attachments.slice_minutes` 的时间片进行；在此之前邮件只显示文字。HTML 保存在数据库里（平均每封邮件 15 KB），图片保存在附件文件夹里，所以更新之前要看一下剩余空间。没有 `attachments.dir` 时，这个阶段不会运行。

### 10.26 在 Outlook 中打开一封邮件，不等于读取它

`Show`（`internal/source/outlook/show_windows.go`）用 `GetItemFromID` 取出项目，再调用 `Display`。（1）这个窗口是运行程序的那台电脑屏幕上的真实窗口，所以这个按钮只给主人、只在那台电脑上，而它的测试也不能留下窗口：实机测试会在前后数一数 `Application.Inspectors` 里的窗口，用**项目自己报告的** entry id 找到新窗口，并且只关闭之前不存在的窗口；这个人自己的窗口绝不碰（测试的第一个版本找不到自己的窗口，把它留着没关，只好事后清理）。（2）批量表给出的 entry id（测试里是 48 个十六进制字符）和项目自己报告的（140 个）不是同一段文字；`GetItemFromID` 接受前者，而比较 id 时必须用后者。（3）Outlook 可能把这次打开当作这个人在读邮件：一封未读的邮件可能被标为已读（没有试过：实机测试用的是已经读过的邮件；请照做，绝不要为了测试去打开未读的邮件）。（4）Outlook 必须以与程序相同的权限级别在运行；这个按钮绝不会启动它。（5）窗口可能在浏览器后面出现；程序只是请求查看窗口激活。

### 10.27 Office 自己取文件，而且没有 Cookie

Dash 应用打开 Office 文件的办法，是通过 `ms-excel:ofe|u|<地址>` 把一个地址交给它，由 Office 自己下载文件。本程序的下载需要会话，Office 没有，所以页面先去要一个链接（`POST`），程序把一个随机令牌放在内存里十分钟，只对一个附件和一个人有效。要点：地址的最后一段必须是带扩展名的文件名（Office 靠它判断类型；服务器忽略它）；地址会经过反向代理并进入它的日志，所以令牌只活十分钟；应答没有 `Content-Disposition`，和 Dash 应用的文件一样（Office 是否会拒绝带 `attachment` 的应答，没有试过）；应答的类型来自一张 Office 类型的表，其他一切都是八位字节流，绝不会是 `text/html`、`text/xml` 或 `image/svg+xml`，无论配置里的列表怎么写；链接在使用时会再按账号检查一次。地址方案由 Office 在读邮件的人的电脑上注册（`ms-excel`、`ms-word`、`ms-powerpoint`）；`outlook:` 并不是 Outlook 注册的，这就是第一版的"在 Outlook 中打开"什么也不做的原因。

### 10.28 邮件的深色版本按用途改变颜色

颜色在 OKLab 里改变，按文字、背景或边框分别处理（`internal/mailhtml/dark.go`）。做的过程中发现的事：（1）已经适合深色页面的颜色必须**原样**回来；第一个版本把每个颜色都重建了一遍，把海军蓝 `#003366` 变成了 `#093461`。（2）OKLab 的亮度不是 WCAG 的对比度：同样亮度的紫色或蓝色比灰色暗得多，所以文字颜色与页面还要保持 4.7 的对比度（测试里的扫描发现 `#e10fff` 只有 4.34）。（3）别让页面颜色陷进循环：文字函数需要它，而它由背景函数做出，所以背景是单独的一个函数（Go 不允许初始化循环）。（4）老式 HTML 的属性（不带 `#` 的 `bgcolor="FFFFFF"`）要按浏览器的读法来读（"旧式颜色值的解析规则"），否则被改变的颜色就不是原来显示的那个。（5）图片不是颜色：透明底上的黑色标志在深色页面上仍然是黑的；答案是"原始颜色"按钮，而不是滤镜。

### 10.29 同一封邮件出现两次：什么让它们成为同一封、留哪一份，以及为什么删除需要同步的配合

备份到 `.pst` 的邮件在索引里是两条记录，被投递给发件人自己的邮件也是（10.31）。（1）匹配的依据是 Message-ID、主题的前 255 个字符和完整的正文（`internal/store/pg/duplicates.go`）；不包括大小，因为副本不会保持原来的大小（被移动的项目也一样：`moveKey`），也不包括送达时间，因为投递的那份比发送的那份晚。到 0.1.7 为止，依据是 Message-ID、精确到秒的时间和主题，而且同一个存储里的邮件绝不互相匹配；现在同一个存储里放了两次的邮件也算同一封。依据需要全部都有：两封没有 Message-ID、或者没有时间的邮件，其余都相同，也是两封邮件（测试的第一个版本里没有这样的一对，所以改动过的 `WHERE` 居然没被发现）；读取失败的邮件没有可比较的正文，不参加匹配（它的空正文不是一封本来就没有正文的邮件的空正文）。（2）邮箱保留这封邮件，其次是最先到达的那条，再其次是 id 最小的。保留邮件的那条记录必须读取完整（`completeCond`）：文字、收件人（谁能看到这封邮件）以及（在数据文件里时）排版和附件，因为数据文件可能离开 Outlook，那时什么也读不到了。（3）**只删除是不能持久的。** 被删除的行，对仍在 Outlook 里打开的 `.pst` 的下一次扫描来说就像新项目（文件夹的数量与上一次运行留下的不符，所以这个文件夹会被完整扫描），同步会把它们重新读取并索引，对大型备份来说是几个小时的工作。所以，当索引里已经完整地有来自另一个存储的这封邮件时，同步会漏掉数据文件里的新项目（`Engine.dropDuplicates`）；每次完整扫描都会重新决定；无法得到答案或者另一份副本已经不在时，照常索引这个项目。它绝不漏掉已经存储的项目，也绝不会为了数据文件里的记录漏掉邮箱里的项目。自 0.1.9 起，第二条规则 `Engine.dropTwins` 在索引里已经有同一封邮件（Message-ID、主题和正文相同）、而且那条记录先到达时，也会漏掉邮箱里的新项目（10.31）。（4）删除是在删除邮件文字：它先出报告（不带 `-apply` 的 `maillens dedupe` 不改动任何东西），持有同步的锁，使用同步的保护措施（同样的数字：`engine.MassDelete`），作为一个事务运行，并检查删除的数量等于数出来的数量。（5）它做不到的事：它无法知道 Outlook 把邮件复制进 `.pst` 时是否保留 Message-ID、时间和主题（已知移动会保留前两项；复制没有对着真实 Outlook 试过），而没有 Message-ID 的邮件永远不会被匹配。如果在真实的索引上删除之后仍然剩下很多副本，先看报告里"差一点就匹配"和"相似的"那两行，再考虑改变匹配依据。（6）只有被删除的副本用过的附件文件会留到 `maillens gc`；不要在删除时去删它们，因为一个文件由所有带着它的邮件共用。

### 10.30 账号自己发出的邮件没有发件人地址：怎样识别，以及什么不能猜

Outlook 在账号自己发出的大部分邮件（"已发送邮件"里的副本）上不记录 `PR_SENDER_SMTP_ADDRESS`，普通的发件人地址只是 Exchange 可分辨名称（对着真实 Outlook 测量，只数数："已发送邮件"的 138 项中有 126 项，其他文件夹的 2,089 项一项也没有）。（1）唯一安全的规则是 `internal/source/outlook/convert.go` 里 `senderAddress` 的规则：SMTP 属性优先，其次是普通的 SMTP 地址，只有**账号自己的** Exchange 地址（`Session.CurrentUser.AddressEntry.Address`，不区分大小写地比较）才得到账号的 `PrimarySmtpAddress`。绝不要在扫描里按显示名称去补：姓名不是身份。`maillens fixsenders` 只能按姓名，因为 Outlook 里不再打开的数据文件无法再次扫描；这是更弱的规则，所以除非给出 `-all`，它只改姓名是主人的地址在索引里已经使用过的那些邮件，并且报告会列出其他姓名。（2）`search` 是由 `sender_name` 和 `sender_email` 生成的列：每次更新 `sender_email` 都会重新生成这一行的 tsvector，正文也包括在内。这是对的（地址变得可以搜索），也是这条命令的代价（几万封要几分钟）；`UpdateMeta` 不碰这一列，必须保持这样。（3）`people` 必须包含发件人：受限的人是按它来匹配的。更新发件人时加入小写的地址，不移除任何人（`UpdateSenders`、`FixSenders`）。（4）没有发件人的读取不能把它拿走：upsert 写 `sender_email = EXCLUDED.sender_email`，并且在收件人读过时替换 `people`，所以扫描没有发件人时 `fetchAll` 保留已存储的那个（Outlook 太忙没能说出账号是哪个，或者这一行被 `fixsenders` 改过）。（5）同步的补全只对扫描列出的项目做：只看变化的扫描列出有变化的项目和靠近水位线的项目，所以没有变化的已存储邮件要等下一次完整扫描。这就是为什么还要有这条命令。（6）页面说一个人在邮件里是什么身份（`roleCol`、`Hit.Role`），是在 SQL 里对结果这一页决定的，顺序是发件人、收件人、抄送、密送、相关，依据是为**显示**而保存的 JSON 形式的收件人和 `bcc_addrs`；它只关于提问的人，不关于任何别人，也绝不决定这个人能看到什么（那是范围的事）。JSON 为空的邮件（内容阶段还没读过它，或者读不了）最多算"相关"。（7）查看面板让出位置，靠的是 `body.has-viewer` 存在时 `.ml-stage`（search.css）的 `padding-right`，窗口至少 1,600 像素；它的宽度就是 `.ml-viewer` 的 820 像素。两处要一起改（有测试检查这个数字只出现一次），并且要在浏览器里看一看：页面是否在剩下的空间里居中、是否变窄，单元测试看不出来。

### 10.31 发给一个包含发件人自己的群组的邮件，在存储里有两份，Message-ID 相同

对真实邮箱测量的结果（只有数量：没有姓名、地址或文字）：2,228 项中有 10 封邮件出现了两次，总是"已发送邮件"里的一份，加上被投递到同一个邮箱的另一个文件夹里的一份。每一对的 Message-ID、主题和正文都相同；投递的那份比发送的那份晚 0 到 81 秒到达（已发送项目的时间就是发送的时间），大小从来不同（看过的那一对里，投递的那份大一倍）。另外 11 组发件人、主题和分钟都相同、但 Message-ID 不同的项目是不同的邮件（11 组里有 10 组正文不同），所以按发件人、主题和时间匹配不是一条规则。（1）依据里有正文，没有时间，也没有大小（10.29）：带着时间的依据，恰好把这样的一对对留在了结果里，而发送的副本和投递的副本在大小上从来不会相同。（2）最先到达的那份留下：在"已发送邮件"里那就是有密送名单的那份，而邮箱胜过数据文件。删除时副本的相关人会并入留下那条记录的相关人，这样密送名单里的人不会因为点了他们名字的那份副本被删而看不到邮件。（3）同步必须把第二份漏掉，否则下一次完整扫描会把删除的副本带回来（它的行看起来是新的）。这样的一对大多在同一次运行里都是新的（投递的那份在发送的那份之后几秒钟到达，而一次运行要几分钟），所以 `dropTwins` 也在这次运行的新项目里找，并且不管扫描的顺序，留下最先到达的那个（计划是最新的在前，所以投递的那份排在发送的那份前面）。为此要读出项目的正文，只读 Message-ID 和主题上有对应项目的那些：不会只凭 Message-ID 就相信。（4）被漏掉的那份副本所在的文件夹，对这封邮件来说丢了（限定在那个文件夹里的搜索找不到它），它的未读状态也一样；这是"留一份"的代价，README 里写明了。（5）不知道的：真实数据文件里的那些对，正文是否也相同（邮箱里的 10 对是相同的），以及有意放在两个文件夹里的邮件在真实索引里是什么样子（0.1.7 放着不管，0.1.9 在 Message-ID、主题和正文相同时也会删除它们）。

### 10.32 结果的数量：在范围之内计算，只有页面自己说不出时才去数，并由页面来纠正

（1）一次搜索找到的邮件数量（`SearchResult.Total`、`/api/search` 的 `total` 和 `pages`）和结果一样，是对邮件的一次读取，它自己的语句里也带着范围：`buildCountSQL` 的条件取自 `searchWhere`，这是构造这些条件的唯一地方，范围排在最前。忘了范围的计数，会告诉一个人有多少不属于他们的邮件；一旦如此，`TestTheTotalCountsInsideTheScope` 和 `TestTheCountIsLimitedToTheScope` 就会失败。（2）大多数搜索一页就放得下，所以页面自己能说出这个数字时就取自页面（什么也没找到；包含结果末尾的那一页；按相关度搜索的每一行都带着的候选项数量），只有后面还有一页、或者这一页超出了末尾时，才用一条语句去数（`DB.totalOf`）。一个没有连接的测试证明了其他情况不会运行任何语句；不要让它每次都去数。（3）按相关度搜索只对最新的 `search.max_candidates` 个匹配结果排序：它的总数就是排过序的那些（`Truncated` 说明被截断了，页面显示 `5,000+`），它的计数带着同样的上限，它的最后一页就是排序结果的最后一页。"40,000 个匹配"这样的数字，会给出显示不出来的页。（4）超出末尾的页没有行，所以页面上没有任何东西说明结果到哪里为止：这要靠计数来说明，而没有结果的那一页的响应，不能把这一页自己的位置当成这方面的依据（`pagesOf`、`shown > 0`：第一个版本对一次什么也没找到的搜索的第 1,001 页，说有 25,000 封邮件）。页面和计数是两条语句，同步可能在两者之间加入邮件，所以两者不一致时，以已经送出的那一页为准。（5）地址里的页码由 `maxPage`（20,000）限制。它必须保持在最大索引的最后一页之上（每页 50 封时一百万封邮件）：被它取代的 1,000 页的上限，会让**末页**在 50,000 封邮件起变成一个错误。（6）页面的脚本（`search.js`）没有 Go 测试。其中要紧的行为（输入的页码取整并保持在第一页和最后一页之间，已经打开的那一页不会再次请求，地址里超出末尾的页显示最后一页，只有一页时两个翻页栏都隐藏，不是数字时不使用它）是在 Edge 里、用虚构邮件、在两种语言和两种主题下看过的，只是手工验证的：修改它时要再看一遍（为此，在 `internal/web` 里写一个一次性的测试，用装着虚构邮件的读取器提供真实的处理函数就够了；用完就删掉）。

### 10.33 未读邮件通知：它必须保持什么样子，以及做它的时候发现了什么

（1）这是邮件文本离开这台电脑的唯一地方（第 2 节），所以它的每一部分都很窄，而每一处收窄都有一个拿掉它就会失败的测试（第 5 节）：只有主邮箱的收件箱（不含它的子文件夹，不含 `.pst`）、未读、至少在 `after_minutes` 之前且在 `max_age_minutes` 之内收到（第二个限制让周末积压的邮件，或打开通知那天积压的邮件不会被发出去）、每个 hook 对每封邮件只有一个决定、被排除的地址（通知自己的和账号自己的：回到这里的通知会变成关于通知的通知）、一次通知最多 20 封邮件、一个小时最多 30 次通知。（2）索引只和上一次同步一样新，所以在通知发出之前，会对每封邮件向 Outlook 问一次（`Watcher.Unread`）：读邮件项的标志，方式和扫描一样，读不到标志时读 `UnRead` 属性；不知道的回答是错误，绝不是"已读"（`flagsUnread` 说明它是否知道，而扫描用的 `isUnread` 不需要知道）。真实邮件的已读状态从来没有见到过被清除的情形（10.23）：需要主动开启的 `TestOutlookInboxAndReadStateOfTheRunningMailbox` 会对真实收件箱里最新的邮件比较表里的值和邮件项里的值，并在它只看到已读邮件时说明这一点。（3）收件箱不是一个名字（中文版 Outlook 叫它"收件箱"），而是存储的默认文件夹，要紧的是它的路径与扫描给这个文件夹的路径**完全一致**（`FolderPath` 经 `RelFolderPath` 处理），因为向索引要的就是这个路径，别的都不要：相差一个字符的路径找不到任何邮件，也不会说什么。实时测试检查收件箱是 `Folders` 列出的文件夹之一。（4）与邮件服务器的对话要有一个取自真实时钟的期限：第一版取自给邮件标日期的那个时钟，而一个把这个时钟固定在过去的测试，让每一次发送立刻超时。（5）SMTP 服务器的回答会重复它拒绝的地址（`550 5.1.1 <jane@...>`），所以 `mailer.Error` 只带着阶段和代码，不带回答的任何内容，而 `Notifier.clean` 在记录任何错误文字之前，把已知的地址（通知的、账号的、被排除的那些）从中拿掉；测试在两种情形里给它含有这些地址的错误文字。（6）尝试次数：Outlook 回答不了的邮件，只有在同一次检查里 Outlook 能回答别的邮件时才消耗一次尝试；否则一个忙碌的 Outlook 会一次放弃三封最旧的邮件。Outlook 回答过的邮件，它的尝试次数要保留，因为服务器拒收的通知也在计这个数：第一版在每次回答之后都把它忘了，所以服务器拒绝的邮件永远不会被放弃。服务器的所作所为不是邮件的错（0.2.3）：最早的版本把每一次发送失败都计数，所以邮件服务器停了三分钟，或者某项设置写错了（主人第一次真实运行时：缺少 STARTTLS），那段时间的邮件就被永久放弃，也没有任何办法找回。现在由 `mailer.Error.ServerTrouble` 决定：连接、安全、问候、登录、发件人和收件人的失败，以及临时性的应答，都不消耗尝试，只要邮件还比 `max_age_minutes` 新就一直等着；只有对正文的永久拒绝（对数据的 5xx），或者不能确认是服务器问题的错误（安全的默认：一个永远重复的失败必须有个了结），才算数。这套分类放在 mailer 里（阶段是它定义的），用一张每条边界两侧都有的表来测试，也用假服务器真正会做出的对话来测试。永久被拒绝的登录会让服务器被搁置 `LoginRetryEvery`（每分钟拿错误的口令去试，可能把账号锁住或让地址被封），而且搁置只针对发送：读取 Outlook 怎么说照常进行。（7）服务器收下了而没能记录的通知，会在进程里被记住，并在下一次检查开始时记录，如果那时还是做不到，这次检查就在问任何别的东西之前结束（`settle`）；中间崩溃可能再通知一次，选择它是为了不丢邮件。（8）口令走加密的连接，只有一个由主人决定的例外（0.2.2：他自己局域网里的邮件服务器没有 TLS，又要求登录）：`security` 为 `none` 时，口令以明文发送，只发给本机或私有网络的地址，不发给别的地址。没有提供 `starttls` 仍然在登录之前就结束对话（不退回明文）。决定依据连接实际的地址（`remoteOnOwnNetwork`），绝不依据 `smtp.host`，因为名字可以指向任何地方；它在 `send` 里只做一次，交给 `plainAuth` 和 `loginAuth`（`clearOK`），它们在写出口令的第一个字节之前就拒绝（标准库的 `smtp.PlainAuth` 只按名字认得这台电脑，所以程序有自己的两种）。测试到不了公网地址，所以 mailer 有一个接缝（`Mailer.dial`），测试通过它给连到自己服务器的连接一个想要的远端地址；地址的分类有一张表，每条边界的两侧都有（172.15 和 172.32、100.63 和 100.128、192.167 和 192.169、写成 IPv6 的 IPv4、不是网络地址的地址）。检查不能因为客户端的名字不同而被跳过的那个测试仍然在：用 `clearOK` 为 false 去要 `auth`（用名字 `mail.example.com` 建立的客户端）。（9）邮件里写的东西，每项占一行放进通知的正文（控制字符、分隔符和会改变文字顺序的字符变成空格；主题 300、姓名 120、地址 200 个字符），绝不放进头部：主题行是一个数字，含有换行的头部值会被拒绝。（10）`maillens hook -dry-run` 读真实的索引和 Outlook 并打印数量，`-test` 发一封固定的测试邮件：这两个是人在打开通知之前试用它的办法，而测试从不对任何真实的东西运行它们。（11）只有命令才会设置的开关（`-dry-run`）不会被库的测试碰到，把它拿掉之后所有测试仍然是绿色的：所以试运行用的 notifier（`newDryRunNotifier`）根本不被交给邮件服务器，这样发送是不可能的，而不只是被关掉了，并且有一个测试去看命令构造出来的那个 notifier。（12）一个会话的 PostgreSQL 咨询锁，同一个会话可以再取一次，而连接池又会把持有它的那个连接交回来：释放时留下的锁只有别的会话才看得到，所以 `LockNotices` 的测试在释放之后同时用三个连接去取这把锁。（13）通知的第一轮变异测试，在一套为这些保护而写、全是绿色的测试里发现了 11 处缺口（只有组装文字的单元测试才看得到的截断、每次检查都失败的查找、标准库已经使之多余的头部检查）：修好之后要再来一轮，而且在把一个"幸存者"说成脚本的错误之前，先去看它。（14）和客户端出自同一个人之手的假服务器，会和客户端保持一致，即使两者都错：所以构建出来的程序还对着一个另外根据 RFC、用另一种语言写的小 SMTP 应答程序试过（PLAIN、LOGIN、错误的口令、没有提供登录、必须登录）。它不是仓库里的测试，但凡是说一种协议的东西，都值得这样做一次。（15）第一次真实运行（主人的日志，2026-12-04）显示了假对象显示不出来的东西。从索引经过收件箱路径、未读标志、再到向 Outlook 询问的整条路径，在真实邮件上是通的：通知找到了三封真实的未读邮件，Outlook 也确认了它们。一个用不了的邮件服务器在三分钟之内把这三封邮件永久放弃了（所以服务器的失败不是邮件的一次尝试，见（6））。同一条警告在每次检查时都被记了一遍：检查返回的错误是在 `Tick` 结束之后才被报告的，所以 `Tick` 结尾对"上一个问题"的清除，让它每次看起来都是新的（现在 `Tick` 把返回的错误算作故障）。凡是要长时间重试的东西，都需要一个测试去看一个重复失败的日志，而不只是它的第一行。（16）邮件服务器的登录名不是要排除的地址（0.2.4）。到 0.2.3 为止，`newUnreadNotifier` 还会排除 `smtp.user` 的邮件（当它是个地址时），把它当作通知可能来自的又一个地址；但登录名常常是一个服务账号，而 2026-12-06 主人真实邮箱收件箱里一封来自主人邮件服务器登录名的未读邮件被排除了，没有人得到通知（是用一条只输出发件人类别和结果的索引查询发现的）。一封回到这里的通知自称来自的是 `smtp.from`，它仍然在名单里；邮件服务器如果把通知的发件人改写成登录名，转发回来的通知就会漏过去，这样的循环只有 `MaxNoticesPerHour` 能结束。登录名被放回去时，`TestTheLoginOfTheMailServerIsNotLeftOut` 和修改过的那个名单测试会失败（放回去试过，确实失败）；没有主人的决定，不要把既不是通知自己的、也不是主人的地址加进名单。

### 10.34 自动更新：它必须保持什么样子

开启 `update.enabled` 的 `maillens serve`（docs/auto_update.md；代码在 `internal/selfupdate`（从作者的另外两个程序复制而来）和 `cmd/maillens/update.go`）。（1）launcher 不打开端口也不连数据库，从不替换自己；它通过服务的标准输入（每行一个命令）和标准输出（每行一个带 `event` 键的 JSON 对象；服务输出的其他行会原样转到控制台）与服务对话，所以 `serve` 不能打印这样的 JSON 行。（2）接管端口的服务只在收到 `confirmed` 时才开始同步和通知，被替换的服务会停掉它们：绝不能让两个进程同时运行它们。（3）健康检查接口（`<base>/api/health`）不在登录和 Host 检查之内，只返回状态和版本。（4）`check -update` 是新程序在放到位之前必须通过的检查：它不能碰 Outlook，也不能改动任何东西。（5）只接受清单用 `update.hmac_key` 签了名、程序就在清单旁边的发布；这把 key 绝不能出现在日志、测试输出或发布包里。（6）被替换的服务会等它保持着的连接，最长到网页服务器的空闲超时（2 分钟）：测试替换时要设一个很短的空闲超时，否则会一直等。（7）交换成功后会删掉下载的 `maillens.new.exe`；取代 `maillens.exe` 的副本由 `PrepareNext` 生成，因为杀毒软件或文件夹窗口可能占着下载的文件。（8）修改切换过程后，要用真实程序演练来验证（两个只用 `-ldflags "-X maillens/internal/version.Version=..."` 区分版本的构建、一个替身坏程序、临时 PostgreSQL、一直发请求的客户端）：单元测试看不出被拒绝的连接。

### 10.35 复制索引：PostgreSQL 不会告诉你的事

（1）`CREATE SCHEMA IF NOT EXISTS` 先检查数据库上的 CREATE 权限，再看 schema 是否存在：管理员给了一个 schema（但没有数据库 CREATE 权限）的用户会被它拒绝。所以 `migrateTx` 只在 schema 不存在时才创建它（0.2.8；之前 `migrate`、`sync` 和 `serve` 遇到这样的 schema 会失败）。（2）没有 USAGE 权限的 schema 里的名字（`to_regclass('"s"."t"')`、转换成 `regclass`）会报错，而不是返回 NULL：查看别的 schema 要通过 `pg_class` 和 `has_schema_privilege`，检查同一个邮箱时就是这样做的。（3）COPY 不能写生成列（`message.search`）：列取自 `pg_attribute` 中不带 `attgenerated` 的那些，由目标重新计算这一列。（4）id 是原样复制的，所以要用 `setval` 把序列设到源的位置（`last_value`、`is_called`），它可能比最大的 id 还靠前。（5）行数的检查（COPY 写入的行数、提交前目标里的行数）用数据触发不到：`TestCopyIndexChecksTheRowsItWrote` 通过临时库的事件触发器给新 schema 的表加上触发器。

### 10.36 登记表：PostgreSQL 和查询规划器会怎么处理它

（1）`INSERT ... ON CONFLICT` 即使是更新也会用掉自增标识列的一个号：登记表只有 4095 个号，而每次启动都会登记，所以 `Register` 先更新，没有更新到时才插入。（2）多个邮箱的搜索是每个邮箱一部分的 `UNION ALL`。一页按时间索引的顺序选出（`received_at DESC NULLS LAST, id DESC`）：如果这个 `ORDER BY` 里有各部分的常量列（邮箱编号），规划器会把所有邮件排序，而不是合并各个索引。一页的行用 `LATERAL` 各部分来描述，每部分只看自己的邮箱（`outer.mb = n AND m.id = outer.id`）；把这一页直接和并集连接时，规划器会对整个并集排序（7 万封邮件要 330 毫秒，而不是 13 毫秒）。（3）排在前面的邮箱里同一封邮件的副本，用带 `OFFSET 0` 的 `NOT EXISTS` 去掉：没有它，规划器会把它变成两张整表的哈希反连接。（4）在这种页面上，回答"管理员"（`"*"`）的缓存是错的：一个邮箱的所有者不是另一个邮箱的所有者（`scopeKey` 写出了每个邮箱）。（5）把 nil 的 `*pg.Multi` 或 `*attach.Dir` 放进接口后，接口不是 nil：`serve` 和 `mailboxFiles.of` 返回的是 nil 接口。

### 10.37 分享：范围、查询规划器、标签

（1）分享的条件是 `m.id = ANY (ARRAY (SELECT message_id FROM share WHERE grantee = ANY ($keys)))`：不依赖行的子查询的 ARRAY 是 init plan，每条语句只读一次，在去副本的 `NOT EXISTS` 里也是；如果改成每行一个 `EXISTS`，邮箱里的每封邮件都要查一次分享表（三个邮箱共 7 万封编造邮件：带分享一页 4 到 43 毫秒，不带分享 2 到 15 毫秒）。（2）有了这些对象，每个登录的人在每个有分享表的邮箱里都可能看到东西：对他们来说 `Scope.Nothing` 是 false，所以"一个人能看到不止一个邮箱"（决定"邮箱：……"标签）数的是这个人能看到全部或与自己相关的邮件的邮箱（`mailboxLabels`），不是可能看到分享的邮箱；分享来的结果改标"共享自 ……"。（3）对象只能到达有这张表的索引：解析器不给 `Shares` 为 false 的邮箱对象，`Multi.branches` 和 `Multi.route` 还会再去掉一次，因为登记表是在两个时刻读的（对不存在的表的语句会让整个搜索失败）。（4）结果是否已分享是一页的 `LATERAL` 描述里的一列（`pageRowsOf` 加 `sharedCol`），绝不放进并集，否则并集里的每封邮件都要查这张表。（5）`cleanKeys` 遇到一个坏的对象就拒绝整个请求：不是把它过滤掉，免得一个笔误让分享的人比所有者以为的少。

### 10.40 客户端的提醒和窗口外观（0.3.3）

(1) 提醒用自己那一类租约（`leaseNotice`）：`leaseOf` 检查类别，所以提醒的租约打不开任何存储操作或上传，同步的租约也打不开提醒的请求；一类锁只结束同类中已过期的租约。(2) 网页替客户端发送的提醒只能是它自己写出的：`DueByID` 从客户端自己 schema 的索引里读出指定的邮件（未读、这个钩子还没有决定），`hook.Compose` 写正文，收件地址就是请求里的那一个 `to`，来自 `smtp.from` 和 `to` 的邮件记为跳过，发出的提醒由网页记录，每个邮箱每小时最多 `hook.MaxNoticesPerHour` 封；测试邮件是固定的样例，每个客户端每小时最多 `ingest.MaxTestsPerHour` 封。不要加入发送客户端交来的正文或主题的请求。(3) 带 `Relay` 的提醒程序不读邮件正文（`BodyChars` 为 0）：网页有。(4) 客户端邮件服务器的密码在 `client.json` 里用 DPAPI 保护，从不交给窗口（`NoticeChoice.PasswordSet` 只说明有一个），只对同一个主机和账号保留（`Settings.keepsPassword`）；窗口关于已保存密码的说法从不采信（`StartSync` 和 `TestNotice` 自己重新判断）。(5) 窗口页面不允许内联脚本或样式（它的安全策略）：外观以 `UI.index` 写在 `<html>` 上的属性（`data-theme`、`data-size`）进入第一次绘制，脚本通过 DOM 修改它们；不要加 `style` 属性或内联脚本。(6) 提醒在同步第一次运行之后开始（`runner.firstRun`），随同步结束（同一个 context；同步自己结束时会取消它）。

### 10.39 客户端：必须保持不变的地方

（1）标签 `e2efake`（`internal/client/source_e2efake.go`）把 Outlook 换成 JSON 文件，并换掉开机启动项的名字：只用于端到端测试；`scripts\build.ps1` 和 `scripts\release.ps1` 从不带它。（2）客户端邮箱的要紧事都由网页决定：schema（令牌工号的 `clients.SchemaOf`）、所有者（账号地址）、同步策略；请求里从不指定 schema。（3）除 `lock` 外，每个存储操作都要这个 schema 的租约（`leaseOf` 也检查 schema）；上传也一样。（4）客户端给网页的文件夹必须是共享路径（`isShare`）：网页会打开它来提供文件，磁盘路径会变成网页所在电脑上的文件夹。（5）窗口是 127.0.0.1 上的页面：保留 `ui.guard` 的三道锁（Host、密钥 cookie、修改的请求头）。（6）通知区域图标和 WebView2 共用一个线程：两次窗口之间由 `winUI.run` 处理消息，窗口打开时由 `webview.Run` 处理；其他 goroutine 的操作都通过 `PostMessage` 发给图标窗口。（7）更新时把正在运行的程序改名为 `.old`，用 `-restart` 启动新程序，新程序等待单实例互斥量，而不是显示旧窗口。（8）测试里绝不能按名字结束 `maillens.exe`：这台电脑可能在运行真正的 MailLens；按路径或进程号结束。

### 10.38 整个邮箱：Whole 不是 All

`model.Scope.Whole`（所有者把整个邮箱分享给的人）只是让全部邮件通过，别的都没有：只有 `All` 表示所有者。每个所有权检查（`Scope.Owns`、`Message.Own`、`branch.own`、`Status`、`shareTargets`、密送名单、已读状态、在 Outlook 中打开）必须继续看 `All`；每个可见性条件必须用 `Scope.SeesAll()`。在所有权检查里忘了 `Whole` 是安全的；在那里用 `SeesAll` 会把所有者的权限交给只读的人。这种范围的缓存键是 `w`（`scopeKey`）：看到不同邮件的两个范围绝不能共用一个键。这些人是登记表（`mailbox_reader`）的行，所以修改后必须清空登记表的缓存（`Multi.Refresh`）并增加 `shareGen`，否则页面会把旧答案保留 30 秒。
