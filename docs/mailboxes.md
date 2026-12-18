# English

# Several mailboxes on one page: the register

**Version:** 0.3.0 (2026-12-18): sharing single mails (section 5); the register itself is 0.2.9. Moving an index into the database first: `maillens copyindex` (README, "Moving an index to another database or schema", 0.2.8).

## 1. What it is for

Every mailbox has its index in a schema of its own (README, "One schema, one mailbox"). Several of those schemas can live in one database, for example a shared mailbox that a server syncs and the personal mailbox of a person that their own computer syncs. From 0.2.9 every page with a sign-in on that database shows all of them in one list of results, each person seeing what the rules below give them, so the person reads their own mail on the shared server and no page of its own is needed on their computer.

The schemas are kept apart by the program, not by the database: every maillens on the database uses the same database account, and whoever has that account can read every schema with any tool. The register only decides what the pages show.

## 2. The register

The register is the schema `maillens_registry` of the database, with the table `mailbox`: one row per mailbox.

| Column | Meaning |
|---|---|
| `number` | 1 to 4095, given when the mailbox is registered the first time and never changed: it is part of the id of every message of the mailbox on a page (section 6) |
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
- in either mode, every other active account also sees the single messages that the owner shared with it or with everybody who signs in (section 5); a share with everybody reaches an account without an address too;
- a deactivated account, a register or an account table that cannot be read: nothing; an account without an address: only what is shared with everybody.

A person who owns at least one mailbox is an administrator of the page (the status button, the **Unread** filter). What only an owner sees follows the mailbox of each message: the owner of one mailbox who is part of a mail of another mailbox sees it like everybody else. **Unread** shows only the unread mail of the mailboxes the person owns. **Open in Outlook** is offered only for the mailbox of the process that serves the page, to its owner, on that computer: the Outlook there holds no other mailbox.

The owner changes the mode in the status dialog ("Who sees it": "Everybody who signs in: the mail they are part of" or "Only me"), `POST <base>/api/mailbox/{number}/mode` with `{"mode":"shared"}` or `{"mode":"private"}`: from the script of the page only, by the owner of that mailbox only. The page that saved it applies it at once, the other pages within 30 seconds.

## 4. One list of results

A search reads every mailbox that lets the person see something, in one statement: the part of every mailbox under the person's scope in it, as one table, ranked and paged as before. A mail that is in two of those mailboxes (the same Message-ID) is shown once, from the mailbox that comes first: the person's own mailboxes, then by number; a copy that the person may not see in the first mailbox hides nothing. Counts and pages count the list as it is shown.

A result from a mailbox that the person does not own is marked with its name ("Mailbox: …") when the person sees mail of more than one mailbox (the mail shared with them does not count: it says who shared it instead); an opened message says the same. The folders are those of all the mailboxes (a folder path starts with the name of its data file, so two mailboxes rarely share one; when they do, the numbers are added, and a mail in two mailboxes is counted in both).

## 5. Sharing single mails (0.3.0)

The owner of a mailbox can share single messages of it, whatever its mode, with named people or with everybody who signs in.

- **From the results:** every result of the person's own mailbox has a box that selects it. The bar above the results selects the whole page, counts what is selected (it stays selected from page to page and from search to search until it is shared or the selection is cleared) and opens **Share…**.
- **From a message:** the button **Share…** above it. The message lists whom it is shared with ("Shared with"), each with × to take the share back.
- **The dialog:** "These people:" with a field that finds active accounts by name, address or employee code (two characters at least; a whole address can also be typed and taken with Enter), or "Everybody who signs in".
- **My shares** (the button below the search) lists the shared messages, the most recently shared first (500 at most), each with its people: × takes one share back, **Stop sharing** takes all of them, a click on the subject opens the message.

**What a share gives:** the person finds the message among their results, marked "Shared by <the name of the owner>", and opens it with its attachments and pictures, as if they were part of it. Its Bcc list, its read state and the reason it could not be read stay the owner's. The owner sees "Shared" on the results they shared.

**Rules:** only the owner of the mailbox of every message of a request may share it or take a share back, and only from the script of the page. A named person must have an active account when the mail is shared (an address without one is refused, and the page names it). One request holds at most 500 messages and 50 people, and is done whole or not at all. The log names the employee code of the owner and counts; never an address or a subject.

**Where shares are kept:** in the table `share` of the index of the mailbox (schema version 6): one row per message and key (`grantee`: a lower case address, or `*` for everybody), with `shared_by` (the employee code) and `shared_at`. A share goes with its message: a message that is deleted in Outlook takes its shares along, `maillens dedupe` moves the shares of a copy to the message that keeps the mail, and `maillens copyindex` copies them. A share counts at once on the page that made it, and on other pages within 30 seconds (the numbers of the folders within 5 minutes).

