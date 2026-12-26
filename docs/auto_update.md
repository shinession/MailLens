# English

# The automatic update

**Updated:** 2026-12-14 (maillens version 0.2.6). This describes `internal/selfupdate`, `cmd/maillens/update.go`, the health route of `internal/web` and the release part of `scripts\release.ps1`.

## 1. Overview

Since 0.2.6 `maillens serve` can replace itself with another build that is published in a release folder, without stopping the page: the new program starts beside the running one and takes its port over. The update is off by default (`update.enabled`).

It is meant for one computer that serves the page behind a reverse proxy without a second server: at the switch nobody listens for about a millisecond (section 4), so a request is almost never refused, and the sync with Outlook and the notice of unread mail never run in two processes at a time.

## 2. The release

The release folder (`update.release_dir`, a folder on the disk or a share; the program never asks a web server for it) holds two files:

| File | Content |
|---|---|
| `maillens.exe` | the program |
| `maillens.json` | the manifest (it has the name of the configuration file, in another folder) |

| Manifest field | Meaning |
|---|---|
| `latest_version` | the version, as `maillens.exe -version` prints it |
| `sha256`, `size` | of `maillens.exe` |
| `package_url` | the name of the program file next to the manifest; a path or an address is refused |
| `hmac` | HMAC-SHA256, hexadecimal, of `version\|sha256\|size` with `update.hmac_key` |

A version that differs from the running one is an update, also a lower one. A release with the running version is none. Without the key nobody who can write to the folder can make the computer run a program; they can still remove the release or put back an older signed one.

## 3. Processes

With the update on, the program that was started stays as the **launcher**. It opens no port and no database. It runs the **service** (the page, the sync and the notice) as a child process in the same console, with the same flags and folder, and talks to it over its standard input and output. The log of both goes to the console and to the log file.

- The launcher starts a service that ends unexpectedly again: after 1 s, doubled up to 1 minute. A service that never came up (a wrong setting, a port that is taken) ends the launcher with its exit code, as without the update.
- Ctrl+C stops both. When the launcher is ended (a task, `Stop-Process`) the service notices that its input has ended and stops.
- The launcher does not replace itself. It keeps running from the file it was started from, which an update renames to `maillens.old-<version>.exe`. To renew the launcher, stop it and start `maillens.exe` again.

## 4. What an update does

1. **Look.** The service reads the manifest 10 s after its start and then every `update.interval_minutes`.
2. **Copy and check.** Another version is copied to `maillens.new.exe` and compared with size and sha256. Then it is run twice: `-version` has to name the version of the manifest, and `check -update -config <the configuration file>` has to pass. That is `maillens check` without Outlook: the configuration, PostgreSQL, the sign-in and the attachment folder, so an update waits while the database or a service of the sign-in does not answer. It changes nothing.
3. **Exchange.** A copy of `maillens.new.exe` (made so that a virus scanner or a folder window that holds the downloaded file does not stop it) takes the place of `maillens.exe`, which becomes `maillens.old-<version>.exe` (the newest 3 are kept).
4. **Take over.** The launcher starts the new program. It opens the database and applies a migration, if the release has one, builds the page, and says that it wants the port. The running service then closes its listener, and the new program, which tries every millisecond, listens. The old service stops its sync and its notice and still answers on every connection it had accepted: running requests finish, a kept connection is answered with `Connection: close` at its next request or closes when it has been idle for 2 minutes. Then it ends.
5. **Probation.** `<web.base_path>/api/health` has to answer as the new version within 30 s, and the program has to go on running for 1 minute. Then it is accepted: only now does it start the sync and the notice of unread mail, and look for the next release. So the sync and the notice pause for about a minute at each update, and a new program that is taken back never touched Outlook.

## 5. The way back

