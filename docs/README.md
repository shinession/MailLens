# English

# MailLens documents

| Document | Contents |
|---|---|
| [../README.md](../README.md) | what MailLens is, setup, deploying to another machine, commands, configuration, troubleshooting, and what has been verified |
| [design.md](design.md) | components, data model, how Outlook is read, the sync with its watermarks and deletion safeguards, the same mail twice (copies in two stores and delivered twice, `maillens dedupe`), the mail you sent yourself (sender addresses, `maillens fixsenders`), the attachment folder, the layout and pictures of a mail, one schema per mailbox, the background sync of `serve` and the notice of unread mail (`hooks.unread_notify`, SMTP), search, the web page, security, performance, limits |
| [web.md](web.md) | the web page, the sign-in and who sees what: running it behind a reverse proxy (nginx example), every `web` and `auth` key, account and password and Windows sign-on, sessions, the access rules for the owner and for everybody else, the recipients of the mail, the page and the mail as it looked in Outlook (the frame, its policy, the pictures, the dark colours), opening a message in Outlook and an attachment in Office, troubleshooting, and what is verified |
| [mailboxes.md](mailboxes.md) | several mailboxes on one page (0.2.9): the register of the database, who sees what in each mailbox (owner, shared, private), the mode the owner sets on the page, one list of results with a mail in two mailboxes shown once, the ids and the attachment folders, the `mailbox` keys, moving to a register, limits |
| [auto_update.md](auto_update.md) | the automatic update of `maillens serve` (0.2.6): the release and its signed manifest, the launcher and the service, the takeover of the port, the probation and the way back, migrations, the `update` keys, publishing a release, log lines, limits, and what is verified |
| [ci.md](ci.md) | CI since 2026-12-26: what a push of `main` tests, when a new version is published, the settings of the runner |
| [adr/](adr/README.md) | the decisions (since 0.3.4): which items and folders are read, which unread mail is told about, when the client updates itself |
| [logo.md](logo.md) | the logo: what it is, the files, the colours, the two versions, how the program icon is made and checked |
| `logo-alternatives.md` | the other logo options that were drawn and why E was chosen. Kept in the repository only: it is not in the release package, so it has no link here |
| [../AGENTS.md](../AGENTS.md) | rules for changing this repository, and the pitfalls found so far |

Every new document is added to this table, in English first and Chinese second.

---

# 中文

# MailLens 文档

| 文档 | 内容 |
|---|---|
| [../README.md](../README.md) | MailLens 是什么、安装、部署到另一台机器、命令、配置、故障排除，以及哪些已验证 |
| [design.md](design.md) | 组成、数据模型、如何读取 Outlook、带水位线和删除保护的同步、同一封邮件出现两次（两个存储里的副本和被投递两次的邮件，`maillens dedupe`）、你自己发出的邮件（发件人地址，`maillens fixsenders`）、附件文件夹、邮件的排版和图片、一个邮箱一个 schema、`serve` 的后台同步和未读邮件通知（`hooks.unread_notify`、SMTP）、搜索、网页、安全、性能、限制 |
| [web.md](web.md) | 网页、登录以及谁能看什么：在反向代理后面运行（含 nginx 示例）、每个 `web` 和 `auth` 键、账号口令与 Windows 单点登录、会话、主人和其他人的访问规则、邮件的收件人、页面和邮件在 Outlook 中的样子（框架、它的策略、图片、深色配色）、在 Outlook 里打开邮件和在 Office 里打开附件、故障排除，以及哪些已验证 |
| [mailboxes.md](mailboxes.md) | 一个页面上的多个邮箱（0.2.9）：数据库的登记表、每个邮箱里谁能看什么（所有者、共享、私有）、所有者在页面上设置的模式、一个结果列表里同一封邮件只显示一次、id 和附件文件夹、`mailbox` 各键、改用登记表、局限 |
| [auto_update.md](auto_update.md) | `maillens serve` 的自动更新（0.2.6）：发布和签名的清单、launcher 与服务、端口接管、试用期和退回、迁移、`update` 各键、发布一个版本、日志行、局限，以及哪些已验证 |
| [ci.md](ci.md) | 2026-12-26 起的 CI：推送 `main` 时测试什么、新版本何时发布、runner 的设置 |
| [adr/](adr/README.md) | 决定记录（从 0.3.4 起）：哪些项目和文件夹要读，哪些未读邮件会通知，客户端什么时候更新自己 |
| [logo.md](logo.md) | 标志：是什么、文件、颜色、两个版本、程序图标如何生成和检查 |
| `logo-alternatives.md` | 画过的其他标志备选方案，以及为什么选 E。只保留在仓库里：不在发布包中，所以这里没有链接 |
| [../AGENTS.md](../AGENTS.md) | 修改本仓库的规则，以及目前发现的坑 |

每份新文档都要加到这张表里，英文在前，中文在后。
