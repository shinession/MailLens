# English

# 0002 Every unread mail is told about

## Status

Accepted for 0.3.4 (2026-12-20), by the owner: "if there is unread mail, tell about it".

## Context

- The notice of unread mail left out the mail of some senders: the address the notice goes to, the address it comes from (`smtp.from`), `auth.owner_email` and the account itself, so that a notice that comes back does not make a notice about the notice. The login of the mail server was on that list too until 0.2.4, and hid mail that the owner wanted to hear about.
- Programs of a company often send through one shared address. Where `smtp.from` is that address, no mail of any of these programs was ever told about.
- For a client that has the page send its notices the page dropped such mail without a log line, and the client counted it as told about.

## Decision

- **Whatever is unread in the Inbox is told about, whoever sent it and of whatever kind it is** (0001). The other rules stay: the wait, the longest age, once for each mail, the question to Outlook right before the notice, 20 mails to a notice, 30 notices an hour.
- **The one exception is the notice itself**: an item whose subject contains the subject of a notice (`MailLens: 3 unread · 3 封未读邮件`), whatever is in front of it. That covers a notice that is forwarded back, an automatic answer to it, and the report that it could not be delivered.
- **A relay says how many mails its notice listed**, and only those count as told about. The page logs when nothing was left to tell about.

## Alternatives considered

- **A list of senders in the settings.** More to set up, and the same surprise for whoever does not know the list.
- **No exception at all.** The limit of 30 notices an hour would be the only end of a loop.
- **Recognise the notice by its header** (`X-MailLens-Notice`). The index does not hold headers, and a forwarded mail does not keep them.

---

# 中文

# 0002 有未读就通知

## 状态

0.3.4 采纳（2026-12-20），由主人决定："有就通知"。

## 背景

- 未读邮件通知会排除某些发件人的邮件：通知发往的地址、通知发出的地址（`smtp.from`）、`auth.owner_email` 和账号自己，目的是不让一封回到这里的通知变成关于通知的通知。到 0.2.4 之前，邮件服务器的登录名也在这个名单里，它藏住了主人想知道的邮件。
- 公司的程序常常用同一个公共地址发信。当 `smtp.from` 就是这个地址时，这些程序发来的邮件从来没有被通知过。
- 由网页替客户端发通知时，网页丢掉这样的邮件而不写日志，客户端还把它算成已通知。

## 决定

- **收件箱里有未读就通知，不管是谁发的，也不管是哪种类型**（见 0001）。其他规则不变：等待的时间、最长的时间、每封邮件只通知一次、发出之前先问 Outlook、一次通知最多 20 封、每小时最多 30 次通知。
- **唯一的例外是通知自己**：主题里含有通知主题（`MailLens: 3 unread · 3 封未读邮件`）的项目，不管前面加了什么。这包括转发回来的通知、对通知的自动答复，以及通知未能送达的报告。
- **代发方要说明它的通知列出了几封邮件**，只有这些才算已通知。没有可通知的邮件时，网页会写一行日志。

## 考虑过的其他做法

- **在设置里列出发件人。** 要多设置一样东西，而不知道这个名单的人还是会遇到同样的意外。
- **完全没有例外。** 那样循环只能靠每小时 30 次通知的上限来结束。
- **用邮件头识别通知**（`X-MailLens-Notice`）。索引里不保存邮件头，转发的邮件也不会保留它。