| What happens | What the launcher does | Port |
|---|---|---|
| The new program ends, or is not ready for the port within 1 minute | puts the previous program back; the running service never stopped listening and goes on looking | stays open |
| It does not listen within 10 s after the running service was told to stop | ends the old service, which cuts its running requests, and waits 10 s more; then as below | closed meanwhile |
| Its health route does not answer within 30 s, or it ends during the probation | ends it, puts the previous program back and starts it | closed from the end of the new program until the previous one listens; with a health route that fails, the broken program holds the port for the 30 s |

A release that was taken back is recorded with its sha256 in `maillens.exe.rejected.json` next to the program and is not installed again; publish another build (removing its entry lets the same build be tried again). The program that was taken back stays as `maillens.rejected-<version>.exe`, the last one only.

There is no automatic way back after the probation. Publish the previous build (its two files), or by hand: stop the launcher, copy a `maillens.old-<version>.exe` to `maillens.exe`, set `update.enabled` to `false` or publish that version, and start it.

**Migrations.** The previous program serves on the database of the new one for a moment, and again after a way back. A migration must therefore leave the previous version working (add tables and columns; do not drop or rename what it uses). An older program on a newer schema applies nothing and runs.

## 6. Settings

| Key | Default | Meaning |
|---|---|---|
| `update.enabled` | `false` | replace the program with published releases |
| `update.release_dir` | `""` | the release folder; a relative folder is relative to the folder above `config` |
| `update.hmac_key` | `""` | the key the manifest must be signed with; a secret like the passwords of the file |
| `update.interval_minutes` | `5` | minutes between two looks, 1 to 1440 |

With `update.enabled` the folder and the key are required. When the folder of the program cannot take a new file, the service logs `automatic update is off` and runs without a launcher.

## 7. Turn it on for a computer

1. The first installation of 0.2.6 is by hand: stop `maillens serve`, replace `maillens.exe`, start it again.
2. The account that runs it has to be allowed to create and rename files in the folder of `maillens.exe`, and to read the release folder.
3. Fill the `update` section of `config\maillens.json` and restart once: the log says `maillens launcher started` with the manifest it reads.

## 8. Publish a release

1. Raise the version in `VERSION` and `internal\version\version.go`.
2. `.\scripts\release.ps1` builds the package as before, and with the key also `release\cd\maillens.exe` and `release\cd\maillens.json`, signed. The key comes from `-UpdateKey`, else the variable `MAILLENS_UPDATE_KEY`, else `update.hmac_key` of `config\maillens.json` of the repository; it is never printed. Without a key there is only a warning.
3. Copy the two files into the release folder, **the program first and the manifest last**.

Do not publish a rehearsal (`-Version`) into a real release folder.

Since 2026-12-26 CI does steps 2 and 3 for one release folder when a new version is pushed to `main` ([ci.md](ci.md)). It uses two parameters: `-KeyConfig` names a settings file whose `update.hmac_key` signs the release, and `-PublishDir` the release folder, into which only a newer version is put.

## 9. Log lines

| The log says | Meaning |
|---|---|
| `maillens launcher started` | the process is a launcher; `release=` is the manifest the service reads |
| `automatic update is off` | the folder of the program cannot take a new file; `error=` says why |
| `automatic update: a step failed ... step=manifest` | the manifest cannot be read, or is not signed with the key of this computer; the same text is logged once until a look succeeds |
| `... step=copy` | the program does not match the manifest, for example while it is still being copied; tried again |
| `... step=program` | the program says another version; not tried again until the manifest changes |
| `... step=check` | `check -update` of the new program failed; the text says what; tried again |
| `... step=install` | the files could not be exchanged; tried again, or not until the manifest changes when the program could not be put in place |
| `... step=rejected` | this release was taken back here before |
| `automatic update: the new program has taken the port over` | the switch has happened; the probation runs |
| `automatic update: the new program is accepted` | the update is done |
| `automatic update: the new program is taken back` | `reason=` says why |
| `the program was updated from=X to=Y` | written by the new program |

## 10. Limits

