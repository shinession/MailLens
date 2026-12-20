# English

# 0001 Which items and folders are read

## Status

Accepted for 0.3.4 (2026-12-20), by the owner.

## Context

- From 0.1.0 to 0.3.3 the scan kept only items of the message class `IPM.Note*`. Meeting requests, cancellations, answers and every other kind were dropped without a word in the log or on the page. The rule was made by the author of the code; the owner was never asked, and it stood only in one line under "Limits".
- On 2026-12-20 the owner asked why five items of the Inbox were not read by MailLens and had made no notice: all five were meeting requests. In the folders that are read, one item in nine was of a kind that was left out (285 of 2,555).
- A `.pst` that was scanned under the old rule had been deleted meanwhile: what was not read then cannot be read any more.

## Decision

- **Every kind of item of a mail folder is read**: mail, meeting requests, cancellations, answers and forward notices, reports (not delivered, delivered, read), recalls, task requests, calendar shares, posts, documents that were dragged into a folder, and kinds nobody thought of. What is of no use the owner deletes in Outlook, and the index follows.
- **The stores and folders that are not read stay as they were:**

| Not read | Decided |
|---|---|
| Deleted Items, Junk E-mail | 0.1.0, proposed and not objected to; confirmed 2026-12-20 |
| the online archive, shared mailboxes | 0.1.0, by the owner |
| Drafts, Outbox, Sync Issues with its subfolders, RSS Feeds, Conversation History, hidden folders, and the other folders of `alwaysExcludedNames` | not asked in 0.1.0; confirmed 2026-12-20 |
| folders that are no mail folders (calendar, contacts, tasks, notes) | not asked in 0.1.0; confirmed 2026-12-20 |

- **The time and the place of a meeting are put in front of its text** ("When 时间", "Repeats 重复", "Where 地点"). Outlook shows them above the text and does not have them in it, so neither the search nor the notice would know them. The time is in the time zone of the computer that reads Outlook.
- **An item that was never received** (a document) gets the time at which it came into the folder. A mail without a time stays without one, as before.
- **The first run of 0.3.4 scans every folder completely, once.** The items were there all the time, so neither their modification time nor the number of items gives them away. The rule of a scan has a number (`engine.ItemRule`, column `scan_state.item_rule`, migration 7).

## Alternatives considered

- **Only meeting requests and cancellations.** The next kind would be missed in the same way.
- **A list of kinds in the settings.** Nobody knows the kinds before one is missing.
- **Count and log what is left out, and go on leaving it out.** Nothing is left out by its kind any more, so there is nothing to count.
- **Wait for the daily complete scan instead of a migration.** It would bring the items up to a day later, and nobody would know why they are not there.

---

# 中文

# 0001 哪些项目和文件夹要读

## 状态

0.3.4 采纳（2026-12-20），由主人决定。

## 背景

- 从 0.1.0 到 0.3.3，扫描只保留消息类别为 `IPM.Note*` 的项目。会议请求、取消、答复和其他所有类型都被丢掉，日志和页面上都不说。这条规则是写代码的一方自己定的，从没有问过主人，只在"限制"里写了一句。
- 2026-12-20，主人问收件箱里的五封信为什么 MailLens 没有读、也没有发通知：五封都是会议请求。在会读的文件夹里，每九个项目就有一个属于被丢掉的类型（2,555 个里有 285 个）。
- 一个按旧规则扫描过的 `.pst` 后来已经删除：当时没读到的，现在再也读不到了。

## 决定

- **邮件文件夹里的每一种项目都读**：邮件，会议请求、取消、答复和转发通知，报告（未送达、已送达、已读），邮件撤回，任务分配，日历共享，帖子，拖进文件夹的文档，以及没人想到的类型。没用的由主人在 Outlook 里删掉，索引会跟着删。
- **不读的存储和文件夹保持不变：**

| 不读 | 由谁决定 |
|---|---|
| 已删除邮件、垃圾邮件 | 0.1.0 时提出，没有反对；2026-12-20 确认 |
| 联机存档、共享邮箱 | 0.1.0，主人决定 |
| 草稿、发件箱、同步问题及其子文件夹、RSS 源、对话历史记录、隐藏文件夹，以及 `alwaysExcludedNames` 里的其他文件夹 | 0.1.0 时没有问；2026-12-20 确认 |
| 不是邮件文件夹的文件夹（日历、联系人、任务、便笺） | 0.1.0 时没有问；2026-12-20 确认 |

- **会议的时间和地点写在正文前面**（"When 时间"、"Repeats 重复"、"Where 地点"）。Outlook 把它们显示在正文上方，正文里并没有，所以不写的话搜索和通知都不知道。时间用读取 Outlook 的那台电脑的时区。
- **从未被"收到"的项目**（例如文档）用它进入文件夹的时间。没有时间的邮件和以前一样仍然没有时间。
- **0.3.4 的第一次运行会把每个文件夹完整扫描一次，只有一次。** 这些项目一直都在，所以修改时间和项目数都看不出来。扫描规则有一个编号（`engine.ItemRule`，`scan_state.item_rule` 列，第 7 次迁移）。

## 考虑过的其他做法

- **只加会议请求和取消。** 下一种类型会以同样的方式漏掉。
- **在设置里列出类型。** 没有漏掉之前，没人知道有哪些类型。
- **继续丢掉，但计数并写日志。** 现在不再按类型丢掉任何东西，没有什么可数的。
- **不做迁移，等每天一次的完整扫描。** 这些项目最多会晚一天出现，而且没人知道为什么还没有。
