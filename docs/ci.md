# English

# CI: Tests and Release on Every Push

**Updated:** 2026-12-26. This describes `.gitea/workflows/ci.yml` and `-PublishDir` of `scripts/release.ps1`. The decisions are in [adr/0004-ci.md](adr/0004-ci.md).

## 1. What happens

A push of `main` to the Gitea server starts a run on the runner. It can also be started by hand on the Actions page. **Pull requests and other branches are not tested, and neither is anything that needs PostgreSQL (`MAILLENS_TEST_PG` is not set).** The job does not run for a fork of the repository.

1. The runner checks the repository out into a folder of its own, so only what is committed counts.
2. It runs `scripts\release.ps1`: `go vet` and `go test ./...` first, then the build and the signature. Outlook is not touched. When something fails, the run is red and nothing is published.
3. The version is compared with the one that is published in the folder `MAILLENS_PUBLISH_DIR`:

| Version in `VERSION` | Result |
|---|---|
| newer than the published one | `maillens.exe` and then `maillens.json` are written |
| the same | Nothing is published, the run is green (`Nothing to do`) |
| older | Nothing is published, the run is red |
| no `maillens.json` in the folder, or a version that is not a number like `0.3.5` | Nothing is published, the run is red |

So a push without a new version is only tested. To release, raise the version ([auto_update.md](auto_update.md), section 8) and push.

## 2. Settings

They are set in `config.yaml` of the runner, not in this repository. The runner reads the file at its start only.

| Setting | Meaning |
|---|---|
| `MAILLENS_PUBLISH_DIR` | The folder a new version goes to: the release folder on the computer of the runner. Without it nothing is published |
| `MAILLENS_KEY_CONFIG` | A settings file whose `update.hmac_key` signs the release; nothing else is read from it. Without it the run is red |

- Copying a release to another server stays work by hand: `maillens.exe` first and `maillens.json` last. The clients take their program from their page, so they change only when its server does.
- The package for a first installation (`release\maillens-<version>-windows-amd64\` and its zip) is not kept; make it with `scripts\release.ps1` by hand.

## 3. Troubleshooting

- **The run waits and does not start:** the runner is not running. After 24 hours the run is cancelled.
- **Going back to an older version** is not possible through CI. Run `scripts\release.ps1` by hand on the older source, without `-PublishDir`.

## 4. Verification

2026-12-26, **without the runner**, with the steps of `ci.yml` in a clean copy of `d71fb65` with this change, publishing to temporary folders: all 21 packages with tests passed, and 0.3.5 was published in place of an older version, with the right size, sha256 and signature. The other rows of the table behaved as written; so did another branch, a missing `MAILLENS_PUBLISH_DIR`, a missing key setting and a missing key file. A failing test published nothing. Not verified: a run on the runner, above all the condition that leaves forks out.

---

# 中文

# CI：每次推送时测试并发布

**更新日期：** 2026-12-26。本文描述 `.gitea/workflows/ci.yml` 和 `scripts/release.ps1` 的 `-PublishDir`。决策见 [adr/0004-ci.md](adr/0004-ci.md)。

## 1. 会发生什么

把 `main` 推送到 Gitea 服务器时，runner 会开始一次运行。也可以在 Actions 页面手动运行。**pull request 和其他分支不测试，需要 PostgreSQL 的测试也不运行（没有设置 `MAILLENS_TEST_PG`）。** 本仓库的 fork 不会运行这个作业。

1. runner 把仓库检出到自己的文件夹，所以只有已提交的内容算数。
2. 运行 `scripts\release.ps1`：先 `go vet` 和 `go test ./...`，再构建并签名。不会碰 Outlook。有任何一步失败时，运行变红，不发布任何内容。
3. 把版本与文件夹 `MAILLENS_PUBLISH_DIR` 中已发布的版本比较：

| `VERSION` 中的版本 | 结果 |
|---|---|
| 比已发布的新 | 先写入 `maillens.exe`，再写入 `maillens.json` |
| 相同 | 不发布，运行为绿色（`Nothing to do`） |
| 更旧 | 不发布，运行变红 |
| 文件夹中没有 `maillens.json`，或版本不是 `0.3.5` 这样的数字 | 不发布，运行变红 |

所以没有新版本的推送只做测试。要发布时，提高版本号（[auto_update.md](auto_update.md)，第 8 节）并推送。

## 2. 设置

这些设置在 runner 的 `config.yaml` 中，不在本仓库中。runner 只在启动时读取这个文件。

| 设置 | 含义 |
|---|---|
| `MAILLENS_PUBLISH_DIR` | 新版本放到哪个文件夹：runner 所在电脑上的发布文件夹。没有它时不发布 |
| `MAILLENS_KEY_CONFIG` | 一个设置文件，用其中的 `update.hmac_key` 为发布签名；不读取其他内容。没有它时运行变红 |

- 把发布复制到其他服务器仍由人工完成：先 `maillens.exe`，最后 `maillens.json`。客户端从它的网页取程序，所以只有网页的服务器更新了，客户端才会变。
- 首次安装用的包（`release\maillens-<版本>-windows-amd64\` 及其 zip）不保留；需要时人工运行 `scripts\release.ps1`。

## 3. 故障排查

- **运行一直等待、没有开始：** runner 没有启动。24 小时后该运行会被取消。
- **退回旧版本** 不能通过 CI 完成。请在旧的源代码上人工运行 `scripts\release.ps1`，不带 `-PublishDir`。

## 4. 验证

2026-12-26，**不经过 runner**，在 `d71fb65` 加上本次改动的干净副本中运行 `ci.yml` 的步骤，发布到临时文件夹：21 个有测试的包全部通过，0.3.5 取代了一个更旧的版本，大小、sha256 和签名都正确。表中其他各行都与描述一致；其他分支、没有 `MAILLENS_PUBLISH_DIR`、没有密钥设置和密钥文件不存在的情况也一致。有测试失败时没有发布。未验证：在 runner 上的运行，尤其是排除 fork 的条件。