- At the switch nobody listens for about a millisecond. A connection that arrives then is refused (a browser tries again; a reverse proxy with only this server answers it with an error). The rehearsal below saw none in its 3 switches.
- A request that runs longer than 3 minutes after the switch is cut.
- The sync and the notice pause for the probation (about a minute).
- A restart of the computer, or a stop of the launcher, between the exchange and the acceptance is not followed by a way back: the next start runs the new program as any program.
- Sign-ins survive a switch only with `auth.redis` (the sessions and the Windows sign-ins in progress are kept there); without Redis everybody signs in again.

## 11. Verified and not verified

Verified on 2026-12-14:

- `go vet` and `go test ./...`: the code that comes from the other programs with its tests (the launcher, the link, the look for a release, the files, the manifest, the signature), and the tests of this program: the service starts its work at once without a launcher and with a launcher that started it, but only after the acceptance when it took the port over; a retired service lets the port go at once, stops its work and still answers the request it was serving; the health route answers anybody at any host with the status and the version only; the settings; `check -update`.
- A rehearsal with real programs on the loopback interface of a developer computer, against a scratch PostgreSQL, the page at `/maillens` without a sign-in and without a sync, and four clients that sent requests all the time (two on kept connections, two with a new connection for each request): 16 checks passed, 42,883 requests in all.
  - 0.2.6 under its launcher, 0.2.7 published (a build of the same source with another version): copied, checked and put in place 13 s after the start; 2 ms between the log line of the old service giving up the port and that of the new one listening; **no request failed** (33,672 so far); the old program was kept as `maillens.old-0.2.6.exe`, the new one said it was updated, and it was accepted after the probation.
  - A broken 0.2.8 (a stand-in that passes `-version` and `check -update`, takes the port over, answers nothing and ends 2 s later): taken back when it ended, 0.2.7 put back and listening again 94 ms later; the 4 requests that had reached the broken program failed; the release was recorded in `maillens.exe.rejected.json`, the program kept as `maillens.rejected-0.2.8.exe`, and the next look (10 s later) did not try it again.
  - Ctrl+Break on the launcher: it ended with code 0 and no service of the rehearsal was left running.
- 22 changes of the new code (the start and the end of the work under a launcher, the retirement, the health route, the settings, the checker, the health path of the launcher, the exchange of a held copy), each taken in turn: every one made a test fail. One survived at first (a service without a launcher that did not wait for its work to end), so the fake work of the tests now takes a moment to stop; three did not compile at first and were written again. A change that would make `check -update` read Outlook was not run as a mutation (its test would have reached the Outlook of the computer); `check -update` was run by hand against the scratch PostgreSQL instead: it checked the configuration, PostgreSQL, the sign-in and the attachment folder, showed no Outlook row and ended with 0.
- `scripts\release.ps1` with a test key into a scratch folder: the manifest it wrote has the version, sha256, size and signature that the program checks.

Not verified: a real computer with Outlook and the sync on; the sign-in and Redis across a switch; a share as the release folder; what a virus scanner of a server does with a newly copied program; a reverse proxy in front during a switch.

# 中文

# 自动更新

**更新日期：** 2026-12-14（maillens 版本 0.2.6）。本文描述 `internal/selfupdate`、`cmd/maillens/update.go`、`internal/web` 的健康检查接口，以及 `scripts\release.ps1` 中发布的部分。

## 1. 概述

从 0.2.6 起，`maillens serve` 可以把自己换成发布文件夹里的另一个版本，页面不停：新程序在正在运行的程序旁边启动，并接管它的端口。自动更新默认关闭（`update.enabled`）。

它面向的是只有一台电脑、在反向代理后面提供页面、没有第二台服务器的情况：切换时大约有一毫秒没有程序监听（第 4 节），所以请求几乎不会被拒绝；与 Outlook 的同步和未读邮件通知也绝不会同时在两个进程里运行。

## 2. 发布

发布文件夹（`update.release_dir`，本机磁盘上的文件夹或共享文件夹；程序从不通过网页服务器读取它）里有两个文件：

