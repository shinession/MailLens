# English

# Several mailboxes on one page: the register

**Version:** 0.2.9 (2026-12-18). Moving an index into the database first: `maillens copyindex` (README, "Moving an index to another database or schema", 0.2.8).

## 1. What it is for

Every mailbox has its index in a schema of its own (README, "One schema, one mailbox"). Several of those schemas can live in one database, for example a shared mailbox that a server syncs and the personal mailbox of a person that their own computer syncs. From 0.2.9 every page with a sign-in on that database shows all of them in one list of results, each person seeing what the rules below give them, so the person reads their own mail on the shared server and no page of its own is needed on their computer.

The schemas are kept apart by the program, not by the database: every maillens on the database uses the same database account, and whoever has that account can read every schema with any tool. The register only decides what the pages show.

## 2. The register

The register is the schema `maillens_registry` of the database, with the table `mailbox`: one row per mailbox.

| Column | Meaning |
|---|---|
| `number` | 1 to 4095, given when the mailbox is registered the first time and never changed: it is part of the id of every message of the mailbox on a page (section 5) |
| `schema_name` | the schema of the index |
| `name` | how the pages call the mailbox: `mailbox.name`, else the name of the mailbox in Outlook, else the schema |
| `owner_email` | `auth.owner_email` of the maillens that syncs the mailbox: the account with that address owns it |
| `mode` | `shared` or `private` (section 3) |
| `attachments_dir` | where the pages find its attachment folder: `mailbox.attachments_path`, else `attachments.dir` |
| `host`, `version`, `seen_at` | the computer that syncs it, the version of maillens there, and the last start that registered it |
| `mode_by`, `mode_at` | the employee code that changed the mode on the page and when; empty while it is the mode it was registered with |

`maillens serve` and `maillens sync` register the mailbox of their index at every start: they create the register when it is missing (the database user needs the CREATE privilege on the database, or an administrator makes the schema first), add the row the first time and bring the name, the owner, the folder, the computer and the version up to date later. The mode is set only when the row is added, from `mailbox.mode`; after that only the owner changes it, on the page. A registration that fails is logged and stops nothing: the page then shows the mailbox of its process alone, as before. `maillens status` shows the number, the name and the mode.

A mailbox whose index is older than schema version 5, or whose schema is gone (renamed or dropped: its row stays), is left off the pages, with one warning in the log per schema; delete the row of a schema that is gone.

## 3. Who sees what

The decision is made for every request, from the account table and the register (read again at most every 30 seconds), in `internal/access`:

- the **owner** of a mailbox (the active account whose address is its `owner_email`) sees all of it: its Bcc lists, which of its mail is unread, why a message could not be read, the state of its index;
- in a **shared** mailbox every other active account sees the mail it is part of (sender, To, Cc or Bcc, matched by address), as on a page of one mailbox;
- in a **private** mailbox nobody else sees anything;
- an account without an address, a deactivated account, a register or an account table that cannot be read: nothing.

A person who owns at least one mailbox is an administrator of the page (the status button, the **Unread** filter). What only an owner sees follows the mailbox of each message: the owner of one mailbox who is part of a mail of another mailbox sees it like everybody else. **Unread** shows only the unread mail of the mailboxes the person owns. **Open in Outlook** is offered only for the mailbox of the process that serves the page, to its owner, on that computer: the Outlook there holds no other mailbox.

The owner changes the mode in the status dialog ("Who sees it": "Everybody who signs in: the mail they are part of" or "Only me"), `POST <base>/api/mailbox/{number}/mode` with `{"mode":"shared"}` or `{"mode":"private"}`: from the script of the page only, by the owner of that mailbox only. The page that saved it applies it at once, the other pages within 30 seconds.

## 4. One list of results

A search reads every mailbox that lets the person see something, in one statement: the part of every mailbox under the person's scope in it, as one table, ranked and paged as before. A mail that is in two of those mailboxes (the same Message-ID) is shown once, from the mailbox that comes first: the person's own mailboxes, then by number; a copy that the person may not see in the first mailbox hides nothing. Counts and pages count the list as it is shown.

A result from a mailbox that the person does not own is marked with its name ("Mailbox: …") when the person sees mail of more than one mailbox; an opened message says the same. The folders are those of all the mailboxes (a folder path starts with the name of its data file, so two mailboxes rarely share one; when they do, the numbers are added, and a mail in two mailboxes is counted in both).

## 5. Ids and attachments