A mailbox whose maillens is older than 0.3.0 (its index at version 5) is still shown, but its mail cannot be shared until that maillens updates and migrates it (the page says so); a page never migrates the index of another mailbox.

**Interface** (for owners of a mailbox only; the two POSTs from the script of the page only):

| Request | Body / answer |
|---|---|
| `POST <base>/api/shares` | `{"ids":[…],"to":["a@example.com"],"everyone":true}` → `{"messages":n,"added":n}`: how many of the messages exist, how many shares are new |
| `POST <base>/api/shares/remove` | the same body; without `to` and `everyone`: every share of the messages → `{"removed":n}` |
| `GET <base>/api/shares` | `{"mails":[{id, subject, sender_name, sender_email, received_at, mailbox, shares:[{everyone, email, name, ee, at}]}], "limit":500}` |
| `GET <base>/api/people?q=…` | up to 10 `{name, email, ee}`: active accounts with an address |

A result says `shareable` (the person may share it), `shared` (for the owner: it is shared) and `shared_by` (for anybody else: the owner who shared it with them); a message also says `shares` (for the owner).

## 6. Ids and attachments

On a page of the register the id of a message is `number × 2^40 + id in its index` (`model.GlobalID`), below 2^52, which a browser holds exactly; links to messages of the earlier page of one mailbox do not lead to the same message any more. An attachment and a picture of a message come from the attachment folder of its mailbox: the folder of the process for its own mailbox, else `attachments_dir` of the register, when the computer of the page can reach it (a share). Nothing is created in another mailbox's folder, and a folder that cannot be reached means its attachments are listed but not handed out.

## 7. Settings

| Key | Default | Meaning |
|---|---|---|
| `mailbox.name` | empty | how the pages call the mailbox; empty: its name in Outlook |
| `mailbox.mode` | `shared` | who besides the owner sees the mail when the mailbox is registered the first time: `shared` (as every earlier version) or `private`; later the owner changes it on the page |
| `mailbox.attachments_path` | empty | the attachment folder as the other computers reach it (a share); empty: `attachments.dir` |

Without `auth.enabled` the page shows the mailbox of its process only, whatever the register holds.

## 8. Moving to a register

1. The personal index into the database of the shared server, under a schema of its own: `maillens copyindex` (0.2.8), with `mailbox.mode` `private` in the settings of that computer before it starts. `copyindex` copies an index of its own schema version only: run `maillens migrate` with the settings of the source first when the source is older.
2. Every maillens on the database updated to 0.2.9 or later; each registers its mailbox at its start. Shares need 0.3.0 on the page and on the maillens of the mailbox.
3. A schema can be renamed while its maillens is stopped: `ALTER SCHEMA old RENAME TO new;`, then `postgres.schema` changed and maillens started (the locks and the register go by the name; the register gets a new row, the old row stays and can be deleted).

## 9. Limits

- No protection inside the database (section 1); the register and the shares can be written by the same account.
- A search of several mailboxes is slower than one of one mailbox: in a test with 50,000 and 20,000 invented messages, a page took 12 to 75 ms against 5 to 30 ms. With shares (three mailboxes of 70,000 invented messages, 1,000 shared with everybody, 5,000 in one mailbox) a page took 4 to 43 ms.
- Two messages of two mailboxes with the same time to the microsecond and the same id may change places between two pages.
- A share is no copy: when the owner deletes the mail in Outlook, the share goes with it. A share follows the address of the account: a person whose address changes no longer sees what was shared with the old one.
- A mail that is in two mailboxes is shown once (section 4): when it is shown from a mailbox other than the one that shared it, it carries no "Shared by".

---

# 中文

# 一个页面上的多个邮箱：登记表

**版本：** 0.3.0（2026-12-18）：按单封邮件分享（第 5 节）；登记表本身是 0.2.9。先把索引搬进数据库：`maillens copyindex`（README 的"把索引搬到另一个数据库或 schema"，0.2.8）。

## 1. 用途

每个邮箱的索引都在自己的 schema 里（README 的"一个 schema，一个邮箱"）。多个这样的 schema 可以放在同一个数据库里，例如服务器同步的公共邮箱，和某个人自己电脑同步的个人邮箱。从 0.2.9 起，这个数据库上每个开启登录的页面都把它们显示在同一个结果列表里，每个人看到下面规则允许的部分。这样一个人可以在共享的服务器上读自己的邮件，自己的电脑上不再需要单独的页面。