| 文件 | 内容 |
|---|---|
| `maillens.exe` | 程序 |
| `maillens.json` | 清单（与配置文件同名，在另一个文件夹里） |

| 清单字段 | 含义 |
|---|---|
| `latest_version` | 版本，与 `maillens.exe -version` 打印的相同 |
| `sha256`、`size` | `maillens.exe` 的 sha256 和大小 |
| `package_url` | 清单旁边程序文件的文件名；路径或网址会被拒绝 |
| `hmac` | 用 `update.hmac_key` 对 `version\|sha256\|size` 计算的 HMAC-SHA256，十六进制 |

与正在运行的版本不同的版本就是一次更新，版本更低也算。版本与正在运行的相同的发布不算更新。没有这把 key，能写这个文件夹的人也无法让电脑运行某个程序；但他们仍然可以删掉发布，或者放回一个更早的、签过名的版本。

## 3. 进程

自动更新开启时，被启动的程序会留下来做 **launcher**。它不打开端口，也不连数据库。它把**服务**（页面、同步和通知）作为子进程在同一个控制台里运行，参数和文件夹都相同，并通过子进程的标准输入和输出与它对话。两者的日志都写到控制台和日志文件。

- 服务意外结束时，launcher 会重新启动它：等 1 秒，之后每次加倍，最多 1 分钟。从未起来过的服务（设置错误、端口被占用）会让 launcher 以它的退出码结束，与不开自动更新时一样。
- Ctrl+C 会同时停止两者。launcher 被结束时（计划任务、`Stop-Process`），服务会发现自己的输入已结束，随之停止。
- launcher 不替换自己。它一直从启动它的那个文件运行，而更新会把那个文件改名为 `maillens.old-<version>.exe`。要更新 launcher，停掉它，再重新启动 `maillens.exe`。

## 4. 一次更新做什么

1. **查看。** 服务在启动 10 秒后读取清单，之后每隔 `update.interval_minutes` 读一次。
2. **复制并检查。** 版本不同时，复制为 `maillens.new.exe`，与大小和 sha256 比对。然后运行它两次：`-version` 必须给出清单里的版本；`check -update -config <配置文件>` 必须通过。这就是不含 Outlook 的 `maillens check`：配置、PostgreSQL、登录和附件文件夹，所以数据库或登录用到的某个服务没有应答时，更新会等待。它不改动任何东西。
3. **交换。** 用 `maillens.new.exe` 的一个副本（这样即使杀毒软件或文件夹窗口占着下载的文件，也不会卡住）取代 `maillens.exe`，原来的 `maillens.exe` 改名为 `maillens.old-<version>.exe`（保留最新的 3 个）。
4. **接管。** launcher 启动新程序。新程序打开数据库，如果这个版本带有迁移就执行迁移，准备好页面，然后表示它要端口。这时正在运行的服务关闭监听，每毫秒尝试一次的新程序开始监听。旧服务停掉同步和通知，并继续应答它已经接受的每个连接：正在处理的请求做完；保持着的连接在下一个请求时应答并带上 `Connection: close`，或者空闲 2 分钟后关闭。然后旧服务结束。
5. **试用期。** `<web.base_path>/api/health` 必须在 30 秒内以新版本号应答，并且程序要持续运行 1 分钟。之后它被接受：直到这时，它才开始同步和未读邮件通知，并查找下一个发布。所以每次更新时同步和通知会暂停大约一分钟；被退回的新程序从未碰过 Outlook。

## 5. 退回

| 发生的情况 | launcher 做什么 | 端口 |
|---|---|---|
| 新程序结束，或者 1 分钟内没有准备好接端口 | 放回之前的程序；正在运行的服务从未停止监听，继续查找发布 | 一直开着 |
| 告诉正在运行的服务停止后，新程序 10 秒内没有监听 | 结束旧服务（会中断它正在处理的请求），再等 10 秒；之后同下一行 | 这期间关闭 |
| 新程序的健康检查 30 秒内没有应答，或者它在试用期内结束 | 结束它，放回之前的程序并启动 | 从新程序结束到之前的程序开始监听这段时间关闭；如果是健康检查失败，坏程序会占着端口这 30 秒 |