On a page of the register the id of a message is `number × 2^40 + id in its index` (`model.GlobalID`), below 2^52, which a browser holds exactly; links to messages of the earlier page of one mailbox do not lead to the same message any more. An attachment and a picture of a message come from the attachment folder of its mailbox: the folder of the process for its own mailbox, else `attachments_dir` of the register, when the computer of the page can reach it (a share). Nothing is created in another mailbox's folder, and a folder that cannot be reached means its attachments are listed but not handed out.

## 6. Settings

| Key | Default | Meaning |
|---|---|---|
| `mailbox.name` | empty | how the pages call the mailbox; empty: its name in Outlook |
| `mailbox.mode` | `shared` | who besides the owner sees the mail when the mailbox is registered the first time: `shared` (as every earlier version) or `private`; later the owner changes it on the page |
| `mailbox.attachments_path` | empty | the attachment folder as the other computers reach it (a share); empty: `attachments.dir` |

Without `auth.enabled` the page shows the mailbox of its process only, whatever the register holds.

## 7. Moving to a register

1. The personal index into the database of the shared server, under a schema of its own: `maillens copyindex` (0.2.8), with `mailbox.mode` `private` in the settings of that computer before it starts.
2. Every maillens on the database updated to 0.2.9; each registers its mailbox at its start.
3. A schema can be renamed while its maillens is stopped: `ALTER SCHEMA old RENAME TO new;`, then `postgres.schema` changed and maillens started (the locks and the register go by the name; the register gets a new row, the old row stays and can be deleted).

## 8. Limits

- No protection inside the database (section 1); the register can be written by the same account.
- A search of several mailboxes is slower than one of one mailbox: in a test with 50,000 and 20,000 invented messages, a page took 12 to 75 ms against 5 to 30 ms.
- Two messages of two mailboxes with the same time to the microsecond and the same id may change places between two pages.
- The mode is not a sharing of single messages (planned for 0.3.0).

---

# 中文

# 一个页面上的多个邮箱：登记表

**版本：** 0.2.9（2026-12-18）。先把索引搬进数据库：`maillens copyindex`（README 的"把索引搬到另一个数据库或 schema"，0.2.8）。

## 1. 用途

每个邮箱的索引都在自己的 schema 里（README 的"一个 schema，一个邮箱"）。多个这样的 schema 可以放在同一个数据库里，例如服务器同步的公共邮箱，和某个人自己电脑同步的个人邮箱。从 0.2.9 起，这个数据库上每个开启登录的页面都把它们显示在同一个结果列表里，每个人看到下面规则允许的部分。这样一个人可以在共享的服务器上读自己的邮件，自己的电脑上不再需要单独的页面。

各 schema 是由程序分开的，不是由数据库分开的：这个数据库上的每个 maillens 都用同一个数据库账号，有这个账号的人可以用任何工具读取所有 schema。登记表只决定页面显示什么。

## 2. 登记表

登记表是数据库的 schema `maillens_registry`，里面的 `mailbox` 表每个邮箱一行。

| 列 | 含义 |
|---|---|
| `number` | 1 到 4095，在邮箱第一次登记时分配，之后不变：它是页面上该邮箱每封邮件 id 的一部分（第 5 节） |
| `schema_name` | 索引的 schema |
| `name` | 页面上邮箱的名字：`mailbox.name`，没有则用 Outlook 里邮箱的名字，再没有则用 schema 名 |
| `owner_email` | 同步这个邮箱的 maillens 的 `auth.owner_email`：地址是它的账号就是所有者 |
| `mode` | `shared` 或 `private`（第 3 节） |
| `attachments_dir` | 页面在哪里找它的附件文件夹：`mailbox.attachments_path`，没有则用 `attachments.dir` |
| `host`、`version`、`seen_at` | 同步它的电脑、那里 maillens 的版本，以及最后一次登记它的启动时间 |
| `mode_by`、`mode_at` | 在页面上修改模式的工号和时间；还是登记时的模式时为空 |

`maillens serve` 和 `maillens sync` 每次启动都会登记自己索引的邮箱：登记表不存在时创建它（数据库用户需要数据库上的 CREATE 权限，或者由管理员先建好这个 schema），第一次添加这一行，以后更新名字、所有者、文件夹、电脑和版本。模式只在添加这一行时从 `mailbox.mode` 设置；之后只有所有者能在页面上修改。登记失败会写进日志，但不会让任何东西停下：页面这时只显示本进程自己的邮箱，和以前一样。`maillens status` 会显示编号、名字和模式。

索引比 schema 版本 5 旧的邮箱，或者 schema 已经不在了的邮箱（改名或删除后，它那一行还在），不会出现在页面上，日志里每个 schema 只有一条警告；schema 已经不在的，请删掉它那一行。

## 3. 谁能看什么

每个请求都会根据账号表和登记表（最多每 30 秒重读一次）重新决定，决定在 `internal/access` 里：

