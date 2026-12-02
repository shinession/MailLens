# Project Engineering Instructions

These instructions apply to all AI-assisted development in this repository.

本说明适用于本代码仓库中的所有 AI 辅助开发工作。

---

# English

## 1. General Principles

Prefer correctness, maintainability and clarity over clever solutions. Keep changes focused on the requested task. Reuse the existing structure: Outlook is reached only through `internal/source`, the database only through `internal/store`, so the logic stays testable with fakes.

Do not claim that a task, test or verification was completed unless it was actually performed. If something could not be verified, say what and why.

## 2. Mail Data Is Private

The index holds the text of all of the user's mail.

- Nothing leaves the machine. Do not add network calls, telemetry, cloud services or any export of mail text.
- The web page only listens on a loopback address (`config.checkLoopback`) and only reads. Do not weaken that, and do not add CORS headers.
- Never write subjects, bodies, addresses or attachment names to logs, error messages or test output. Counts, folder paths and error codes are fine.
- Tests use invented mail only. Never put real mail into the repository, a test, a document or a commit message.
- Another agent that is asked for help (a review, a design, a piece of work) gets no mail, no configuration, no logs and no attachments: only a snapshot of files that could be committed to this repository (5.1).
- The attachment folder (`attachments.dir`) holds the files of the user's attachments, which are as private as the mail. It is never inside the repository (the example setting is empty), nothing but the loopback page hands the files out and only as a download, and nothing in this program opens, runs or sends them.

## 3. Configuration and Secrets

Do not hard-code credentials, hosts, ports, paths or addresses. Settings come from `config\maillens.json` (git-ignored; only `config\maillens.example.json` is tracked). The database password may be given in the environment variable `MAILLENS_PG_PASSWORD`. Unknown keys in the config file are an error, not ignored.

## 4. Database

- Use parameterised queries. Only the schema name is put into a statement, and only after it matched `^[a-z_][a-z0-9_]{0,62}$` and was quoted (`DB.q`).
- Schema changes are new entries at the end of `migrations` in `internal/store/pg/migrate.go`; never edit an entry that was released.
- Do not run destructive statements against a database that is not a scratch database. The integration tests create and drop the schema `maillens_it`; point `MAILLENS_TEST_PG` only at a scratch PostgreSQL.
- Deleting from the index is guarded (section 7 of `docs/design.md`): keep the safeguards when changing the sync. The watermarks of a folder are only moved by a run that saw and applied everything (section 5).
- One schema holds one mailbox (section 8 of `docs/design.md`): keep the check (`BindMailbox`) in front of every sync.

## 5. Testing and Verification

Verify in proportion to the risk: unit tests, then the PostgreSQL tests against a scratch server, then a manual run.

- The sync logic (`internal/engine`) is tested with a fake source and a fake database. Add a test for every rule you change, in particular for anything that can delete.
- The SQL is tested against a real PostgreSQL (`MAILLENS_TEST_PG`). A statement that was not run against a server is not verified.
- The COM adapter (`internal/source/outlook`) can only be exercised against a running Outlook at the same privilege level; the pure parts (`convert.go`) are unit tested. Say clearly what was run against a real Outlook and what was not.
- Code that writes to Outlook (creating, moving, deleting mail) exists only in `internal/source/outlook/*_windows_test.go`, behind `MAILLENS_TEST_OUTLOOK=1`, and works on the scratch store only (10.9). The program itself only reads Outlook.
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

Prefer the standard library. The dependencies are `pgx` (PostgreSQL), `go-ole` (COM) and `golang.org/x/sys`. Do not add another one when these or the standard library can do the job.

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

---

# 中文

## 1. 通用原则

优先考虑正确性、可维护性和清晰度，不追求炫技。修改范围聚焦于当前任务。复用现有结构：只通过 `internal/source` 访问 Outlook，只通过 `internal/store` 访问数据库，这样逻辑才能用假对象测试。

除非实际执行过，否则不得声称任务、测试或验证已经完成。无法验证的内容要说明是什么、为什么。

## 2. 邮件数据属于隐私

索引里有用户全部邮件的正文。

- 任何内容都不得离开本机。不要加入网络调用、遥测、云服务，也不要导出邮件文本。
- Web 页只监听回环地址（`config.checkLoopback`），并且只读。不要削弱这一点，也不要加 CORS 头。
- 不要把主题、正文、地址或附件名写进日志、错误信息或测试输出。数量、文件夹路径和错误码可以写。
- 测试只用虚构的邮件。不要把真实邮件放进仓库、测试、文档或提交信息。
- 被请求帮忙（审查、设计、做一部分工作）的其他 agent 拿不到邮件、配置、日志和附件：只能拿到可以提交到本仓库的文件的快照（5.1）。
- 附件文件夹（`attachments.dir`）里是用户附件的文件，与邮件一样属于隐私。它绝不放在仓库里（示例配置里是空的），只有回环地址的网页能把文件交出去，而且只作为下载；本程序里没有任何东西会打开、运行或发送它们。

## 3. 配置与机密

不要硬编码凭据、主机、端口、路径或地址。设置来自 `config\maillens.json`（被 git 忽略，只跟踪 `config\maillens.example.json`）。数据库密码可以放在环境变量 `MAILLENS_PG_PASSWORD` 中。配置文件里的未知键是错误，不会被忽略。

## 4. 数据库

- 使用参数化查询。只有 schema 名会被放进语句，并且必须先匹配 `^[a-z_][a-z0-9_]{0,62}$` 并加引号（`DB.q`）。
- 表结构变更是在 `internal/store/pg/migrate.go` 的 `migrations` 末尾追加新条目；不要修改已发布的条目。
- 不要对非临时库执行破坏性语句。集成测试会创建并删除 schema `maillens_it`；`MAILLENS_TEST_PG` 只能指向临时的 PostgreSQL。
- 从索引里删除是有保护的（`docs/design.md` 第 7 节）：修改同步逻辑时要保留这些保护。文件夹的水位线只有在一次运行看全并应用完之后才会移动（第 5 节）。
- 一个 schema 只放一个邮箱（`docs/design.md` 第 8 节）：每次同步之前都要保留这项检查（`BindMailbox`）。

## 5. 测试与验证

按风险程度验证：先单元测试，再对临时服务器跑 PostgreSQL 测试，最后手工运行。

- 同步逻辑（`internal/engine`）用假数据源和假数据库测试。修改任何规则都要加测试，尤其是可能删除数据的部分。
- SQL 要对真实的 PostgreSQL 测试（`MAILLENS_TEST_PG`）。没有在服务器上运行过的语句不算已验证。
- COM 适配层（`internal/source/outlook`）只能在与 Outlook 相同权限级别、且 Outlook 正在运行时才能实际运行；纯逻辑部分（`convert.go`）有单元测试。要明确说明哪些对真实 Outlook 运行过，哪些没有。
- 会写入 Outlook 的代码（创建、移动、删除邮件）只存在于 `internal/source/outlook/*_windows_test.go`，需要 `MAILLENS_TEST_OUTLOOK=1`，并且只对临时存储操作（10.9）。程序本身只读取 Outlook。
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

优先使用标准库。依赖只有 `pgx`（PostgreSQL）、`go-ole`（COM）和 `golang.org/x/sys`。这些和标准库能完成的事，不要再加新依赖。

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