被退回的发布会以它的 sha256 记录在程序旁边的 `maillens.exe.rejected.json` 里，不会再安装；请发布另一个版本（删掉它那一条，同一个版本就能再试一次）。被退回的程序保留为 `maillens.rejected-<version>.exe`，只保留最后一个。

试用期过后没有自动退回。请发布之前的版本（它的两个文件），或者手动：停掉 launcher，把一个 `maillens.old-<version>.exe` 复制为 `maillens.exe`，把 `update.enabled` 设为 `false` 或者发布那个版本，然后启动。

**迁移。** 之前的程序会在新程序的数据库上运行一小会儿，退回之后也是如此。所以一次迁移必须让之前的版本还能工作（只加表和列；不删除、不改名它用到的东西）。旧程序遇到更新的表结构时什么也不执行，照常运行。

## 6. 设置

| 键 | 默认值 | 含义 |
|---|---|---|
| `update.enabled` | `false` | 用发布的版本替换程序 |
| `update.release_dir` | `""` | 发布文件夹；相对路径相对于 `config` 的上一级 |
| `update.hmac_key` | `""` | 清单必须用它签名的 key；与文件里的密码一样是机密 |
| `update.interval_minutes` | `5` | 两次查看之间的分钟数，1 到 1440 |

开启 `update.enabled` 时，文件夹和 key 都必须填写。程序所在的文件夹不能新建文件时，服务记录 `automatic update is off`，并在没有 launcher 的情况下运行。

## 7. 为一台电脑开启

1. 第一次安装 0.2.6 要手动：停掉 `maillens serve`，替换 `maillens.exe`，再启动。
2. 运行它的账号必须能在 `maillens.exe` 所在文件夹里新建和改名文件，并能读取发布文件夹。
3. 填写 `config\maillens.json` 的 `update` 部分，重启一次：日志会写 `maillens launcher started` 以及它读取的清单。

## 8. 发布一个版本

1. 在 `VERSION` 和 `internal\version\version.go` 里提高版本号。
2. `.\scripts\release.ps1` 照旧打包；有 key 时，还会生成签好名的 `release\cd\maillens.exe` 和 `release\cd\maillens.json`。key 依次取自 `-UpdateKey`、环境变量 `MAILLENS_UPDATE_KEY`、仓库里 `config\maillens.json` 的 `update.hmac_key`；它从不被打印。没有 key 时只给出一条警告。
3. 把这两个文件复制到发布文件夹，**先复制程序，最后复制清单**。

不要把演练用的版本（`-Version`）发布到真正的发布文件夹。

自 2026-12-26 起，把新版本推送到 `main` 时，CI 会为一个发布文件夹完成第 2 和第 3 步（[ci.md](ci.md)）。它用到两个参数：`-KeyConfig` 指定一个设置文件，用其中的 `update.hmac_key` 签名；`-PublishDir` 指定发布文件夹，只有更新的版本才会放进去。

## 9. 日志行

| 日志写的是 | 含义 |
|---|---|
| `maillens launcher started` | 这个进程是 launcher；`release=` 是服务读取的清单 |
| `automatic update is off` | 程序所在的文件夹不能新建文件；`error=` 说明原因 |
| `automatic update: a step failed ... step=manifest` | 清单读不到，或者不是用这台电脑的 key 签的名；同样的文字只记录一次，直到某次查看成功 |
| `... step=copy` | 程序与清单不符，例如还在复制中；会重试 |
| `... step=program` | 程序说的是另一个版本；清单改变之前不再尝试 |
| `... step=check` | 新程序的 `check -update` 失败，文字说明原因；会重试 |
| `... step=install` | 文件没能交换；会重试，或者如果程序没能放到位，在清单改变之前不再尝试 |
| `... step=rejected` | 这个发布之前在这里被退回过 |
| `automatic update: the new program has taken the port over` | 切换已经发生，试用期开始 |
| `automatic update: the new program is accepted` | 更新完成 |
| `automatic update: the new program is taken back` | `reason=` 说明原因 |
| `the program was updated from=X to=Y` | 由新程序写入 |

