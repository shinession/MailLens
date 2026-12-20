# English

# The client: syncing a mailbox without a config file (0.3.2; the notice of unread mail and the look of the window 0.3.3; the time between two looks for an update 0.3.5)

## 1. What it is

The client is `maillens.exe` itself, started on the computer of a person without `config\maillens.json` next to it (a double click, or `maillens client`). It shows a window, signs in to a MailLens page like a browser does, sets the person's mailbox up on the page, and keeps it in sync from their Outlook with the same engine as `maillens sync`. It writes through the page, never straight into PostgreSQL: the computer of the person holds no database password, only a sign-in of its own that the page can take back.

| | With a config file (`maillens serve`/`sync`) | The client |
|---|---|---|
| Reaches the database | directly, with `postgres.password` | through the page (`<base>/api/client/`) |
| Who sets the schema | the config file | the page: `clients.schema_prefix` + the employee code (`ml_ab12c34`) |
| Owner of the mailbox | `auth.owner_email` of the config | the address of the account that signed in |
| How it syncs | the `sync` and `attachments` sections | the same sections of the page (the client chooses nothing of it) |
| Attachments | `attachments.dir` | on the page, in a folder of the person's choice, or none |
| Update | `update` (a release folder) | the program of the page, every 10 minutes or as the person sets it |

## 2. For the administrator of the page

The page that clients sync through is a `maillens serve` with a sign-in (`auth.enabled`) whose mailbox is in the register (docs/mailboxes.md), with the `clients` section:

| Key | Default | Meaning |
|---|---|---|
| `clients.enabled` | `false` | the page accepts clients (it needs `auth.enabled`) |
| `clients.allowed` | `[]` | the employee codes that may sync a mailbox with the client; nobody else may |
| `clients.attachments_dir` | empty | the folder that keeps the attachments the clients upload, one folder per schema below it; empty: clients cannot keep attachments on the page |
| `clients.max_upload_mb` | `100` | the largest attachment a client uploads (a larger one is listed, not saved), and the largest request |
| `clients.token_days` | `90` | a sign-in of a client that is not used this long ends |
| `clients.schema_prefix` | `ml_` | the schema of a person is this and their employee code in lower case |
| `clients.notices` | `true` | (0.3.3) the page sends the notice of unread mail of a client that asks it to, through the mail server of its `smtp` section; it needs a complete `smtp` section (host, port, security, from; a user and a password together or neither), and without one the clients can only send their notices themselves (the log of the start says so) |

**The reverse proxy** must let requests of `max_upload_mb` through, and give slow ones time. For nginx, in the location of the page:

```nginx
client_max_body_size 110m;   # clients.max_upload_mb + a little
proxy_read_timeout   300s;
```

**What the page does for a client:** it makes the schema of the person when it is missing (the database user needs the CREATE privilege, as for the register), brings it up to date, registers the mailbox with the address of the account as its owner and the mode the person chose (later the owner changes it on the page as for any mailbox), keeps the uploaded attachments in `<clients.attachments_dir>\<schema>`, and hands its own program to clients that are older. The log names the employee code, the schema, the computer and counts; never a subject, an address of a mail or a token.