各 schema 是由程序分开的，不是由数据库分开的：这个数据库上的每个 maillens 都用同一个数据库账号，有这个账号的人可以用任何工具读取所有 schema。登记表只决定页面显示什么。

## 2. 登记表

登记表是数据库的 schema `maillens_registry`，里面的 `mailbox` 表每个邮箱一行。

| 列 | 含义 |
|---|---|
| `number` | 1 到 4095，在邮箱第一次登记时分配，之后不变：它是页面上该邮箱每封邮件 id 的一部分（第 6 节） |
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
- 无论哪种模式，其他每个有效账号还能看到所有者分享给它、或分享给所有登录用户的单封邮件（第 5 节）；分享给所有人的邮件，没有地址的账号也能看到；
- 停用的账号、读不了的登记表或账号表：什么也看不到；没有地址的账号：只能看到分享给所有人的邮件。

拥有至少一个邮箱的人是页面的管理员（状态按钮、**未读**筛选）。只有所有者才能看到的内容跟着每封邮件所在的邮箱走：一个邮箱的所有者参与了另一个邮箱的某封邮件时，看到的和其他人一样。**未读**只显示这个人拥有的邮箱里的未读邮件。**在 Outlook 中打开**只对提供这个页面的进程自己的邮箱提供，只给它的所有者，并且只在那台电脑上：那里的 Outlook 里没有别的邮箱。

所有者在状态对话框里修改模式（"谁能看到"："所有登录的人：与自己相关的邮件"或"只有我"），即 `POST <base>/api/mailbox/{number}/mode`，内容为 `{"mode":"shared"}` 或 `{"mode":"private"}`：只能来自页面自己的脚本，只能由这个邮箱的所有者发出。保存它的页面立刻生效，其他页面在 30 秒内生效。

## 4. 一个结果列表

一次搜索用一条语句读取这个人能看到内容的每个邮箱：每个邮箱在这个人范围内的部分合成一张表，像以前一样排序和分页。同一封邮件（同一个 Message-ID）在其中两个邮箱里时只显示一次，取排在前面的那个邮箱的：先是这个人自己的邮箱，再按编号；排在前面的邮箱里这个人看不到的副本，不会挡住任何东西。计数和分页都按显示出来的列表计算。

当这个人能看到不止一个邮箱的邮件时，来自他不拥有的邮箱的结果会标上邮箱名（"邮箱：……"）（分享给他的邮件不算在内：这类结果标的是谁分享的）；打开的邮件也会这样标出。文件夹是所有邮箱的文件夹（文件夹路径以数据文件的名字开头，所以两个邮箱很少有同一个文件夹；遇到时数量相加，同一封邮件在两个邮箱里会被计两次）。

## 5. 按单封邮件分享（0.3.0）

邮箱的所有者可以把邮箱里的单封邮件分享给指定的人，或分享给所有登录的人，与邮箱是什么模式无关。

- **在结果列表里：** 这个人自己邮箱的每个结果前面都有一个选择框。结果上方的工具条可以全选本页、显示已选几封（翻页和重新搜索后仍保持选中，直到分享出去或取消选择），并打开**分享…**。
- **在邮件里：** 邮件上方的**分享…**按钮。邮件会列出它分享给了谁（"已分享给"），每个人旁边有 × 可以取消。
- **对话框：** "指定的人："下面的输入框按姓名、邮箱或工号查找有效账号（至少两个字符；也可以输入完整的邮箱地址后按 Enter），或者选"所有登录的人"。
- **我的共享**（搜索框下面的按钮）列出已分享的邮件，最近分享的在前（最多 500 封），每封邮件列出分享对象：× 取消一个分享，**全部取消**取消这封邮件的所有分享，点主题打开邮件。

**分享的效果：** 对方在自己的搜索结果里能找到这封邮件，标着"共享自 <所有者的名字>"，可以打开，附件和图片也能看，就像他参与了这封邮件一样。密送名单、已读状态、读不出来的原因仍然只给所有者看。所有者在自己分享过的结果上看到"已分享"。

**规则：** 只有请求里每封邮件所在邮箱的所有者才能分享或取消分享，而且只能来自页面自己的脚本。指定的人在分享时必须有有效账号（没有账号的地址会被拒绝，页面会列出这些地址）。一次请求最多 500 封邮件、50 个人，要么全部完成，要么什么都不做。日志只记所有者的工号和数量，不记地址和主题。