## 10. 局限

- 切换时大约有一毫秒没有程序监听。这一刻到达的连接会被拒绝（浏览器会自己重试；只有这一台服务器的反向代理会对它回一个错误）。下面的演练在 3 次切换中一次也没有遇到。
- 切换后运行超过 3 分钟的请求会被中断。
- 试用期（大约一分钟）内同步和通知暂停。
- 在交换之后、被接受之前，如果电脑重启或 launcher 被停掉，不会自动退回：下次启动会把新程序当作普通程序运行。
- 只有配置了 `auth.redis` 时，登录才能在切换后保留（会话和进行中的 Windows 登录都存在那里）；没有 Redis 时所有人要重新登录。

## 11. 已验证与未验证

2026-12-14 已验证：

- `go vet` 和 `go test ./...`：从其他程序搬来的代码及其测试（launcher、link、查找发布、文件、清单、签名），以及本程序的测试：没有 launcher 时、以及由 launcher 启动时，服务立刻开始后台工作，但接管端口的服务要等被接受之后才开始；被替换的服务立刻让出端口，停掉后台工作，并仍然应答它正在处理的请求；健康检查接口对任何人、任何主机名只返回状态和版本；设置；`check -update`。
- 在一台开发电脑的本机回环地址上用真实程序演练，连接临时的 PostgreSQL，页面在 `/maillens`，不登录、不同步，四个客户端一直在发请求（两个用保持的连接，两个每次请求新建连接）：16 项检查全部通过，共 42,883 个请求。
  - 0.2.6 在 launcher 下运行，发布 0.2.7（同一份源码、只改了版本号的构建）：启动 13 秒后完成复制、检查和替换；旧服务让出端口的日志行与新程序开始监听的日志行之间相差 2 毫秒；**没有一个请求失败**（到这时共 33,672 个）；旧程序保留为 `maillens.old-0.2.6.exe`，新程序记录了自己是更新上来的，试用期过后被接受。
  - 一个坏的 0.2.8（替身程序：能通过 `-version` 和 `check -update`，接管端口后什么也不应答，2 秒后结束）：它结束时被退回，0.2.7 被放回，94 毫秒后重新监听；已经到达坏程序的 4 个请求失败；这个发布被记录到 `maillens.exe.rejected.json`，程序保留为 `maillens.rejected-0.2.8.exe`，下一次查看（10 秒后）没有再尝试它。
  - 对 launcher 发送 Ctrl+Break：它以退出码 0 结束，演练中没有任何服务进程留下。
- 对新代码做了 22 处改动，逐一测试（launcher 下后台工作的开始和结束、替换、健康检查接口、设置、检查程序、launcher 的健康检查路径、被占用副本的交换）：每一处都让测试失败。其中一处起初没被发现（没有 launcher 的服务不等后台工作结束），所以测试里的假后台工作现在要过一会儿才停下；三处起初编译不过，重写之后都被抓到。让 `check -update` 读取 Outlook 的那处改动没有作为变异来运行（它的测试会碰到这台电脑上的 Outlook）；改为对临时 PostgreSQL 手动运行 `check -update`：它检查了配置、PostgreSQL、登录和附件文件夹，没有 Outlook 那一行，退出码为 0。
- 用测试 key 把 `scripts\release.ps1` 输出到临时文件夹：它写出的清单里的版本、sha256、大小和签名，与程序检查的一致。

未验证：一台装着 Outlook、开着同步的真实电脑；切换时的登录和 Redis；用共享文件夹做发布文件夹；服务器上的杀毒软件对新复制的程序会怎样；切换时前面有反向代理的情况。