**The notice of unread mail of a client (0.3.3)** is the one of `hooks.unread_notify`, run by the client: it asks its Outlook whether a mail is still unread, and the page keeps what was decided about each mail (the table `hook_notice` of the person's schema, as for a `serve` with a config file). A client that has the page send it names the mails; the page writes the notice itself from the index of that mailbox (a mail that is read in the index meanwhile, or decided already, is left out; a notice that came back is recorded as skipped), sends it to the one address the person gave, at most 30 notices an hour per mailbox, and logs the employee code, the schema and the count. A test mail through the page is a sample notice that holds no mail, at most 5 an hour per client. The `hooks.unread_notify` section of the page is about its own mailbox only and is not needed for this.

**Not done for client mailboxes:** the clean up of attachment files that no mail refers to any more (`maillens gc` runs for the page's own mailbox only), and `dedupe` or `fixsenders` (run them on the computer of the page with a config file whose `postgres.schema` is the schema of the person).

## 3. For the person

1. **The program.** A folder with `maillens.exe` and `config\client.json` that holds the address of the page (copy `config\client.example.json`): `{"server": "http://server/maillens"}`. There must be no `config\maillens.json`. Without `client.json` the window asks for the address once and remembers it.
2. **A double click** opens the window. **Sign in** with the account and password of the page, or with Windows (the browser opens for it).
3. **Set up:** the name of the mailbox on the page (the name of the Outlook mailbox), who sees it (only me; or everybody who signs in, the mail they are part of), where the attachments go (on the page; in a folder; or not kept), whether the data files (.pst) open in Outlook are synced too, whether MailLens starts with Windows, and the notice of unread mail (below). **Start the sync.**
4. **The window** says what the sync does, when it ran and what it found; **Sync now**, **Open the page**, **Settings**, **Sign out**. Closing it keeps MailLens syncing in the notification area (next to the clock); the menu of its icon opens the window, syncs, opens the page or quits.

**The notice of unread mail (0.3.3):** when a mail, a meeting request or anything else of the Inbox stays unread for a while, whoever sent it, MailLens sends a notice to another mailbox (a phone, a private address): the sender, the time, the subject and the start of the text of each such mail, never an attachment, each mail once, at most 30 notices an hour. Fill in the address it goes to, the minutes a mail stays unread (10), how old a mail may be and still be told about (60 minutes: switching it on, or starting the computer after a weekend, sends no backlog) and how many characters of the text it shows (300; 0 shows none). Who sends it:

- **the MailLens server**, with its own mail settings: nothing more to fill in (offered when the page sends notices, `clients.notices`);
- **this computer**, through a mail server you fill in: host, port, security (STARTTLS, TLS, or none on your own network only), user and password (empty user: no login) and the address the notice comes from.

**Send a test mail** tries the settings without saving them. The password of the mail server is kept encrypted for you on this computer (DPAPI) and is never shown again; leaving it empty keeps it, for the same server and user only: the password does not go to another server. The notice runs while the sync runs, starts after its first run and waits while Outlook is closed. The window shows when it last sent a notice, or what it cannot do.

**The look (0.3.3):** next to the language, **A−** and **A+** change the size of the text (seven steps) and the sun or moon switches between the light and the dark theme. Until you choose, the window follows the theme of Windows. Both are kept in the settings.

**Attachments in a folder:** the page can hand them out only from a folder it reaches: give a share (`\\server\share\MailLens`) as "How the page reaches this folder". A folder of a disk of this computer alone keeps the files here; the page then lists them without a download. Changing the place later does not move the files that are kept already.

**Where the client keeps its things:** `%APPDATA%\MailLens\client.json` (the settings; the sign-in and the password of the mail server of the notice are encrypted for the person on this computer with DPAPI: a copy elsewhere cannot use them), `%LOCALAPPDATA%\MailLens\logs` (the log), `...\staging` (attachments on their way to the page), `...\WebView2` (the data of the window).

**Updates** come from the page. Every 10 minutes (Settings, "Updates": 1 to 1440 minutes; `update_minutes` in `client.json`), and 10 seconds after its start, the client asks the page for its version. When the page runs a newer version, the client downloads the page's program, checks it (its SHA-256, and that it runs and says the right version), and swaps it in between two runs of the sync; it starts again on its own. When the folder of the program cannot be written (Program Files), the window says so and the update is done by hand. The settings show this version, when it last looked and what came of it; **Check now** looks at once, and **Restart now** does not wait for the next sync.

**0 minutes switch the automatic update off** (0.3.5): the client then looks only when you press **Check now**, and a new program waits until you press **Restart now**. A client that falls behind its page for long may no longer be understood by it. Why it is so: [adr/0003](adr/0003-when-the-client-updates-itself.md).

**Moving from a maillens with a config file to the client:** stop the old one first (only one sync of a mailbox runs at a time: the second one waits, "Another sync of this mailbox is running"). The client uses the schema `<schema_prefix><employee code>`: when that is the schema of the old index, it carries on with it. Keep its attachments where they are by choosing "Keep them in a folder" with the share they are in; "Keep them on the page" starts a new folder, and the attachments of the old mail are then not found.

## 4. Security

- The computer of the person holds no database password. Its sign-in is a token of 256 random bits, one per computer; the register keeps only its SHA-256 (table `client`, register version 3). Signing out takes it back on the page; a token not used for `clients.token_days` ends.
- The token is traded for a session of the page (the password or the Windows sign-in, with the limits and checks of the page), by a request that carries the header of a client.
- For every request the page checks the token, that the account is active and that it is in `clients.allowed`. A client writes into the schema of its own employee code only, and only under the lease of the sync lock of that index.
- The page names the owner of the mailbox (the address of the account), checks every uploaded file against its name (MD5), accepts a folder for its pages only as a share, and keeps its disk above `attachments.min_free_mb`.
- The window of the client is a page that the client serves on the loopback interface, with a secret of each start (in a cookie) and a header for every change; another program or person on the computer cannot drive it.
- What a client writes is what its Outlook says: like a maillens with a database password, a client could put mail into its own mailbox that never came. On a page over plain HTTP the token travels like the session cookie of the browser does: HTTPS on the reverse proxy protects both.
- The program of an update comes from the page the client signed in to: the client trusts its page as a browser trusts the page it shows.
- The notice (0.3.3) runs under a lease of its own, the lock of the notice of the index, which opens only the requests of the notice (and the lease of the sync only those of the sync). A page that sends notices sends only what it writes itself from the index of the client's own mailbox, to the one address the client names, at most 30 notices an hour per mailbox: it cannot be made to send other text. The password of a mail server that the client sends through stays on the computer, encrypted, and goes only to the server it was typed for.

## 5. The interface

Below `<base>/api/client/` (internal/ingest). Every request but `hello` carries `Authorization: Bearer <token>`; `token` carries the session of the page instead.

| Request | What |
|---|---|
| `GET hello` | `{api, version, clients, password, sso, server, notices}` |
| `POST token` | the session of a sign-in → `{token, ee, name, email, schema}`; header `X-Requested-With: maillens` |
| `POST token/revoke` | sign out |
| `GET mailbox` / `POST mailbox` | the mailbox in the register / set it up: `{name, mode, attachments: server\|folder\|none, folder}` → `{exists, schema, number, name, mode, attachments, folder, policy}` |
| `POST store/{op}` | the methods of `store.Writer` (lock, renew, unlock, bind_mailbox, known, upsert, ...); all but lock under the lease (`X-MailLens-Lease`) |
| `GET space`, `HEAD files/{uid}`, `PUT files/{uid}` | the attachment folder of the page: free space, a file there or not, an upload (under the lease) |
| `GET program` | the program of the page, with `X-MailLens-Version` and `X-MailLens-SHA256` |
| `POST notice/{op}` | (0.3.3) the notice of unread mail: `lock`, `renew`, `unlock`, `due` (`model.NoticeQuery` → the mails), `save` (`{outcome, ids}`), `count` (`{since}` → `{sent}`), `send` (`{to, ids, after_minutes, body_chars}` → `{sent, skipped}`: the page writes and sends the notice), all under the lease of the lock of the notice; `test` (`{to}`: a test mail through the page, no lease) |

A failure is `{error, code}` (`unauthorized`, `not_allowed`, `locked`, `lease`, `mailbox_mismatch`, `not_found`, `no_mailbox`, `too_large`, `no_space`, `no_attachments`, `no_notices`, `too_many`, `mail_failed` with `trouble` and `login`, ...). `ingest.APIVersion` changes with any change of a request or an answer; a client follows the program of its page before it syncs with a newer one.

---

# 中文

# 客户端：不用配置文件同步邮箱（0.3.2；未读邮件提醒和窗口外观 0.3.3；检查更新的间隔 0.3.5）

## 1. 是什么

客户端就是 `maillens.exe` 本身：在个人电脑上启动，旁边没有 `config\maillens.json`（双击，或 `maillens client`）。它显示一个窗口，像浏览器一样登录 MailLens 网页，在网页上建好这个人的邮箱，然后用和 `maillens sync` 一样的引擎从他的 Outlook 持续同步。它通过网页写入，从不直接写 PostgreSQL：个人电脑上没有数据库密码，只有一个网页随时可以收回的登录。

| | 有配置文件（`maillens serve`/`sync`） | 客户端 |
|---|---|---|
| 怎么到数据库 | 直接连，用 `postgres.password` | 通过网页（`<base>/api/client/`） |
| schema 由谁定 | 配置文件 | 网页：`clients.schema_prefix` + 工号（`ml_ab12c34`） |
| 邮箱的所有者 | 配置里的 `auth.owner_email` | 登录账号的邮箱地址 |
| 怎么同步 | `sync` 和 `attachments` 两节 | 网页的这两节（客户端不能选） |
| 附件 | `attachments.dir` | 保存到服务器、本人选的文件夹，或不保存 |
| 更新 | `update`（发布文件夹） | 跟随网页的程序，每 10 分钟检查一次，或按本人的设置 |

## 2. 给网页管理员

客户端通过的网页是一个开启登录（`auth.enabled`）、自己的邮箱在登记表里（docs/mailboxes.md）的 `maillens serve`，并配置 `clients` 一节：

| 键 | 默认值 | 含义 |
|---|---|---|
| `clients.enabled` | `false` | 网页接受客户端（需要 `auth.enabled`） |
| `clients.allowed` | `[]` | 可以用客户端同步邮箱的工号；其他人都不行 |
| `clients.attachments_dir` | 空 | 保存客户端上传的附件的文件夹，下面每个 schema 一个文件夹；空：客户端不能把附件存到服务器 |
| `clients.max_upload_mb` | `100` | 客户端上传的单个附件的上限（更大的只列出、不保存），也是请求的上限 |
| `clients.token_days` | `90` | 客户端的登录这么久没用就失效 |
| `clients.schema_prefix` | `ml_` | 一个人的 schema 就是它加上小写的工号 |
| `clients.notices` | `true` | （0.3.3）客户端要求时，网页用自己 `smtp` 一节的邮件服务器替它发送未读邮件提醒；需要完整的 `smtp` 一节（主机、端口、加密方式、发件人；账号和密码要么都填要么都不填），没有时客户端只能自己发送提醒（启动日志会说明） |

**反向代理**必须放行 `max_upload_mb` 大小的请求，并给慢请求足够时间。nginx 在这个网页的 location 里：

```nginx
client_max_body_size 110m;   # clients.max_upload_mb 再多一点
proxy_read_timeout   300s;
```

**网页为客户端做的事：** 这个人的 schema 不存在时创建它（数据库用户需要 CREATE 权限，和登记表一样），并把它升级到最新；在登记表里登记这个邮箱，所有者是账号的邮箱地址，模式是本人选的（之后所有者像其他邮箱一样在网页上修改）；上传的附件保存在 `<clients.attachments_dir>\<schema>`；把自己的程序发给版本较旧的客户端。日志记工号、schema、电脑和数量，从不记主题、邮件里的地址或令牌。

**客户端的未读邮件提醒（0.3.3）** 就是 `hooks.unread_notify` 的提醒，由客户端运行：它问自己的 Outlook 一封邮件是否仍未读，网页记录对每封邮件的决定（这个人 schema 里的 `hook_notice` 表，和有配置文件的 `serve` 一样）。让网页发送的客户端只告诉网页是哪几封邮件；网页自己从这个邮箱的索引写出提醒（索引里已经读过或已经有决定的邮件不算；回到这里的提醒记为跳过），发到这个人填的那一个地址，每个邮箱每小时最多 30 封提醒，日志记工号、schema 和数量。通过网页发的测试邮件是一封不含任何邮件的样例提醒，每个客户端每小时最多 5 封。网页的 `hooks.unread_notify` 一节只管它自己的邮箱，这里用不到。

**对客户端邮箱没有做的：** 清理不再被任何邮件引用的附件文件（`maillens gc` 只处理网页自己的邮箱），以及 `dedupe`、`fixsenders`（在网页所在的电脑上，用一个 `postgres.schema` 是这个人 schema 的配置文件运行）。

## 3. 给使用的人

1. **程序。** 一个文件夹，里面有 `maillens.exe` 和写着网页地址的 `config\client.json`（复制 `config\client.example.json`）：`{"server": "http://server/maillens"}`。不能有 `config\maillens.json`。没有 `client.json` 时，窗口会问一次地址并记住。
2. **双击**打开窗口。用网页的账号和密码**登录**，或者用 Windows 登录（会打开浏览器）。
3. **设置：** 邮箱在网页上的名称（默认是 Outlook 邮箱的名字）、谁能看到（只有我；或所有登录的人：与自己相关的邮件）、附件放哪里（保存到服务器；保存到文件夹；不保存）、是否同时同步 Outlook 中打开的数据文件 (.pst)、是否随 Windows 启动，以及未读邮件提醒（见下）。点**开始同步**。
4. **窗口**显示同步在做什么、上次什么时候同步、结果如何；有**立即同步**、**打开网页**、**设置**、**退出登录**。关闭窗口后 MailLens 在右下角通知区域（时钟旁边）继续同步；右键图标可以打开窗口、立即同步、打开网页或退出。

**未读邮件提醒（0.3.3）：** 收件箱里的邮件、会议请求或其他项目一段时间后仍未读时，不管是谁发的，MailLens 都发一封提醒到另一个邮箱（手机、私人邮箱）：列出每封这样的邮件的发件人、时间、主题和正文开头，从不带附件，每封邮件只提醒一次，每小时最多 30 封提醒。填写提醒发到的地址、未读多少分钟后提醒（10）、只提醒多少分钟内收到的（60 分钟：刚开启或周末后开机都不会补发积压的邮件）、显示正文多少字（300；0 不显示）。由谁发送：

- **MailLens 服务器**，用服务器自己的邮件设置：不用再填别的（网页发送提醒时才有这个选项，`clients.notices`）；
- **这台电脑**，通过你填写的邮件服务器：主机、端口、加密方式（STARTTLS、TLS，或仅限内网的不加密）、账号和密码（账号空着就不登录）、发件人地址。

**发送测试邮件**用当前填写的设置试发一封，不保存。邮件服务器的密码在这台电脑上为你加密保存（DPAPI），之后不再显示；留空就保留原密码，但只限同一个服务器和账号：密码不会发给另一个服务器。提醒随同步运行，在第一次同步后开始，Outlook 关着时等待。窗口显示上次什么时候发了提醒，或者现在不能做什么。

**外观（0.3.3）：** 语言切换旁边，**A−** 和 **A+** 调整文字大小（七档），太阳或月亮图标切换浅色和深色。没选之前窗口跟随 Windows 的主题。两者都保存在设置里。

**附件保存到文件夹：** 网页只能从它访问得到的文件夹提供下载：在"网页访问这个文件夹的路径"里填共享路径（`\\server\share\MailLens`）。只填本机磁盘上的文件夹，文件就只保存在这台电脑上，网页上只列出、不能下载。以后更改位置，已经保存的文件不会被搬过去。

**客户端的文件在哪里：** `%APPDATA%\MailLens\client.json`（设置；登录和提醒用的邮件服务器密码用 DPAPI 为这台电脑上的这个人加密：复制到别处不能用），`%LOCALAPPDATA%\MailLens\logs`（日志）、`...\staging`（正在上传到网页的附件）、`...\WebView2`（窗口的数据）。

**更新**来自网页。客户端每 10 分钟（设置里的"更新"：1 到 1440 分钟；即 `client.json` 里的 `update_minutes`）以及启动 10 秒后问一次网页的版本。网页运行更新的版本时，客户端下载网页的程序，检查它（SHA-256，以及它能运行并报出正确的版本），在两次同步之间换上，然后自己重新启动。程序所在的文件夹不能写入时（Program Files），窗口会提示，需要手动更新。设置里显示当前版本、上次检查的时间和结果；**立即检查**马上检查一次，**立即重启**不等下一次同步。

**填 0 分钟关闭自动更新**（0.3.5）：之后只有按**立即检查**才会检查，新程序要等你按**立即重启**才换上。长期落后于网页的客户端，网页可能不再认得它。为什么这样定：[adr/0003](adr/0003-when-the-client-updates-itself.md)。

**从有配置文件的 maillens 改用客户端：** 先停掉旧的（一个邮箱同一时间只能有一个同步：第二个会等待，显示"这个邮箱的另一个同步正在运行"）。客户端用的 schema 是 `<schema_prefix><工号>`：如果这正是旧索引的 schema，就接着用它。要让附件留在原处，选"保存到文件夹"并填它们所在的共享路径；选"保存到服务器"会开一个新文件夹，旧邮件的附件就找不到了。

## 4. 安全

- 个人电脑上没有数据库密码。它的登录是一个 256 位随机数的令牌，每台电脑一个；登记表里只存它的 SHA-256（`client` 表，登记表版本 3）。退出登录会在网页上收回它；`clients.token_days` 没用过的令牌失效。
- 令牌是用网页的会话换来的（密码或 Windows 登录，带着网页的限制和检查），请求必须带客户端的请求头。
- 每个请求网页都检查令牌、账号是否有效、是否在 `clients.allowed` 里。客户端只能写自己工号的 schema，而且只能在这个索引同步锁的租约下写。
- 邮箱的所有者由网页决定（账号的地址）；每个上传的文件都按文件名（MD5）核对；给网页用的文件夹只接受共享路径；网页的磁盘保持在 `attachments.min_free_mb` 以上。
- 客户端的窗口是客户端在本机回环地址上提供的页面，每次启动一个密钥（存在 cookie 里），每个修改都要带请求头；这台电脑上的其他程序或其他人不能操纵它。
- 客户端写入的是它的 Outlook 说的内容：和有数据库密码的 maillens 一样，客户端可以往自己的邮箱里放从没收到过的邮件。在纯 HTTP 的网页上，令牌和浏览器的会话 cookie 一样明文传输：在反向代理上启用 HTTPS 可以同时保护两者。
- 更新用的程序来自客户端登录的网页：客户端信任它的网页，就像浏览器信任它显示的网页一样。
- 提醒（0.3.3）在自己的租约下运行，也就是这个索引的提醒锁；它只能打开提醒的请求（同步的租约也只能打开同步的请求）。发送提醒的网页只发它自己从客户端本人邮箱的索引写出的内容，只发到客户端填的那一个地址，每个邮箱每小时最多 30 封：没法让它发别的内容。客户端自己发送时用的邮件服务器密码留在这台电脑上、加密保存，只发给当初填写它的那个服务器。

## 5. 接口

在 `<base>/api/client/` 下（internal/ingest）。除 `hello` 外每个请求都带 `Authorization: Bearer <令牌>`；`token` 带的是网页的会话。

| 请求 | 作用 |
|---|---|
| `GET hello` | `{api, version, clients, password, sso, server, notices}` |
| `POST token` | 用登录的会话换 → `{token, ee, name, email, schema}`；请求头 `X-Requested-With: maillens` |
| `POST token/revoke` | 退出登录 |
| `GET mailbox` / `POST mailbox` | 登记表里的邮箱 / 建好它：`{name, mode, attachments: server\|folder\|none, folder}` → `{exists, schema, number, name, mode, attachments, folder, policy}` |
| `POST store/{op}` | `store.Writer` 的各个方法（lock、renew、unlock、bind_mailbox、known、upsert……）；除 lock 外都要租约（`X-MailLens-Lease`） |
| `GET space`、`HEAD files/{uid}`、`PUT files/{uid}` | 网页的附件文件夹：剩余空间、文件在不在、上传（要租约） |
| `GET program` | 网页的程序，带 `X-MailLens-Version` 和 `X-MailLens-SHA256` |
| `POST notice/{op}` | （0.3.3）未读邮件提醒：`lock`、`renew`、`unlock`、`due`（`model.NoticeQuery` → 邮件）、`save`（`{outcome, ids}`）、`count`（`{since}` → `{sent}`）、`send`（`{to, ids, after_minutes, body_chars}` → `{sent, skipped}`：由网页写出并发送提醒），都要提醒锁的租约；`test`（`{to}`：通过网页发测试邮件，不要租约） |

失败时是 `{error, code}`（`unauthorized`、`not_allowed`、`locked`、`lease`、`mailbox_mismatch`、`not_found`、`no_mailbox`、`too_large`、`no_space`、`no_attachments`、`no_notices`、`too_many`、带 `trouble` 和 `login` 的 `mail_failed`……）。请求或回答有任何变化，`ingest.APIVersion` 就会变；客户端先跟上网页的程序，再和更新的网页同步。