**分享存在哪里：** 存在邮箱索引里的 `share` 表（schema 版本 6）：每封邮件每个对象一行（`grantee`：小写的邮箱地址，或表示所有人的 `*`），另有 `shared_by`（工号）和 `shared_at`。分享跟着邮件走：在 Outlook 里删掉的邮件会带走它的分享，`maillens dedupe` 会把副本的分享转到保留下来的那封邮件上，`maillens copyindex` 会一起复制。分享在做出它的页面上立刻生效，在其他页面 30 秒内生效（文件夹的数量 5 分钟内）。

maillens 低于 0.3.0 的邮箱（索引还是版本 5）照样显示，但在那边的 maillens 升级并迁移索引之前，它的邮件不能分享（页面会提示）；页面从不迁移别的邮箱的索引。

**接口**（只对邮箱的所有者开放；两个 POST 只能来自页面自己的脚本）：

| 请求 | 内容 / 回答 |
|---|---|
| `POST <base>/api/shares` | `{"ids":[…],"to":["a@example.com"],"everyone":true}` → `{"messages":n,"added":n}`：其中多少封邮件存在、新增了多少个分享 |
| `POST <base>/api/shares/remove` | 同样的内容；没有 `to` 也没有 `everyone`：取消这些邮件的所有分享 → `{"removed":n}` |
| `GET <base>/api/shares` | `{"mails":[{id, subject, sender_name, sender_email, received_at, mailbox, shares:[{everyone, email, name, ee, at}]}], "limit":500}` |
| `GET <base>/api/people?q=…` | 最多 10 个 `{name, email, ee}`：有地址的有效账号 |

搜索结果带 `shareable`（这个人可以分享它）、`shared`（对所有者：已分享）和 `shared_by`（对其他人：分享给他的所有者）；打开的邮件还带 `shares`（给所有者）。

## 6. id 和附件

在登记表的页面上，邮件的 id 是 `编号 × 2^40 + 它在索引里的 id`（`model.GlobalID`），小于 2^52，浏览器可以精确表示；以前单邮箱页面里指向邮件的链接，不会再打开同一封邮件。邮件的附件和图片来自它所在邮箱的附件文件夹：本进程自己的邮箱用本进程的文件夹，其他邮箱用登记表里的 `attachments_dir`，前提是页面所在的电脑能访问到（共享文件夹）。不会在别的邮箱的文件夹里创建任何东西；访问不到的文件夹，附件会列出来，但不提供下载。

## 7. 设置

| 键 | 默认值 | 含义 |
|---|---|---|
| `mailbox.name` | 空 | 页面上邮箱的名字；空：Outlook 里的名字 |
| `mailbox.mode` | `shared` | 邮箱第一次登记时，所有者以外谁能看到邮件：`shared`（与以前每个版本一样）或 `private`；之后由所有者在页面上修改 |
| `mailbox.attachments_path` | 空 | 其他电脑访问附件文件夹的路径（共享文件夹）；空：`attachments.dir` |

没有 `auth.enabled` 时，不管登记表里有什么，页面只显示本进程自己的邮箱。

## 8. 改用登记表

1. 把个人索引搬进共享服务器的数据库，用一个自己的 schema：`maillens copyindex`（0.2.8），并在那台电脑启动之前，把它设置里的 `mailbox.mode` 设为 `private`。`copyindex` 只复制和它自己 schema 版本相同的索引：源索引较旧时，先用源的设置运行 `maillens migrate`。
2. 把这个数据库上的每个 maillens 都更新到 0.2.9 或更新；每个在启动时登记自己的邮箱。分享需要页面和邮箱那边的 maillens 都是 0.3.0。
3. schema 可以在它的 maillens 停止时改名：`ALTER SCHEMA old RENAME TO new;`，然后修改 `postgres.schema` 并启动 maillens（锁和登记表都按名字；登记表会多出一行，旧的那一行保留，可以删掉）。

## 9. 局限

- 数据库里没有保护（第 1 节）；登记表和分享也能被同一个账号写入。
- 搜索多个邮箱比搜索一个邮箱慢：用 50,000 和 20,000 封编造邮件测试时，一页用 12 到 75 毫秒，单邮箱是 5 到 30 毫秒。带分享时（三个邮箱共 70,000 封编造邮件，1,000 封分享给所有人，一个邮箱里 5,000 个分享）一页用 4 到 43 毫秒。
- 两个邮箱里时间精确到微秒且 id 相同的两封邮件，在两页之间可能互换位置。
- 分享不是复制：所有者在 Outlook 里删掉邮件后，分享也随之消失。分享按账号的地址：一个人的地址变了，就看不到分享给旧地址的邮件了。
- 同一封邮件在两个邮箱里时只显示一次（第 4 节）：如果显示的是另一个邮箱里的那份，它就不带"共享自"。