- 一个邮箱的**所有者**（地址是它 `owner_email` 的有效账号）看到它的全部：它的密送名单、它哪些邮件未读、某封邮件为什么读不出来、它索引的状态；
- 在**共享**邮箱里，其他每个有效账号都看到自己参与的邮件（发件人、收件人、抄送或密送，按地址匹配），和只有一个邮箱的页面一样；
- 在**私有**邮箱里，别人什么也看不到；
- 没有地址的账号、停用的账号、读不了的登记表或账号表：什么也看不到。

拥有至少一个邮箱的人是页面的管理员（状态按钮、**未读**筛选）。只有所有者才能看到的内容跟着每封邮件所在的邮箱走：一个邮箱的所有者参与了另一个邮箱的某封邮件时，看到的和其他人一样。**未读**只显示这个人拥有的邮箱里的未读邮件。**在 Outlook 中打开**只对提供这个页面的进程自己的邮箱提供，只给它的所有者，并且只在那台电脑上：那里的 Outlook 里没有别的邮箱。

所有者在状态对话框里修改模式（"谁能看到"："所有登录的人：与自己相关的邮件"或"只有我"），即 `POST <base>/api/mailbox/{number}/mode`，内容为 `{"mode":"shared"}` 或 `{"mode":"private"}`：只能来自页面自己的脚本，只能由这个邮箱的所有者发出。保存它的页面立刻生效，其他页面在 30 秒内生效。

## 4. 一个结果列表

一次搜索用一条语句读取这个人能看到内容的每个邮箱：每个邮箱在这个人范围内的部分合成一张表，像以前一样排序和分页。同一封邮件（同一个 Message-ID）在其中两个邮箱里时只显示一次，取排在前面的那个邮箱的：先是这个人自己的邮箱，再按编号；排在前面的邮箱里这个人看不到的副本，不会挡住任何东西。计数和分页都按显示出来的列表计算。

当这个人能看到不止一个邮箱的邮件时，来自他不拥有的邮箱的结果会标上邮箱名（"邮箱：……"）；打开的邮件也会这样标出。文件夹是所有邮箱的文件夹（文件夹路径以数据文件的名字开头，所以两个邮箱很少有同一个文件夹；遇到时数量相加，同一封邮件在两个邮箱里会被计两次）。

## 5. id 和附件

在登记表的页面上，邮件的 id 是 `编号 × 2^40 + 它在索引里的 id`（`model.GlobalID`），小于 2^52，浏览器可以精确表示；以前单邮箱页面里指向邮件的链接，不会再打开同一封邮件。邮件的附件和图片来自它所在邮箱的附件文件夹：本进程自己的邮箱用本进程的文件夹，其他邮箱用登记表里的 `attachments_dir`，前提是页面所在的电脑能访问到（共享文件夹）。不会在别的邮箱的文件夹里创建任何东西；访问不到的文件夹，附件会列出来，但不提供下载。

## 6. 设置

| 键 | 默认值 | 含义 |
|---|---|---|
| `mailbox.name` | 空 | 页面上邮箱的名字；空：Outlook 里的名字 |
| `mailbox.mode` | `shared` | 邮箱第一次登记时，所有者以外谁能看到邮件：`shared`（与以前每个版本一样）或 `private`；之后由所有者在页面上修改 |
| `mailbox.attachments_path` | 空 | 其他电脑访问附件文件夹的路径（共享文件夹）；空：`attachments.dir` |

没有 `auth.enabled` 时，不管登记表里有什么，页面只显示本进程自己的邮箱。

## 7. 改用登记表

1. 把个人索引搬进共享服务器的数据库，用一个自己的 schema：`maillens copyindex`（0.2.8），并在那台电脑启动之前，把它设置里的 `mailbox.mode` 设为 `private`。
2. 把这个数据库上的每个 maillens 都更新到 0.2.9；每个在启动时登记自己的邮箱。
3. schema 可以在它的 maillens 停止时改名：`ALTER SCHEMA old RENAME TO new;`，然后修改 `postgres.schema` 并启动 maillens（锁和登记表都按名字；登记表会多出一行，旧的那一行保留，可以删掉）。

## 8. 局限

- 数据库里没有保护（第 1 节）；登记表也能被同一个账号写入。
- 搜索多个邮箱比搜索一个邮箱慢：用 50,000 和 20,000 封编造邮件测试时，一页用 12 到 75 毫秒，单邮箱是 5 到 30 毫秒。
- 两个邮箱里时间精确到微秒且 id 相同的两封邮件，在两页之间可能互换位置。
- 模式不是按单封邮件分享（计划在 0.3.0 做）。
