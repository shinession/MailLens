# English

# 0003 When the client updates itself

## Status

Accepted for 0.3.5 (2026-12-20), by the owner: a time that can be set, 10 minutes by default, 0 switches the automatic update off.

## Context

- The client follows the program of its page since 0.3.2. How often it looked was never asked: the assistant had written "once an hour" into the code, and neither the settings, nor the documents, nor a report said so.
- On 2026-12-20 the page got 0.3.4 nine minutes after a client had looked. The owner found the client still at 0.3.3, with nothing in the window or the log that said when it would look again.

## Decision

| Decision | Who | Instead of |
|---|---|---|
| The client looks for a new version every `update_minutes`, **10 by default**, set in the window ("Updates"). Clients of 0.3.4 and older get the 10 minutes with the update | proposed by the assistant, accepted by the owner | once an hour, fixed |
| **0 switches the automatic update off** | the owner | a switch of its own |
| The window shows this version, when it last looked and what came of it, and has **Check now** | proposed by the assistant, accepted by the owner | nothing to see |
| A download that fails is tried again at the next look | proposed by the assistant, accepted by the owner | an hour later |
| The first look is 10 seconds after the start; a new program is put in place after a run of the sync, or at once with **Restart now**; a client never goes back to an older version | the assistant in 0.3.2 without saying so; told to the owner and kept on 2026-12-20 | |
| With 0, **Check now** still works: it downloads and checks the new program, which then waits for **Restart now**, also when no sync runs | the assistant | the button off as well; or put in place like with the automatic update |
| With 0 the window does not say by itself that the page is newer | the assistant | a line "a new version is there" that the person did not ask for |
| With 0 the client still asks the page once an hour what it offers (whether it keeps attachments and sends notices) | the assistant | old answers until the next start |
| From 1 to 1440 minutes, like `update.interval_minutes` of the page. An empty field is refused, not taken for 0; a number out of the limits in `client.json` counts as 10 | the assistant | |
| Switched on, the client looks at once; another time counts from the last look | the assistant | a full interval after every save |
| A program that is ready is dropped when the page runs another version by the next look | the assistant | a version put in place that the page no longer runs |
| The log names the setting at the start and when it changes, every **Check now**, a download, an update, and a problem once until it changes. **A look that found nothing is not logged** (144 lines a day); the window shows the last one, which is forgotten when MailLens ends | the assistant | a line for every look |

## Consequences

- A new program of the page reaches a running client after at most the time of the setting and one interval of the sync.
- With 0 a client can fall behind its page. Nothing refuses it; a page that changed the interface may no longer understand it, and the sync then fails until the person presses **Check now** and **Restart now**.
- The restart does not wait for an open "Settings": what was not saved there has to be filled in again.

## Alternatives considered

- **The page tells its clients at once** (a version in every answer of the sync). Quicker by some minutes, but a second way to the same thing, and the interval would still be needed while no sync runs.

---

# 中文

# 0003 客户端什么时候更新自己

## 状态

0.3.5 采纳（2026-12-20），由主人决定：间隔可以设置，默认 10 分钟，填 0 关闭自动更新。

## 背景

- 从 0.3.2 起客户端跟随网页的程序。多久检查一次从来没有问过：AI 把"每小时一次"写死在代码里，设置、文档和报告里都没有说。
- 2026-12-20，网页换成 0.3.4 时，客户端刚在九分钟前检查过。主人发现客户端还停在 0.3.3，而窗口和日志里都看不到它下次什么时候检查。

## 决定

| 决定 | 谁 | 而不是 |
|---|---|---|
| 客户端每隔 `update_minutes` 分钟检查一次新版本，**默认 10**，在窗口的"更新"里设置。0.3.4 及更早的客户端更新后就是 10 分钟 | AI 提议，主人同意 | 固定每小时一次 |
| **填 0 关闭自动更新** | 主人 | 另外加一个开关 |
| 窗口显示当前版本、上次检查的时间和结果，并有**立即检查** | AI 提议，主人同意 | 什么都看不到 |
| 下载失败，下次检查时再试 | AI 提议，主人同意 | 一小时后再试 |
| 启动 10 秒后第一次检查；新程序在一次同步结束后换上，或按**立即重启**马上换上；客户端从不退回旧版本 | AI 在 0.3.2 定的，当时没有说明；2026-12-20 告诉主人后保留 | |
| 填 0 时**立即检查**仍然可用：它下载并核对新程序，然后等人按**立即重启**，没有同步在运行时也一样 | AI | 按钮也停用；或像自动更新那样直接换上 |
| 填 0 时，窗口不会主动说网页有新版本 | AI | 显示一行没人要的"有新版本" |
| 填 0 时，客户端仍每小时问一次网页提供什么（是否保存附件、是否发送提醒） | AI | 直到下次启动都用旧的答案 |
| 1 到 1440 分钟，和网页的 `update.interval_minutes` 一样。空着会被拒绝，不当成 0；`client.json` 里超出范围的数字按 10 处理 | AI | |
| 重新打开时马上检查一次；改成别的间隔时从上次检查算起 | AI | 每次保存后都重新等满一个间隔 |
| 已经准备好的程序，如果下次检查时网页运行的是另一个版本，就丢弃 | AI | 换上一个网页已经不用的版本 |
| 日志记录：启动时和改动时的设置、每次**立即检查**、下载、更新，以及问题（同一个问题只记一次，直到它变化）。**没有发现新版本的检查不记日志**（一天 144 行）；窗口显示最近一次，MailLens 退出后就不再保留 | AI | 每次检查记一行 |

## 结果

- 网页换了新程序后，正在运行的客户端最多经过"设置的间隔 + 一个同步间隔"就会换上。
- 填 0 的客户端可能落后于网页。没有什么会拒绝它；但如果网页改了接口，可能不再认得它，这时同步会失败，直到按下**立即检查**和**立即重启**。
- 重启不会等待打开着的"设置"：里面还没有保存的内容要重新填写。

## 考虑过的其他做法

- **网页马上告诉客户端**（在同步的每个回答里带上版本）。会快几分钟，但这是做同一件事的第二条路，而且没有同步在运行时仍然需要这个间隔。
