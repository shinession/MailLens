# English

# 0005 The requests to the Dash application are signed with a program key

## Status

Written and tested for 0.3.6 (2026-12-27), not released.

## Context

- MailLens asks the API of the Dash application about accounts and passwords (route `user`) and signed with `api.salt_3`, which every program shares. The owner replaces these salts by keys.
- Version 0.5.2 of that API deletes the route `sso_result`, through which MailLens could read the result of a Windows sign-in with `api.salt_2`. MailLens on s3 has used its own key at the sign-on service since 0.2.7.

## Decision

What no longer works comes first.

| Decision | Who | Instead of |
|---|---|---|
| **`auth.sso_salt` is gone. With `auth.sso_server` the key `auth.sso_key` is needed**, and MailLens does not start without it, as before when both were empty | the assistant, after the owner had the route deleted | a way that can only fail |
| An `auth.sso_salt` that is still in the settings is ignored and named in the warning about unknown keys | as every unknown key since 0.2.5 | an error |
| `auth.dash_api_key` signs the requests when it is set, `auth.dash_api_salt` otherwise | agreed by the owner; the name by the assistant | the key only |
| MailLens gets a key of its own, of the group `User-mgmt` | proposed by the assistant | the key of `dash_go`: the web log could not tell the two apart |
| A refused key is not replaced by the salt and not asked again | the assistant | a missing grant that nobody notices |
| `internal/pyobj`, which read pickles for the old way only, is deleted | the assistant | code that nothing uses |

## Consequences

- The settings can be copied before the update: 0.3.5 ignores `dash_api_key`.
- To go back to the salt, empty `dash_api_key` and restart.

---

# 中文

# 0005 发往 Dash 应用的请求用程序密钥签名

## 状态

为 0.3.6 编写并测试（2026-12-27），尚未发布。

## 背景

- MailLens 向 Dash 应用的 API 询问账号和口令（接口 `user`），一直用所有程序共用的 `api.salt_3` 签名。主人正在用密钥取代这些盐值。
- 该 API 的 0.5.2 版删除了 `sso_result` 接口，MailLens 原本可以通过它用 `api.salt_2` 读取 Windows 登录的结果。s3 上的 MailLens 自 0.2.7 起已使用自己在登录服务中的 key。

## 决定

不再可用的内容排在最前面。

| 决定 | 谁 | 没有采用 |
|---|---|---|
| **取消 `auth.sso_salt`。设置了 `auth.sso_server` 时必须有 `auth.sso_key`**，否则 MailLens 不启动，与以前两者都为空时相同 | AI，在主人决定删除该接口之后 | 保留一条只会失败的路 |
| 设置里仍有 `auth.sso_salt` 时忽略它，并在未知键的警告中列出 | 与 0.2.5 起的所有未知键相同 | 报错 |
| 设置了 `auth.dash_api_key` 就用它签名，否则用 `auth.dash_api_salt` | 主人同意；名称由 AI 决定 | 只接受密钥 |
| MailLens 用自己的一把密钥，属于 `User-mgmt` 组 | AI 建议 | 与 `dash_go` 共用密钥：web log 分不清两者 |
| 密钥被拒绝时不改用盐值，也不重复询问 | AI | 缺少授权却没有人发现 |
| 删除 `internal/pyobj`，它只为旧方式读取 pickle | AI | 保留没有人使用的代码 |

## 影响

- 可以在更新之前先复制设置：0.3.5 会忽略 `dash_api_key`。
- 要退回盐值时，清空 `dash_api_key` 并重启。
