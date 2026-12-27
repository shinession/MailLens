# English

# Decisions

What was decided, by whom and why, and what else was possible. A decision with consequences has a file of its own; the small ones of one change share a file, as a table with a line each. **Every decision is recorded here, the owner's and the assistant's, in the same change as the code, and whatever MailLens leaves out (kinds of items, folders, senders) comes first**; a line under "Limits" is not a record. A decision that turns out to be wrong stays here, with what replaced it and why.

| ADR | Decision | Version |
|---|---|---|
| [0001](0001-which-items-and-folders-are-read.md) | every kind of item of a mail folder is read; which stores and folders are not | 0.3.4 |
| [0002](0002-every-unread-mail-is-told-about.md) | the notice tells about every unread item of the Inbox; only the notice itself is left out | 0.3.4 |
| [0003](0003-when-the-client-updates-itself.md) | how often the client looks for a new version (10 minutes, 0: no automatic update), and the small decisions about its update | 0.3.5 |
| [0004](0004-ci.md) | CI tests every push of `main` and publishes a new version: what is not tested, only newer versions, where the key comes from | 0.3.5 |
| [0005](0005-program-key.md) | the requests to the Dash application are signed with a program key; without `sso_key` there is no Windows sign-in any more | 0.3.6 |

Every new decision is added to this table, in English first and Chinese second.

---

# 中文

# 决定记录

这里记录决定了什么、谁决定的、为什么、还有哪些别的做法。影响较大的决定单独一个文件；同一次修改中的小决定合在一个文件里，用表格每个一行。**每一个决定都记在这里，不论是主人还是 AI 做的，并与代码在同一次修改中完成；MailLens 不读、不发的东西（项目的类型、文件夹、发件人）排在最前面**；只在"限制"里写一句不算记录。后来发现错了的决定仍然保留，并补上改成了什么、为什么。

| ADR | 决定 | 版本 |
|---|---|---|
| [0001](0001-which-items-and-folders-are-read.md) | 邮件文件夹里的每一种项目都读；哪些存储和文件夹不读 | 0.3.4 |
| [0002](0002-every-unread-mail-is-told-about.md) | 收件箱里有未读就通知；只排除通知自己 | 0.3.4 |
| [0003](0003-when-the-client-updates-itself.md) | 客户端多久检查一次新版本（10 分钟，0 关闭自动更新），以及关于更新的小决定 | 0.3.5 |
| [0004](0004-ci.md) | CI 测试 `main` 的每次推送并发布新版本：哪些不测试、只发布更新的版本、密钥从哪里来 | 0.3.5 |
| [0005](0005-program-key.md) | 发往 Dash 应用的请求用程序密钥签名；没有 `sso_key` 就不再有 Windows 登录 | 0.3.6 |

每个新决定都要加到这张表里，英文在前，中文在后。
