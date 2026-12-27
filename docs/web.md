# English

# The web page, the sign-in and who sees what

**Updated:** 2026-12-16 (maillens version 0.2.7: `auth.sso_key`, section 2; the rest is of 2026-12-03, version 0.1.8). This describes `internal/web`, `internal/auth`, `internal/access`, `internal/accounts`, `internal/dashapi`, `internal/mailhtml`, and the recipients part of `internal/engine`, `internal/source/outlook` and `internal/store/pg`. The rest of the program is in [design.md](design.md).

## 1. Two ways to run the page

| | without `auth.enabled` (the default) | with `auth.enabled` |
|---|---|---|
| Listens on | a loopback address only (`web.listen` is refused otherwise) | any address: `web.listen` |
| Answers | requests for a loopback host name only | every host name, or those in `web.allowed_hosts` |
| Sign-in | none: the person at this computer is the owner of the mailbox | required for every page and every call; open are only the login page, the files it needs (`/static/`) and the language switch |
| Shows | all mail | by the rules of section 4 |
| Sessions | none | in Redis (`auth.redis`) or in the memory of the program |

The page only reads in both ways. It sets no CORS headers, and every answer carries `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY` and a Content-Security-Policy (`default-src 'self'`, no inline script or style).

## 2. Setup behind a reverse proxy

TLS is ended by a reverse proxy (nginx) in front of maillens; maillens itself speaks plain HTTP and should listen on `127.0.0.1` when the proxy runs on the same machine.

### 2.1 The settings

All settings are in `config\maillens.json` (never in a database). The example file `config\maillens.example.json` has every key, empty or with its default. A filled-in example, with placeholders:

```json
{
  "web": {
    "listen": "127.0.0.1:8765",
    "base_path": "/maillens",
    "trusted_proxies": ["127.0.0.1", "::1"],
    "allowed_hosts": ["mail.example.com"],
    "photo_url_template": "/api/static/hr/{ee_code}.webp"
  },
  "auth": {
    "enabled": true,
    "owner_email": "jane.doe@example.com",
    "session_hours": 24,
    "password_login": true,
    "dash_api_url": "http://dash-server/api",
    "dash_api_key": "<the program key of MailLens at the API of the Dash application>",
    "sso_server": "sso-server",
    "sso_key": "<the key of MailLens at the sign-on service>",
    "sso_require_same_ip": true,
    "users": { "host": "db-server", "port": 5432, "database": "Auth", "user": "<a user that may read the table>", "password": "<its password>", "sslmode": "disable", "schema": "", "table": "T_USER_ALL" },
    "redis": { "host": "redis-server", "port": 6379, "db": 0, "password": "" }
  }
}
```

| Key | Meaning and rules |
|---|---|
| `web.listen` | `host:port`. Without `auth.enabled` it must be a loopback address. |
| `web.base_path` | The prefix when the proxy serves the page below a path, such as `/maillens`: letters, digits and `- . _ ~` between slashes, no trailing slash. Empty serves at the root. Everything lives below it: the pages, `/static/`, `/api/`, `/attachment/`, `/office/`, `/auth/` and the cookies. An address outside it is a 404, and `/maillens` is redirected to `/maillens/`. **The proxy keeps the prefix** (section 2.2). |
| `web.trusted_proxies` | Addresses or networks (`10.0.0.0/8`) of the proxies whose `X-Forwarded-For` is believed. The address of the browser is the nearest address in that header that is not a trusted proxy, and only for a connection that comes from one. Without a match the address of the connection is used. Default: `127.0.0.1` and `::1`. |
| `web.allowed_hosts` | The host names the page answers to when `auth.enabled` (case and port do not count); empty answers to any. Without `auth.enabled` only loopback names are answered, whatever this says. |
| `web.photo_url_template` | Where the picture of a person is, with `{ee_code}` replaced by the employee code. It is an address on the **same host** and is **not** prefixed with `web.base_path`: the proxy has to send it to wherever the pictures are (the place the Dash application serves them from). Empty shows the initials only. |
| `web.office_open.*` | The opening of Excel, Word and PowerPoint attachments in the program of the reader (6.2). `enabled` (default `true`; it needs `attachments.dir`), `mode` (`ofv`, the default: Office opens a read only copy; `ofe`: for editing, still a copy, nothing is saved back) and the lists `excel`, `word` and `powerpoint` of file types (extensions, lower case, without the dot; the defaults are the lists of the Dash application: `xlsx xls csv xlsm xlsb xltx xltm xlt xlam xla xlw xlr xlk`, `doc docx docm dot dotm dotx odt rtf wps xml xps`, `ppt pptx ppsx pptm potx potm ppsm pps ppam ppa`). A type may be in one list only. A type that is in none of them is downloaded, a PDF is shown by the browser whatever is set here. |
| `auth.enabled` | Turns the sign-in on. |
| `auth.owner_email` | The e-mail address of the owner of the mailbox. The active account whose address in the account table is this one is the administrator (section 4). |
| `auth.session_hours` | How long a session stays valid without a request, 1 to 168. Every request starts the time again. |
| `auth.password_login` | The login page asks for an account and a password. With it off, `auth.sso_server` must be set. |
| `auth.dash_api_url` | The API of the Dash application, including `/api`. It checks passwords and finds the person behind a Windows sign-in. |
| `auth.dash_api_key` | Since 0.3.6: the program key of MailLens at that API (version 0.5.0 or later), `Authorization: Bearer <key>`. An administrator makes it on the page of the keys of the API (`/api/docs/keys`) as a program key of a permission group that is granted the route `user` (`User-mgmt`). The web log of the API then names MailLens, and the key can be ended for MailLens alone. `maillens check` says whether the API takes it. |
| `auth.dash_api_salt` | The `api.salt_3` of the Dash application, which signs when `auth.dash_api_key` is empty. Every program shares it. One of the two is needed. |
| `auth.sso_server` | The host of the Windows single sign-on service (`host`, `host:port` or `http(s)://host[:port]`). Empty: no Windows sign-in. |
| `auth.sso_key` | Since 0.2.7: the key of MailLens at that service (version 0.1.3 or later), made there with `scripts/new_key.py maillens`. MailLens then asks `POST /sso/api/result` itself, the log of the service names it as the caller, and the key can be ended there for MailLens alone. `maillens check` says whether the service takes it. It is needed with `auth.sso_server`: the way through the Dash application (`auth.sso_salt`) ended in 0.3.6. |
| `auth.sso_require_same_ip` | A Windows sign-in only counts for the address it was started from (3.2). |
| `auth.users.*` | The PostgreSQL database and table of the accounts of the Dash application (`T_USER_ALL`). Use a user that can only read it. An empty `schema` uses the search path of the connection. |
| `auth.redis.*` | Where the sessions are kept. Without a `host` they are kept in the memory of the program: a restart signs everybody out and only one program can serve the page. |

### 2.2 nginx

```nginx
server {
    listen 443 ssl;
    server_name mail.example.com;
    # ssl_certificate and ssl_certificate_key as usual

    location /maillens/ {
        # No path after the address: nginx passes the URI as it came, so the prefix is kept.
        proxy_pass         http://127.0.0.1:8765;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }

    # the pictures of people, wherever they are served from (the address in web.photo_url_template)
    # location /api/static/hr/ { proxy_pass http://dash-server; }
}
```

Optional: `add_header Strict-Transport-Security "max-age=31536000" always;` in the `server` block makes browsers use HTTPS for this name only. maillens does not send it itself: it applies to the whole host name, other applications under the name included, and a browser keeps it for a year, so it is a decision for whoever runs the proxy.

What the proxy has to do:

- **Keep the prefix.** maillens routes by `web.base_path`; a proxy that strips it gets 404s.
- **Pass the original `Host`** (`$host`). The sign-in compares the host of the `Origin` header of the browser with it, and `web.allowed_hosts` is checked against it. With nginx's default `Host 127.0.0.1:8765` every sign-in is refused.
- **Send `X-Forwarded-For`** and list the proxy in `web.trusted_proxies`. Without that maillens sees the address of the proxy as the address of every browser. `X-Forwarded-Proto: https` only decides the `Secure` flag of the cookies (with several proxies in a row the first value of the header, the browser's, counts). A request that shows any sign of a proxy (`X-Forwarded-*`, `X-Real-IP`, `Forwarded`, `Via`) is never taken for a browser on the same computer (3.2).
- **With another proxy in front of this one,** maillens takes the nearest address in `X-Forwarded-For` that is not one of `web.trusted_proxies`: list the front proxy there too, or let nginx take the address of the browser from the front proxy (`set_real_ip_from`, `real_ip_header`) and pass just that one address (`proxy_set_header X-Forwarded-For $remote_addr;`). Otherwise the address of the front proxy counts as the address of every browser, and the Windows sign-in compares the wrong address.
- **End TLS.** A session cookie is sent in clear over plain HTTP.
- **Open the page below the host name that serves the pictures of people.** `web.photo_url_template` is an address on the host that the page is opened by (the default `/api/static/hr/{ee_code}.webp` is where the Dash application serves them). A page that is opened by the address of the program itself (`http://127.0.0.1:8766/`) asks that address for the pictures and gets 404, so no photo is shown: open it through the proxy, at the host name that also serves `/api/`.

### 2.3 Check it

1. `maillens check`: with `auth.enabled` it adds the rows `sign-in`, `accounts`, `Dash API`, `Windows SSO` and `Redis`. `accounts` fails when no active account has the address in `auth.owner_email` (nobody would be the administrator) and warns when several have it (all of them are administrators). `Dash API` asks a question that reads and changes nothing and reports a wrong `dash_api_key` or `dash_api_salt`. `Windows SSO` asks the service for the result of a token that was never issued. None of the rows prints an address or a password.
2. `maillens serve`: it prints the address and whether the sign-in is on. A problem with the sign-in (the account database or Redis cannot be reached, a setting is wrong) stops it at the start with `sign-in: ...`, so that a mistake is seen at once; when `serve` is started at log on by the Task Scheduler, let the task restart after a failure, for the case that the network is not there yet.
3. Open `https://mail.example.com/maillens/`: the login page appears.

## 3. Signing in

### 3.1 Account and password

The login page asks for an account (employee code, name or e-mail address) and a password. maillens sends them to the Dash application (function `verify_user`) and to nobody else; the Dash application answers the same way for an unknown account, a wrong password and a deactivated account, so the page cannot be used to find out which accounts exist. The profile of the account (`hc_user_processes`) gives the employee code and the name. The password is not logged, not kept and not put in the session. After that the table of accounts decides (section 4): an account that is not active there has no access.

### 3.2 Windows single sign-on

With `auth.sso_server` the login page also offers the Windows sign-in. maillens makes up a token, opens the sign-on page of the service for it in a window of its own, and asks for the result; the service tells the employee code of the Windows account and the address of the browser. Only a token that maillens itself issued is accepted, a result is used once, a flow lasts 5 minutes, and at most 5 flows per address wait at the same time.

With `auth.sso_require_same_ip` (the default) the address the service recorded for the browser must be the address maillens took for the browser when the sign-in started. They differ when a proxy hides the browser. The log then says `started_from` (the address maillens took) and `sso_address`:

- `started_from` is the address of the proxy: the proxy must send `X-Forwarded-For` and be listed in `web.trusted_proxies`;
- `started_from` is `127.0.0.1` or `::1`: the page was opened on the computer that runs maillens, or the proxy passes no address. When `sso_address` is another address of the same computer, that is accepted **only if the browser talks to maillens itself** (the page was opened as `localhost`, with no proxy in between; `::1` and `127.0.0.1` count as one address). A request that shows a proxy never gets that, because a proxy on this computer that does not pass the address of its client makes every client look like `127.0.0.1`, and somebody far away could then start a sign-in that the person at this computer completes. So open the page by the name that other computers use, and the browser has the same address for the proxy and for the sign-on service. The log then says `never taken for a local one`. When `sso_address` is the address of another computer, the proxy does not send `X-Forwarded-For`.

The employee code that the service reports must be the code of the account that the Dash application finds for it. The Dash application also finds people by name and by e-mail address, which is right for somebody who types one, but a Windows account that happens to be another person's name is not that person: a profile with another code is refused. When the service or the account database cannot be asked after the result was read, the flow ends and the person starts the sign-in again (the service forgets a result once it has been read).

### 3.3 Sessions

A sign-in creates a session: a random identifier (32 bytes) in the cookie `maillens_session` (`HttpOnly`, `SameSite=Lax`, `Secure` over HTTPS, `Path` is the base path) and, on the server, the employee code and the name of the person under that identifier, in Redis (`maillens:session:<identifier>`) or in memory. Nothing else is kept: not the password and not the e-mail address. The session lasts `auth.session_hours` after the last request. **Signing out** (the button next to the name in the header) deletes it, and a new sign-in ends the session that the browser still holds.

At every request the program asks the table of accounts again who the person is (3.4). So a person who is deactivated, or whose address changes, is treated differently from the next request on, after at most one minute (the accounts are remembered for 60 seconds), and a deactivated person's session is deleted.

### 3.4 Limits and protections

- Failed password sign-ins are limited to 5 per client address and 10 per account in 10 minutes; then the page says how long to wait. The limits are in Redis, or in memory without it. The Dash application finds an account by employee code, name or e-mail address (the part before the `@` of an address counts as the name), so one account is counted under up to three spellings: somebody who spreads guesses over them gets up to three times the limit of the account, but never more than 5 per client address.
- The sign-in routes (`POST /auth/login`, `/auth/logout`, `/auth/sso/start`, `/auth/sso/poll`) only accept a request with the header `X-Requested-With: maillens` that the script of the page sends, and refuse one that the browser marks as cross-site or whose `Origin` names another host (an `Origin` that is not an http(s) address with a host, such as `null`, counts as another host). The pages and the API only answer GET; any other method has to pass the same lock.
- The address to go to after the sign-in (`next`) must be an address below the base path, as it is written and as the browser reads it (`%2e%2e` is `..`); anything else becomes the start page.
- The language switch (`/lang`) does nothing when the browser marks the request as cross-site: a link or an image on another site cannot change the language of a person.
- The Host header is read strictly: a port that is not a number, brackets around a name, an `@` or a slash in the name give a Host that no allowed name and no loopback rule accepts.
- What maillens sends to the Dash application and to the sign-on service goes where `auth.dash_api_url` and `auth.sso_server` say, and **a redirect is not followed**: it would repeat the request, password included, at another address. The sign-in fails with a message that names the setting to correct.
- What the sign-on service sends is read as data and never run: an answer that is not plain data, or that expands into more than 10,000 values (a few kilobytes can describe a tree of any size), is refused.

## 4. Who sees what

### 4.1 The rule

At every request, `access.Resolver` looks the person up in the table of accounts by employee code (the newest row of the code decides) and makes a scope that every read of the database must apply:

| Person | Sees |
|---|---|
| nobody signed in | the login page only |
| the **administrator**: an active account whose e-mail address is `auth.owner_email` (case and spaces do not count) | all mail, the Bcc lists, the state of the index, and "Open in Outlook" (on the computer that runs MailLens, 6.2) |
| any other active account **with** an e-mail address | the mail in which that address is the sender or a To, Cc or Bcc recipient |
| an active account **without** an e-mail address | nothing (the page says why), and the database is not asked |
| an account that is not active, or not in the table | nothing: the session ends (`401`, code `no_access`) |
| the table cannot be read | nothing: `503`, code `unavailable`, not even for the administrator |

Only the administrator is decided by the address; for everybody else the address says which mail it is. The address in the table can only be changed by an administrator of the Dash application. A text in that column that is not an address (a placeholder such as `-` or `n/a`, two addresses in one field) counts as no address.

From 0.2.9 a page with a sign-in shows every mailbox of the register of its database ([mailboxes.md](mailboxes.md)), and the table above is applied to each mailbox: its owner is the account whose address is the `owner_email` of that mailbox, everybody else gets the second row in a **shared** mailbox and nothing in a **private** one, and a register that cannot be read refuses like the table of accounts. An administrator is a person who owns at least one mailbox; what only the administrator gets of a message (4.2) follows the mailbox of that message.

From 0.3.0 the owner of a mailbox of the register can share single messages of it with named people or with everybody who signs in ([mailboxes.md](mailboxes.md), section 5): in either mode such a message is seen by the people it is shared with as if they were part of it (an account without an address too, for a share with everybody), marked "Shared by …"; 4.2 applies to them as to anybody who is not the owner. The requests that share and take back (`POST <base>/api/shares`, `POST <base>/api/shares/remove`) come from the script of the page only and from the owner of the mailbox of every message only; the list of the shares (`GET <base>/api/shares`) and the people a mail can be shared with (`GET <base>/api/people?q=`, active accounts with an address) are for owners only.

From 0.3.1 the owner can also share a whole mailbox with named people (mailboxes.md, section 6): in either mode they see all of it, the mail that arrives later as well, and 4.2 applies to them as to anybody who is not the owner (they are no administrator of it and cannot share it on). The page `<base>/shares` lists what a person shares and what is shared with them; its changes (`POST <base>/api/mailbox/{number}/readers`, `.../readers/remove`, `POST <base>/api/shares/remove-all`) come from the script of the page and from the owner only, its lists (`GET <base>/api/shares/overview`, `GET <base>/api/shares/with-me`) are for every signed-in person, each seeing their own.

From 0.3.2 a page with `clients.enabled` also answers the clients of maillens below `<base>/api/client/` ([client.md](client.md)): a client signs in like a browser (the same `/auth/login` and Windows sign-in, with their limits) and trades the session for a token of its own, which every later request carries instead of a cookie. The reverse proxy must let requests of `clients.max_upload_mb` through (nginx: `client_max_body_size`).

### 4.2 What somebody who is not the administrator does not get

- **Not the Bcc list.** They see their own address in it when they were in it, and nobody else's. The `bcc` of a message they were not in is empty.
- **No "Open in Outlook"**, no entry id of Outlook.
- **No state of the index.** The status says only how many messages they can see; the database size, the mailbox, the totals, the attachment statistics, the sync and the errors are for the administrator. A message whose text could not be read says only that it is not available, not why.
- **Folders and counts of their own mail only.** `/api/folders` holds the folders that hold at least one message they can see, with their count of those messages. This shows them the **names of those folders** in the mailbox of the owner (and the `folder` filter can only be used with such names). The page does not use it any more: since 0.1.5 it has no folder filter and shows no folder.
- **Not the read state.** Only the administrator is told which messages are unread (`unread` in the results and in the message), and `unread=1` of anybody else is not looked at: the read state is the owner's, and nobody can learn from an answer which of their mail the owner has read.
- **The people of a message.** To and Cc of a message they can see are shown with names and addresses (they received them with the message, and so did the administrator). The Bcc list follows the rule above: an entry for themselves only.
- **Attachments follow the message.** The files of a message they cannot see do not exist for them (`404`). The link for Office (6.2) is only made for an attachment of a message the person may see, and it is checked again when Office uses it.
- **A message they may not see does not exist.** The answer is exactly the one for a message id that does not exist, so ids cannot be probed.

### 4.3 How a message is matched to a person

Matching is by **e-mail address**, never by display name. At the sync, the SMTP addresses of the sender and of every To, Cc and Bcc recipient are written in lower case to `messages.people`; a person is matched with `people && {their address}`. The Bcc addresses are also kept separately, to show a person their own address. A recipient that Outlook never resolved to an SMTP address has none and cannot be matched. Only a text that can be an address is stored and matched: exactly one `@` with something on both sides, valid UTF-8, and no space, control character, comma, semicolon, angle bracket, quote or backslash.

A **distribution list** is one recipient: its members are not expanded, so only mail addressed to the list itself matches the address of the list. People who are on a list do not see mail that was sent to it, unless they were on it by their own address too. This is a limit, not a feature.

### 4.4 Caching

The page remembers answers briefly: the status 30 seconds, the folder list 5 minutes and the count 30 seconds, **per person's scope**, so the answer for one person is never given to another. The messages and the search results are not cached. A share or a share taken back on a page starts the folder list and the counts of that page afresh; another page of the same register sees it in its search at once and in those figures when they run out.

## 5. The recipients of the mail

The sender alone decides at first who sees a message that was indexed by 0.1.3. The recipients of old mail are read from Outlook by a pass of the sync (before the attachments): newest first, a message is done when its people are saved, and the pass runs in time slices of `attachments.slice_minutes` in `serve` (the same limit as for the attachments), so new mail is still picked up in between and an interrupted run carries on where it stopped. New mail has its recipients read together with the text.

- **Until the pass has finished, people see less mail than they will.** `maillens status` shows how many messages still wait (`recipients: N message(s) ...`), and so does the status of the page for the administrator. The log has the lines `reading recipients` and `recipients progress` with a per-second rate and an estimate. How long it takes depends on Outlook (reading the recipients of a message needs several calls for each person); it was **not measured** on a real mailbox of this size. For orientation: 48,800 messages at 10 per second take about 80 minutes; at 2 per second about 7 hours.
- A message whose item cannot be opened stays without recipients (and is visible to its sender and the administrator only). 10 failures in a row end the pass for this run (Outlook is probably not answering); the rest is tried again in the next run.
- A message that is read again (it was changed) and whose recipients cannot be read this time keeps the recipients that are known, gains the sender it has now, and goes back into the pass, which then replaces the list with what Outlook says. Nobody is taken off a message by a read that failed.
- Messages that cannot be read for good do not hold the pass back. `serve` remembers for the life of the process which messages failed and leaves them out of the next 3 runs, so that the same few messages at the front of the queue (10 in a row end a run) do not keep the older mail waiting for ever. The log says `messages whose recipients could not be read in an earlier run wait for their turn`, and the line `sync finished` has `recipients_waiting`. A restart tries them again; a single `maillens sync` has no such memory.
- `maillens check` reads the recipients of a few messages and says how many of those recipients have an SMTP address and how long that took (the `recipients` row): multiply that by the number of messages for an estimate of the pass.
- Reading the recipients costs several COM calls for each person, and it is part of reading a message from now on, so the first sync of an empty index takes longer than it did with 0.1.3 (not measured).
- `maillens sync -limit N` also limits this pass to the recipients of N messages in the whole run, like the messages and the attachments.

## 6. The page

- **Search and filters** are in a column on the left, below the search box: **From**, **Since**, **Until**, **Sort**, **Has attachments**, and two buttons: **Clear all** (the search words and every filter go, and the newest mail is shown again from the first page) and, for the administrator only, **Unread** (only the mail that is not read yet in Outlook; the button stays pressed while it is on). There is no choice of folder, and no Outlook folder is shown in the list or in a message. The results are in the column beside it, `web.page_size` (50) to a page.
- **Pages.** The line above the results says how many messages the search found (`GET /api/search` answers with `total`, that number, and `pages`, how many pages of `web.page_size` they fill, 0 when there are none, next to `page`, `has_more` and `truncated`). Above and below the list are the page buttons **First**, **Previous**, **Next** and **Last**, and between them "Page [number] of N": type a page number and press Enter (or **Go**) to jump to it. A number above the last page goes to the last page and one below 1 to the first; nothing is asked for when the box is empty or holds the page that is open. Both pagers are hidden while there is one page or none, and the buttons that cannot be used are disabled. An address with a page past the end (an old link, or mail that was removed since) has no results; the page then shows the last page there is. A search by relevance ranks the newest `search.max_candidates` matches only, so its number is what was ranked and ends with a plus sign (`5,000+`), and its pages are those of the ranking; sorted by newest first it has every match. The number is counted in the scope of the person like everything else (section 4): it never includes mail that they may not see. The page number of the address is limited to 20,000 (`maxPage`, so that the last page of any index of this program can be reached).
- **A person** is shown everywhere in the same way: the photo (the initials when there is none) on the left, the name at the top right and the address below it. That is the sender of every result and everybody in a message (From, To, Cc, Bcc); a long list of recipients shows the first six and a button for the rest. The photo is found by the employee code of the person whose newest account record has that address (`accounts.Directory.EEsByEmail`, remembered for 10 minutes), and its address is `web.photo_url_template`; without a photo address, without the account database or for an address nobody has, the initials are shown.
- **A message** opens in a panel on the right, between the header and the footer (it never covers them), as it looked in Outlook (6.1). A message whose index holds no layout is shown as text. On a window that is at least 1,600 pixels wide the search and the list move to the left to make room for it while it is open (the panel is 820 pixels wide; the page is centred in what is left, and narrows when there is not enough) and move back when it closes; on a narrower window the panel covers the right side of the page.
- **What you are in a message** (the signed-in person, the owner too): a round mark on the left of each result, and above the details of an opened message: a blue arrow out when you sent it, a green arrow in when it was sent to you (you are in To), **Cc** (teal) when you are in Cc, **Bcc** (purple) when you are in Bcc. A message that does not name you has none. It is decided by the address of your account (`/api/search` returns `role`: `sender`, `to`, `cc`, `bcc` or `named`, which is drawn like `to`: the message is about you and its lists do not say how yet), first the sender, then To, Cc, Bcc. It tells nothing about who else was in the mail, and nothing about what you may see. Without a sign-in nobody's address is known, so there are no marks.
- **Unread** (the administrator only): an unread result has a mark on its left, a bold subject and the word Unread by its date.
- **Header:** the logo with the name (a link to the start page); on the right a button for the theme (light or dark; until it has been used the page follows the system), the language switch (EN, 中文), the user guide (`/help`, opens in a new tab), the guide of the page (a short tour that starts by itself on the first visit of a page), and the person: the picture (from `web.photo_url_template`, the initials when there is none), the name (the employee code is in the tooltip) and the **sign-out** button. There is no link to other applications.
- **Footer:** at the bottom of every page. On the search page it starts with a line about the index: for the administrator the number of indexed messages and what the sync is doing (a button that opens the status dialog), for anybody else the number of messages they can see. Then the copyright with the years and the version, and buttons for full screen and for the top and the bottom of the page.
- **Language:** the cookie `maillens_lang` (`en` or `zh`) or, without it, the `Accept-Language` of the browser; English when neither is known. Every text of the page, the errors and the guide are in both languages.
- **Theme:** `localStorage` key `maillens.theme`; without a choice the page follows the system. The logo is two images, one for each theme.
- **For the administrator:** the status dialog (the index, the sync, the attachments, the recipients and the layouts that are still to read), the Unread button and mark, and "Open in Outlook" in a message (6.2).

### 6.1 The message as it looked in Outlook

`GET /api/message/{id}/html` answers with a document for the frame of the search page; `/api/message/{id}` says where it is (`html_url`) when the index holds the layout of the message. The document is the HTML of the mail as Outlook gave it, rewritten by `internal/mailhtml`, with its pictures inside it:

- **The wall.** The document has its own policy (`Content-Security-Policy: default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`, `X-Frame-Options: SAMEORIGIN`, `no-store`, `nosniff`, `no-referrer`) and is shown in `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">`. Both forbid a script, a request and a form, and the sandbox gives the document an opaque origin of its own, so it cannot reach this page, its cookies or its API, whatever the mail contains. Links open in a new tab (`target="_blank"`, `rel="noopener noreferrer"`). Every other answer of the program is still sent with `frame-ancestors 'none'` and `X-Frame-Options: DENY`. The server-side hygiene of `internal/mailhtml` is a second layer, not the first: it drops scripts, frames, forms, event attributes, `javascript:` and other unsafe addresses, styles that load and `@import`, never accepts SVG as a picture and escapes what could be joined into a tag (design.md, section 12).
- **The pictures.** The pictures that are part of the mail (`cid:` references) are read from the attachment folder and put into the document as `data:` addresses (a picture is accepted by its content: PNG, JPEG, GIF, WebP, BMP; at most 8 MB each and 24 MB for a document). They are `data:` addresses because the sandbox gives the frame an origin that sends no cookie, so a request of the frame for a picture of this site would be refused. A picture that is not there counts as missing. Pictures that the mail would load from other websites are **not** loaded and are counted.
- **The colours.** A mail is written for a white page. `GET /api/message/{id}/html?theme=dark` writes the document for the dark theme of the page; any other value, or none, is the white page. The page asks for the theme it is in (`data-theme`) and loads the document again when the person switches the theme. The colours that the mail sets (in `<style>`, in `style` attributes, in `bgcolor`, `text`, `link`, `bordercolor` and `<font color>`) are changed one by one, by what they are used for, in OKLab (`internal/mailhtml/dark.go`): a background lighter than about `#636363` is folded down below it (white becomes `#222222`), a darker one stays exactly as it is; text darker than about `#929292` is lifted (black becomes `#e4e4e4`), lighter text stays, and a contrast of at least 4.7 against the page is kept; a border lands between about `#323232` and `#757575` whatever it was; the hue is kept and a colour that cannot be shown at its new lightness loses chroma, never hue. Names, `#rgb`, `rgb()`, `hsl()`, the system colours that Word writes (`windowtext`) and the colours inside gradients are all read; what is inside `url()`, strings and comments is not. Pictures are not changed: a black logo on a transparent ground stays black on the dark page, which is what the button **Original colours** is for. The button is shown for a mail that has a layout, on a dark page; it asks for the white document and **Dark colours** asks for the dark one again. It applies to the mail that is open, and a new mail starts with the theme. The document of an error and the box of the notice follow the theme as well.
- **The notice.** A box above the mail says when pictures from other websites were not loaded and how many pictures of the mail are not available, in the language of the page.
- **Access.** The same rules as the message: a message outside the scope of the person (or that does not exist) is `404`, the database is not asked for a person without an address, and the answer is not cached. An error is a small document with the same policy, shown inside the frame.
- **Not available when** the layout was not read yet (a message indexed before 0.1.5 until the pass has reached it: the status of the administrator says how many wait), the mail is plain text, its HTML is longer than `sync.body_max_chars`, or `attachments.dir` is not set. The page then shows the text.

### 6.2 Opening in Outlook and in Office

- **Open in Outlook** (`POST /api/message/{id}/open`). It opens the message in a window of the Outlook that runs on the computer of the program, by `Application.Session.GetItemFromID(entry id, store id)` and `Display` (`internal/source/outlook`, `Show`). The address `outlook:<entry id>` of 0.1.5 needed a protocol that Outlook does not register by itself, and the computer of this project did not have it, so the button did nothing. The button is shown, and the call is answered, only for **the owner of the mailbox** (it is the owner's Outlook) **on the computer that runs the program**: the address of the browser, as `web.trusted_proxies` finds it behind nginx, has to be a loopback address or one of the addresses of that computer. Without that a window would open where nobody looks, or in front of somebody else. The request must come from the script of the page (the header `X-Requested-With` and no other site as its origin): with a sign-in the guard checks that, without one the handler does. The program connects to the running Outlook for the click and lets go again; it never starts Outlook for it. Answers in words: Outlook is not running; the message is not in Outlook any more (moved or deleted); its data file is not open in Outlook (a `.pst` that was taken out of the profile); Outlook did not answer in time; or what Outlook said. The window may open behind the browser: Windows does not let a program bring another program's window to the front, and the program only asks Outlook to. Opening a message is what a double click is, so Outlook may mark an unread message as read (not tried: the live test used a message that was read already); the index follows with the next scan of the folder.
- **Excel, Word and PowerPoint** (`POST /api/message/{id}/attachment/{pos}/office`, then `GET /office/{token}/{name}`). The Dash application opens such a file by handing Office an address through the scheme of the program (`ms-excel:ofe|u|http://host/file.xlsx`), and Office fetches the file by itself. Office has no cookie of the browser, so the download of the page, which needs a session, cannot be that address. The page asks for a link when the person clicks: the server checks that the person may see the message, that the file is on this machine and that its type is one of `web.office_open`, and answers with `launch` (`ms-excel:ofv|u|`), `path` (`<base>/office/<token>/<file name>`) and `program`; the script puts the address of the page in front of the path and clicks an address with that scheme, which makes the browser ask whether to open the program. The token is 32 random bytes (base64url), kept in the memory of the program for **ten minutes** (a restart ends all of them; at most 5,000 at a time), for **one attachment** and the person who asked (their employee code). `GET /office/{token}/{name}` has no session: the token is the permission, and it is checked again, as the person is now (an account that was switched off, or a message that is not theirs any more, ends the link; the log says so). The last part of the address is the file name, because Office finds the type of a file by it; the server ignores it. The answer is the file with a type of its own list (the Office types; `application/octet-stream` for the rest, never a type that a browser shows), no `Content-Disposition` (as with the Dash application), `nosniff`, `no-store` and a policy (`default-src 'none'; sandbox`) that shows nothing in a browser that is sent there; `HEAD` and ranges work. The mode is `ofv` (view) unless `web.office_open.mode` says `ofe`. The link goes through the reverse proxy like everything else below `web.base_path` (the `location /maillens/` of 2.2 needs no change). Whether Office opens the file in Protected View depends on the security zones of the computer and is not decided here. The same types that the Dash application opens are the default, including those that can hold macros (`xlsm`, `docm`, `pptm`, `xls`, `doc`, `ppt`): remove them from the lists if mail from outside should not open that way.
- **PDF** (`GET /attachment/{id}/{pos}?inline=1`). The page opens it in a tab of the browser. The server sends it as `application/pdf`, `inline`, only when the name ends in `.pdf` **and** the file starts with `%PDF-` within its first kilobyte; anything else asked for `inline` is the download of always (`application/octet-stream`, `attachment`). The rules of access are those of the download, so it needs the session.
- **What a click does.** Excel, Word and PowerPoint: the link above. PDF: the tab. Everything else: the download of always. A file that can be opened also has a small arrow next to its name that downloads it. A file that is not in the attachment folder of this machine has no link at all.
- **Not done.** Nothing is run on the server, no file is converted, and nothing that Office saves comes back (the server only answers `GET` and `HEAD`: there is nothing for Office to save to).

## 7. Logs

A line about a request says what was asked for (`what=search`, `message`, `attachment`, `status`, ...), the employee code of the person (`ee`) and, for a message, its id. Never what was searched for, never an address, a subject, a name or an attachment name. A failed sign-in is logged with a short hash of the account that was typed (a password may be typed into that field), the address of the client and the reason. The line of a Windows sign-in has the employee code of the person who signed in and the address of the client, never the name of the Windows account (it can be a person's name or address); what the service sent as an employee code is only written as a short hash (`acct`) unless it is the code of an account.

## 8. Troubleshooting

| Symptom | Cause and remedy |
|---|---|
| every sign-in is refused (`403`) | The proxy does not pass the original `Host`, or the page is opened by another name than the `Origin` says (2.2). |
| the page answers `403` for every request | `web.allowed_hosts` does not list the name in the address bar, or (without `auth.enabled`) the name is not a loopback name. |
| `404` for every address | The proxy strips the prefix, or the page is opened below another path than `web.base_path`. |
| the sign-in is refused with the address hint in the log | 3.2. |
| the login page says the account is not active | The newest row of the account in the table is not activated. |
| everybody except the owner sees nothing | The recipients pass has not run yet (section 5), or `auth.owner_email` is not the address in the table, so even the owner is a person. |
| the owner is a person | The address in `auth.owner_email` is not the address of an active account (`maillens check`). |
| a person misses a mail | 4.3 and section 5: no SMTP address for that recipient, a distribution list, or the pass has not reached it. |
| the Windows sign-in is refused (`address_mismatch`, `never taken for a local one`) when the page is opened on the computer that runs maillens, through nginx | A request that shows a proxy is never taken for a browser on the same computer (3.2). Open the page by the name that other computers use. |
| `answered with a redirect` in the log | Set `auth.dash_api_url` (or `auth.sso_server`) to the address the redirect points to: a redirect is never followed. |
| no photos of people, only initials | The page is opened by the address of the program itself and not through the proxy (2.2), `web.photo_url_template` is empty, the account database is not configured, or the person has no photo (the Dash application answers a placeholder of 480 x 320 pixels for them, which the page takes for none). |
| a message is shown as text and not as it looked in Outlook | Its layout is not read yet (the status of the administrator says how many wait), it is a plain text mail, its HTML is longer than `sync.body_max_chars`, or `attachments.dir` is not set (2.1, design.md section 6). |
| the pictures of a mail are missing | The notice above the mail says which kind: pictures from other websites are never loaded; pictures that are part of the mail are missing when they were not saved (type on `attachments.skip_types`, too large, the file is not in the attachment folder of this machine). |
| the Unread button is not there | It is for the administrator only (4.2). |
| "Open in Outlook" is not there, or says it cannot | 6.2: it is for the owner, on the computer that runs the program (the address that the proxy passes in `X-Forwarded-For` must be one of that computer), while Outlook is running at the privilege level of the program; a message of a `.pst` that is not open in Outlook, or that was deleted, cannot be opened. When the button is missing for the owner, the log says once for each address: `Open in Outlook is not offered ... client=<address>`; that address is what the program took for the browser. |
| a click on an Excel, Word or PowerPoint attachment does nothing, or Office says the file is not found | The browser asked whether to open the program and was answered no, Office is not installed, the link ended (ten minutes: click again), or Office cannot reach the page at the host name of the browser below `<base>/office/` (the proxy must pass it without a sign-in; the log of the proxy shows the request). The arrow next to the name downloads the file. |
| a mail in the dark theme is hard to read | The button above it, **Original colours**, shows it as it was written (6.1). A picture of black strokes on a transparent ground, or a picture used as a background, is not changed. |
| `503` and "the user accounts cannot be reached" | The table of accounts cannot be read; nobody is let in until it can. |
| everybody is signed out after a restart | `auth.redis.host` is empty: the sessions are in memory. |

## 9. Verified and not verified

Verified by tests (no real Outlook, Dash application, Redis or reverse proxy is involved in them): the access matrix of section 4 for every kind of request, with a fake table of accounts (`internal/web`); the same rules in SQL against a real PostgreSQL: every kind of search, a message and its attachments outside the scope, the folders and counts, the ranking, the recipients pass and the upgrade of a schema made by 0.1.3 (`internal/store/pg`); the newest-row rule of the account table against a real PostgreSQL (`internal/accounts`); the sessions in a Redis stand-in (`miniredis`) and in memory; the Dash API and the sign-on service against stand-ins that check the signatures, with answers that Python made; the pages (no inline script or style, no address outside the base path, every text in both languages, the guide); and the recipients pass of the engine with a fake source. The pages were also looked at in Edge (driven by Playwright, against a stand-in server with invented mail and a made-up sign-in): login, search, a message, the status dialog, the tour, the user guide, a phone-sized window, light and dark, English and Chinese, with no script error and no blocked request; that is how the "Open in Outlook" button that stayed visible for other people was found and fixed. The real `maillens.exe` was also started with the sign-in on, against a scratch PostgreSQL and a stand-in of the Dash application (invented accounts and mail), and driven over HTTP: the sign-in and the sign-out, the owner, a person, a person without an address, a deactivated account, the limit of failed sign-ins, the flags of the cookie behind a proxy header, the page without a sign-in with a foreign Host name, and the log, which holds no address and no subject. A review of the authorization and of the sign-in by another agent (agy) was checked finding by finding against the code; what was real was fixed, each with a test of the new behaviour (for six of the more important ones the fix was taken out again and the test failed).

**Verified for 0.1.5** (2026-12-03; the counts of tests are in the README): the new endpoint `/api/message/{id}/html` in the access matrix of section 4 (every kind of person and request, a message outside the scope, a person without an address, an account table that cannot be read), its headers and the policy of the document (`internal/web`); the renderer against hostile and odd HTML, with the rules of its own check (`problemsIn`) and by fuzzing (`internal/mailhtml`); the unread filter, the layout and the pictures in SQL against a real PostgreSQL, including the upgrade of a schema of version 3 (`internal/store/pg`); the pages in Edge against a stand-in server with invented mail and photos: the sandboxed frame (it loads with the session cookie, scripts do not run, no request goes to another host), the column on the left, Clear all, the Unread button for the owner only, the panel between the header and the footer, people with photos and with initials, long lists of recipients, English and Chinese, light and dark, narrow width; and, **read only against a real Outlook** (the cached mailbox, 2,222 messages, into a scratch schema): the layout and pictures pass, and all 1,774 real HTML documents of it rendered without breaking a rule of that check and opened in Edge on their own without a failure, a console message or a picture that did not draw (counts in the README).

**Verified for 0.1.6** (2026-12-03; the counts of tests and the rest of the list are in the README): the new calls in the web tests, with their access rules and what is taken out in turn (a test fails each time): "Open in Outlook" for every kind of person and request, the address of the browser behind a proxy that passes the address of its clients, the answers for every kind of failure of Outlook, the page without a sign-in (`internal/web`, `internal/auth`); the links for Office (who may make one, one attachment, ten minutes, the account that is checked again, a wrong address, only types that a browser never shows, `HEAD` and ranges, the page without a sign-in) and the PDF that the browser shows only when the file is one; the dark version of a mail with its sweeps of colours, its table of colour writings, the hostile inputs on the dark document and fuzzing (`internal/mailhtml`); **a real Outlook** (a window opened for a mail that was read already, found again in the list of windows of Outlook by the entry id that the item reports, and closed again); and the page in Edge against a stand-in server with invented mail (46 checks: the buttons, the frame that follows the theme, the address scheme with the whole address, Office's request with no cookie, the PDF in the viewer of the browser, the downloads, both languages).

**Verified for 0.1.8** (2026-12-03; the counts of tests and the rest of the list are in the README): the role of a hit in SQL against a real PostgreSQL, each rule taken out in turn so that a test failed (the sender before To before Cc before Bcc before named, the case of the addresses, the Bcc list from the JSON and from its own column, no role for a person without an address, the same in all three shapes of the search); the address that the page asks with (`meOf`: the normal form, nothing for an account without an address, nothing without a sign-in) and the role in the answer (`internal/web`); the three parts that make room for the viewer; and the page in Edge against a stand-in server with invented mail, at 3840, 2560, 1920 and 1366 pixels, light and dark, English and Chinese: the list moves to the left by 410 pixels at 2560 and ends before the panel, narrows at 1920, is covered as before at 1366, and moves back when the panel closes; the marks are readable in both themes; the user guide shows them.

**Verified for 0.2.0** (2026-12-03; the counts of tests and the rest of the list are in the README): the number of results and of pages in SQL against a real PostgreSQL, in the scope of the owner, of people and of nobody, with every filter, every shape of the search and every kind of page (first, middle, last, past the end), the figures of the response and the limit of the page number, each rule taken out in turn so that a test failed; the page in Edge with invented mail (the jump by typing a number, the buttons, a page past the end, one page, a ranking that was cut, both languages and themes, narrow windows).

**Not verified:** reading the recipient addresses of a real Exchange mailbox (the pure parts are unit tested; the COM part has the opt-in test `TestOutlookRecipients` and the `recipients` row of `maillens check`), distribution lists, how long the pass takes on a large mailbox, the real Dash application, sign-on service and Redis, a real reverse proxy, and the pages in browsers other than Edge, and with a real picture server (the stand-in had none: the initials were shown). For 0.1.5: an unread mail in a real Outlook (the mailbox used had none; the read flag has been read from real rows but never seen clear), the layout pass over a large `.pst`, the real nginx and the real photo files of the Dash application (the tests used stand-ins; `nginx -t` checked the syntax of the edited configuration on a scratch prefix only), and the page in browsers other than Edge. For 0.1.6: a file opened by **real Office** through the address schemes (the server side is tested, no Office window was opened: whether Office takes the address, whether `ofv` gives a read only copy and whether it opens in Protected View depends on the Office and the security zones of the computer), the dark version of **real mail** (only invented mail was looked at), and the PDF viewer in browsers other than Edge.

---

# 中文

# 网页、登录以及谁能看什么

**更新日期：** 2026-12-03（maillens 版本 0.1.8）。本文描述 `internal/web`、`internal/auth`、`internal/access`、`internal/accounts`、`internal/dashapi`、`internal/mailhtml`，以及 `internal/engine`、`internal/source/outlook` 和 `internal/store/pg` 中与收件人有关的部分。程序的其余部分见 [design.md](design.md)。

## 1. 运行页面的两种方式

| | 没有 `auth.enabled`（默认） | 有 `auth.enabled` |
|---|---|---|
| 监听 | 只监听回环地址（否则 `web.listen` 会被拒绝） | 任意地址：`web.listen` |
| 应答 | 只应答发往回环主机名的请求 | 所有主机名，或 `web.allowed_hosts` 里的 |
| 登录 | 没有：坐在这台电脑前的人就是邮箱的主人 | 每个页面和每次调用都需要登录；开放的只有登录页、它需要的文件（`/static/`）和语言切换 |
| 显示 | 全部邮件 | 按第 4 节的规则 |
| 会话 | 没有 | 在 Redis（`auth.redis`）或程序的内存里 |

两种方式下页面都只读。它不设置 CORS 头，每个应答都带有 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY` 和 Content-Security-Policy（`default-src 'self'`，没有内联脚本和样式）。

## 2. 在反向代理后面安装

TLS 由 maillens 前面的反向代理（nginx）终结；maillens 自己说的是明文 HTTP，代理在同一台机器上时应让它监听 `127.0.0.1`。

### 2.1 设置

所有设置都在 `config\maillens.json` 里（绝不放进数据库）。示例文件 `config\maillens.example.json` 里有每一个键，为空或是默认值。下面是填好的示例（用占位符）：

```json
{
  "web": {
    "listen": "127.0.0.1:8765",
    "base_path": "/maillens",
    "trusted_proxies": ["127.0.0.1", "::1"],
    "allowed_hosts": ["mail.example.com"],
    "photo_url_template": "/api/static/hr/{ee_code}.webp"
  },
  "auth": {
    "enabled": true,
    "owner_email": "jane.doe@example.com",
    "session_hours": 24,
    "password_login": true,
    "dash_api_url": "http://dash-server/api",
    "dash_api_key": "<MailLens 在 Dash 应用 API 中的程序密钥>",
    "sso_server": "sso-server",
    "sso_key": "<MailLens 在登录服务中的 key>",
    "sso_require_same_ip": true,
    "users": { "host": "db-server", "port": 5432, "database": "Auth", "user": "<能读这张表的用户>", "password": "<它的口令>", "sslmode": "disable", "schema": "", "table": "T_USER_ALL" },
    "redis": { "host": "redis-server", "port": 6379, "db": 0, "password": "" }
  }
}
```

| 键 | 含义与规则 |
|---|---|
| `web.listen` | `host:port`。没有 `auth.enabled` 时必须是回环地址。 |
| `web.base_path` | 代理把页面放在某个路径之下时的前缀，例如 `/maillens`：斜杠之间只能是字母、数字和 `- . _ ~`，末尾不带斜杠。为空表示放在根下。一切都在它之下：页面、`/static/`、`/api/`、`/attachment/`、`/office/`、`/auth/` 和 Cookie。它之外的地址是 404，`/maillens` 会被重定向到 `/maillens/`。**代理要保留这个前缀**（2.2）。 |
| `web.trusted_proxies` | 其 `X-Forwarded-For` 会被相信的代理的地址或网段（`10.0.0.0/8`）。浏览器的地址是这个头里最近的、不属于可信代理的地址，并且只对来自可信代理的连接才这样取。没有匹配时用连接的地址。默认：`127.0.0.1` 和 `::1`。 |
| `web.allowed_hosts` | 有 `auth.enabled` 时页面应答的主机名（大小写和端口不计）；为空则应答任意主机名。没有 `auth.enabled` 时只应答回环名称，不管这里写什么。 |
| `web.photo_url_template` | 人的头像在哪里，`{ee_code}` 会被替换成工号。它是**同一主机**上的地址，**不会**加上 `web.base_path` 前缀：代理要把它转发到头像所在的地方（Dash 应用提供头像的地方）。为空则只显示首字母。 |
| `web.office_open.*` | 在读邮件的人自己的程序里打开 Excel、Word、PowerPoint 附件（6.2）。`enabled`（默认 `true`；需要 `attachments.dir`）、`mode`（`ofv`，默认：Office 打开只读副本；`ofe`：用于编辑，仍然是副本，不会存回去），以及文件类型的列表 `excel`、`word`、`powerpoint`（扩展名，小写，不带点；默认是 Dash 应用的列表：`xlsx xls csv xlsm xlsb xltx xltm xlt xlam xla xlw xlr xlk`、`doc docx docm dot dotm dotx odt rtf wps xml xps`、`ppt pptx ppsx pptm potx potm ppsm pps ppam ppa`）。一个类型只能在一个列表里。不在任何列表里的类型是下载，PDF 不管这里怎么设置都由浏览器显示。 |
| `auth.enabled` | 打开登录。 |
| `auth.owner_email` | 邮箱主人的邮箱地址。账号表中地址等于它的已启用账号是管理员（第 4 节）。 |
| `auth.session_hours` | 一个会话在没有请求的情况下保持有效多久，1 到 168。每个请求都会让计时重新开始。 |
| `auth.password_login` | 登录页要求输入账号和口令。关闭它时必须设置 `auth.sso_server`。 |
| `auth.dash_api_url` | Dash 应用的 API（含 `/api`）。用来检查口令，以及找出 Windows 登录对应的人。 |
| `auth.dash_api_key` | 自 0.3.6 起：MailLens 在该 API（0.5.0 或更高版本）中的程序密钥，`Authorization: Bearer <密钥>`。由管理员在 API 的密钥页面（`/api/docs/keys`）生成，属于被授予接口 `user` 的权限组（`User-mgmt`）。此时 API 的 web log 会写明调用方是 MailLens，也可以只停用 MailLens 的密钥。`maillens check` 会说明 API 是否接受它。 |
| `auth.dash_api_salt` | Dash 应用的 `api.salt_3`，`auth.dash_api_key` 为空时用它签名。所有程序共用它。两者必须有一个。 |
| `auth.sso_server` | Windows 单点登录服务的主机（`host`、`host:port` 或 `http(s)://host[:port]`）。为空：没有 Windows 登录。 |
| `auth.sso_key` | 自 0.2.7 起：MailLens 在该服务（0.1.3 或更高版本）中的 key，在那里用 `scripts/new_key.py maillens` 生成。此时 MailLens 自己询问 `POST /sso/api/result`，该服务的日志会写明调用方是它，并且可以在那里只停用 MailLens 的 key。`maillens check` 会说明该服务是否接受这个 key。设置了 `auth.sso_server` 时必须有它：经由 Dash 应用的方式（`auth.sso_salt`）在 0.3.6 中取消。 |
| `auth.sso_require_same_ip` | Windows 登录只对发起它的那个地址有效（3.2）。 |
| `auth.users.*` | Dash 应用的账号所在的 PostgreSQL 数据库和表（`T_USER_ALL`）。请使用只能读这张表的用户。`schema` 为空时使用连接的 search path。 |
| `auth.redis.*` | 会话保存在哪里。没有 `host` 时保存在程序的内存里：重启会让所有人退出登录，而且只有一个程序能提供这个页面。 |

### 2.2 nginx

```nginx
server {
    listen 443 ssl;
    server_name mail.example.com;
    # ssl_certificate 和 ssl_certificate_key 照常设置

    location /maillens/ {
        # 地址后面不带路径：nginx 原样传递 URI，所以前缀会保留。
        proxy_pass         http://127.0.0.1:8765;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }

    # 人的头像，从它们实际所在的地方提供（web.photo_url_template 里的地址）
    # location /api/static/hr/ { proxy_pass http://dash-server; }
}
```

可选：在 `server` 块里加上 `add_header Strict-Transport-Security "max-age=31536000" always;`，浏览器就只对这个名字使用 HTTPS。maillens 自己不发送它：它作用于整个主机名，同一名字下的其他应用也包括在内，浏览器会记一年，所以这应由运行代理的人来决定。

代理必须做到：

- **保留前缀。** maillens 按 `web.base_path` 路由；把前缀去掉的代理会得到 404。
- **传递原始的 `Host`**（`$host`）。登录时会拿浏览器 `Origin` 头里的主机与它比较，`web.allowed_hosts` 也是对着它检查的。nginx 默认的 `Host 127.0.0.1:8765` 会让每一次登录都被拒绝。
- **发送 `X-Forwarded-For`**，并把代理列入 `web.trusted_proxies`。否则 maillens 会把代理的地址当成每个浏览器的地址。`X-Forwarded-Proto: https` 只决定 Cookie 的 `Secure` 标志（有多个代理串联时，取这个头里的第一个值，也就是浏览器的那个）。带有任何代理痕迹（`X-Forwarded-*`、`X-Real-IP`、`Forwarded`、`Via`）的请求，绝不会被当成同一台电脑上的浏览器（3.2）。
- **前面还有另一个代理时**，maillens 取 `X-Forwarded-For` 里最近的、不属于 `web.trusted_proxies` 的地址：要么把前面的代理也列进去，要么让 nginx 从前面的代理取得浏览器的地址（`set_real_ip_from`、`real_ip_header`），并只传这一个地址（`proxy_set_header X-Forwarded-For $remote_addr;`）。否则前面代理的地址会被当成每个浏览器的地址，Windows 登录就会比较错误的地址。
- **终结 TLS。** 通过明文 HTTP 发送的会话 Cookie 是明文的。
- **在提供人员头像的那个主机名之下打开页面。** `web.photo_url_template` 是打开页面所用主机上的地址（默认的 `/api/static/hr/{ee_code}.webp` 就是 Dash 应用提供头像的地方）。直接用程序自己的地址（`http://127.0.0.1:8766/`）打开页面时，页面会向这个地址要头像并得到 404，所以一张头像也显示不出来：请通过代理、用同时提供 `/api/` 的主机名打开。

### 2.3 检查

1. `maillens check`：有 `auth.enabled` 时会多出 `sign-in`、`accounts`、`Dash API`、`Windows SSO` 和 `Redis` 几行。没有任何已启用账号的地址等于 `auth.owner_email` 时 `accounts` 失败（这样就没有人是管理员），有多个账号时给出警告（它们都是管理员）。`Dash API` 问的是一个只读、不改变任何东西的问题，并会指出 `dash_api_key` 或 `dash_api_salt` 错误。`Windows SSO` 向服务询问一个从未签发过的令牌的结果。这些行都不会打印地址或口令。
2. `maillens serve`：它会打印地址以及登录是否打开。登录有问题时（账号库或 Redis 连不上、某个设置有误），它在启动时就以 `sign-in: ...` 停下，这样错误马上就能看到；如果 `serve` 是由任务计划程序在登录时启动的，请让任务在失败后重新启动，以防网络还没有就绪。
3. 打开 `https://mail.example.com/maillens/`：出现登录页。

## 3. 登录

### 3.1 账号和口令

登录页要求输入账号（工号、姓名或邮箱地址）和口令。maillens 把它们发给 Dash 应用（函数 `verify_user`），不发给别处；对于不存在的账号、错误的口令和已停用的账号，Dash 应用的回答都一样，所以不能用这个页面去探测有哪些账号。账号的资料（`hc_user_processes`）给出工号和姓名。口令不写日志、不保存、也不放进会话。之后由账号表来决定（第 4 节）：在那里没有启用的账号没有访问权限。

### 3.2 Windows 单点登录

设置了 `auth.sso_server` 时，登录页还会提供 Windows 登录。maillens 编出一个令牌，在单独的窗口里为它打开服务的登录页，然后询问结果；服务会告知 Windows 账号的工号和浏览器的地址。只有 maillens 自己签发的令牌才会被接受，一个结果只能用一次，一次登录流程最长 5 分钟，同一个地址同时最多有 5 个流程在等待。

使用 `auth.sso_require_same_ip`（默认）时，服务为浏览器记录的地址，必须与登录开始时 maillens 认定的浏览器地址相同。当代理把浏览器隐藏起来时，两者会不同。这时日志里会写出 `started_from`（maillens 认定的地址）和 `sso_address`：

- `started_from` 是代理的地址：代理必须发送 `X-Forwarded-For`，并列入 `web.trusted_proxies`；
- `started_from` 是 `127.0.0.1` 或 `::1`：页面是在运行 maillens 的电脑上打开的，或者代理没有传递地址。当 `sso_address` 是同一台电脑的另一个地址时，**只有浏览器直接与 maillens 通信**才会被接受（页面是以 `localhost` 打开的，中间没有代理；`::1` 和 `127.0.0.1` 算同一个地址）。带有代理痕迹的请求绝不会得到这个宽容，因为这台电脑上的代理如果不传递它的客户端的地址，就会让每个客户端都像是 `127.0.0.1`，远方的某个人就可以发起一次登录，由坐在这台电脑前的人来完成它。所以请用其他电脑使用的名字来打开页面，这样浏览器对代理和对单点登录服务就有同一个地址。这时日志里会写 `never taken for a local one`。当 `sso_address` 是另一台电脑的地址时，说明代理没有发送 `X-Forwarded-For`。

服务报告的工号，必须是 Dash 应用为它找到的那个账号的工号。Dash 应用也能按姓名和邮箱地址找人，这对手工输入的人是对的，但一个碰巧与别人的姓名相同的 Windows 账号并不是那个人：工号不同的资料会被拒绝。结果读出之后，如果服务或账号库问不到，这次流程就结束，由这个人重新登录（服务在结果被读过一次之后就忘掉它）。

### 3.3 会话

登录会创建一个会话：随机标识（32 字节）放在 Cookie `maillens_session` 里（`HttpOnly`、`SameSite=Lax`、HTTPS 下带 `Secure`、`Path` 是 base path），服务器上则在 Redis（`maillens:session:<标识>`）或内存里，以该标识保存这个人的工号和姓名。别的什么也不保存：不保存口令，也不保存邮箱地址。会话在最后一次请求之后持续 `auth.session_hours`。**退出登录**（页头里名字旁边的按钮）会删除它，而再次登录会结束浏览器仍然持有的那个会话。

每个请求，程序都会重新向账号表询问这个人是谁（3.4）。所以被停用的人，或地址变了的人，从下一个请求起就会被区别对待，最多一分钟之后（账号会被记住 60 秒），被停用的人的会话也会被删除。

### 3.4 限制与保护

- 口令登录失败的次数限制为：每个客户端地址 10 分钟内 5 次，每个账号 10 分钟内 10 次；之后页面会说明要等多久。限制保存在 Redis 里，没有 Redis 时在内存里。Dash 应用按工号、姓名或邮箱地址找账号（地址里 `@` 之前的部分算作姓名），所以一个账号最多按三种写法计数：把猜测分散到它们上的人，最多得到该账号限制的三倍，但每个客户端地址仍然不超过 5 次。
- 登录相关的路由（`POST /auth/login`、`/auth/logout`、`/auth/sso/start`、`/auth/sso/poll`）只接受带有页面脚本发送的 `X-Requested-With: maillens` 头的请求，并拒绝浏览器标记为跨站的请求，或 `Origin` 指向另一个主机的请求（不是带主机的 http(s) 地址的 `Origin`，例如 `null`，也算另一个主机）。页面和 API 只应答 GET；其他任何方法都要通过同样的检查。
- 登录之后要去的地址（`next`）必须是 base path 之下的地址，无论按文字写法还是按浏览器的理解（`%2e%2e` 就是 `..`）；其他的一律变成首页。
- 语言切换（`/lang`）在浏览器把请求标记为跨站时什么也不做：别的网站上的链接或图片不能改变一个人的语言。
- Host 头按严格的方式解读：不是数字的端口、名字外面的方括号、名字里的 `@` 或斜杠，得到的 Host 不会被任何允许的名字或回环规则接受。
- maillens 发给 Dash 应用和单点登录服务的东西，只发到 `auth.dash_api_url` 和 `auth.sso_server` 指定的地方，而且**不跟随重定向**：那会把请求（包括口令）重复发到另一个地址。登录会失败，并给出指明要改哪个设置的信息。
- 单点登录服务发来的内容只当作数据读取，绝不运行：不是纯数据，或者展开后超过 10,000 个值的应答（几千字节就能描述任意大小的树）会被拒绝。

## 4. 谁能看什么

### 4.1 规则

每个请求，`access.Resolver` 都会按工号到账号表里查这个人（该工号最新的一行说了算），并生成一个范围，数据库的每一个读取都必须应用它：

| 人 | 看到 |
|---|---|
| 没有登录的人 | 只有登录页 |
| **管理员**：邮箱地址等于 `auth.owner_email` 的已启用账号（大小写和空格不计） | 全部邮件、密送（Bcc）名单、索引的状态和"在 Outlook 中打开"（在运行 MailLens 的那台电脑上，6.2） |
| 其他**有**邮箱地址的已启用账号 | 该地址是发件人，或 To、Cc、Bcc 收件人的邮件 |
| **没有**邮箱地址的已启用账号 | 什么也没有（页面会说明原因），也不会去查数据库 |
| 未启用的账号，或不在表里的账号 | 什么也没有：会话结束（`401`，代码 `no_access`） |
| 账号表读不出来 | 什么也没有：`503`，代码 `unavailable`，管理员也一样 |

只有管理员是由地址决定的；对其他所有人，地址决定的是哪些邮件属于他们。表里的地址只有 Dash 应用的管理员能改。该列里不是地址的内容（占位符如 `-` 或 `n/a`，或一个字段里有两个地址）视为没有地址。

从 0.2.9 起，开启登录的页面显示自己数据库登记表里的每个邮箱（[mailboxes.md](mailboxes.md)），上表对每个邮箱分别适用：它的所有者是地址等于该邮箱 `owner_email` 的账号；其他人在**共享**邮箱里按第二行，在**私有**邮箱里什么也看不到；读不了登记表时和读不了账号表一样拒绝。拥有至少一个邮箱的人是管理员；一封邮件中只有管理员才能得到的内容（4.2）跟着这封邮件所在的邮箱走。

从 0.3.0 起，登记表里邮箱的所有者可以把邮箱里的单封邮件分享给指定的人或所有登录的人（[mailboxes.md](mailboxes.md) 第 5 节）：无论哪种模式，被分享的人都能看到这封邮件，就像他参与了它一样（分享给所有人时，没有地址的账号也能看到），并标着"共享自 ……"；4.2 对他们的适用方式与对其他非所有者一样。分享和取消分享的请求（`POST <base>/api/shares`、`POST <base>/api/shares/remove`）只能来自页面自己的脚本，并且只能由请求里每封邮件所在邮箱的所有者发出；分享列表（`GET <base>/api/shares`）和可分享对象（`GET <base>/api/people?q=`，有地址的有效账号）只给所有者。

从 0.3.1 起，所有者还可以把整个邮箱分享给指定的人（mailboxes.md 第 6 节）：无论哪种模式，他们都能看到其中全部邮件，包括以后收到的；4.2 对他们的适用方式与对其他非所有者一样（他们不是这个邮箱的管理员，也不能再分享）。`<base>/shares` 页列出一个人分享出去的和分享给他的；这一页的修改请求（`POST <base>/api/mailbox/{number}/readers`、`.../readers/remove`、`POST <base>/api/shares/remove-all`）只能来自页面自己的脚本、只能由所有者发出，它的列表（`GET <base>/api/shares/overview`、`GET <base>/api/shares/with-me`）每个登录的人都能读，各自只看到自己的。

从 0.3.2 起，开启了 `clients.enabled` 的网页还在 `<base>/api/client/` 下回应 maillens 的客户端（[client.md](client.md)）：客户端像浏览器一样登录（同样的 `/auth/login` 和 Windows 登录，带着它们的限制），再用会话换一个自己的令牌，以后的请求都带令牌而不是 cookie。反向代理必须放行 `clients.max_upload_mb` 大小的请求（nginx：`client_max_body_size`）。

### 4.2 不是管理员的人得不到什么

- **看不到密送名单。** 他们曾在名单里时，能看到自己的地址，看不到别人的。他们不在其中的邮件，`bcc` 是空的。
- **没有"在 Outlook 中打开"**，也没有 Outlook 的 entry id。
- **看不到索引的状态。** 状态只会告诉他们能看到多少封邮件；数据库大小、邮箱、总数、附件统计、同步和错误都只给管理员。正文读不出来的邮件，只说明它不可用，不说原因。
- **文件夹和数量只涉及他们自己的邮件。** `/api/folders` 里是至少含有一封他们能看到的邮件的文件夹，以及其中他们能看到的邮件的数量。这会让他们看到邮箱主人那些文件夹的**名字**（`folder` 过滤也只能用这样的名字）。页面已经不再使用它：自 0.1.5 起页面没有文件夹过滤，也不显示文件夹。
- **看不到已读状态。** 只有管理员会被告知哪些邮件未读（结果和邮件里的 `unread`），其他人发来的 `unread=1` 不会被理会：已读状态是所有者的，没有人能从应答里得知所有者读过他们的哪些邮件。
- **邮件里的人。** 他们能看到的邮件的 To 和 Cc 会连同姓名和地址一起显示（他们随邮件一起收到了这些信息，管理员也一样）。密送名单遵循上面的规则：只有他们自己的条目。
- **附件跟随邮件。** 看不到的邮件的文件，对他们不存在（`404`）。给 Office 的链接（6.2）只会为这个人能看到的邮件的附件生成，Office 使用它的时候还会再检查一次。
- **不该看的邮件对他们不存在。** 应答与一个不存在的邮件 id 完全一样，所以不能靠试 id 来探测。

### 4.3 邮件如何对应到人

对应靠的是**邮箱地址**，绝不是显示名。同步时，发件人以及每个 To、Cc、Bcc 收件人的 SMTP 地址会以小写写入 `messages.people`；一个人用 `people && {他的地址}` 来匹配。Bcc 地址还单独保存，用来给一个人看他自己的地址。Outlook 从未解析成 SMTP 地址的收件人没有地址，无法被匹配。只有可能是地址的文本才会被保存和匹配：恰好一个 `@` 且两边都有内容、是有效的 UTF-8，并且不含空格、控制字符、逗号、分号、尖括号、引号或反斜杠。

**通讯组列表**是一个收件人：它的成员不会被展开，所以只有发给列表本身的邮件才匹配列表的地址。在列表里的人看不到发给列表的邮件，除非他们本人的地址也在收件人里。这是一个限制，不是功能。

### 4.4 缓存

页面会短暂地记住一些应答：状态 30 秒，文件夹列表 5 分钟，数量 30 秒，**按每个人的范围分开**，所以一个人的应答绝不会给另一个人。邮件和搜索结果不缓存。在某个页面上分享或取消分享后，这个页面的文件夹列表和数量会重新计算；同一登记表的其他页面在搜索里立刻看到，在这些数字里等缓存过期后看到。

## 5. 邮件的收件人

在 0.1.3 里索引的邮件，起初只由发件人决定谁能看到它。旧邮件的收件人由同步的一个阶段（在附件之前）从 Outlook 读出来：最新的在前，一封邮件的人保存下来才算完成；在 `serve` 里这个阶段按 `attachments.slice_minutes` 的时间片进行（与附件的限制相同），所以中间仍会收新邮件，被中断的运行会从停下的地方继续。新邮件的收件人随正文一起读取。

- **在这个阶段完成之前，人们能看到的邮件比最终的少。** `maillens status` 会显示还有多少封邮件在等待（`recipients: N message(s) ...`），页面上管理员的状态也会显示。日志里有 `reading recipients` 和 `recipients progress` 行，带每秒速度和预计时间。要花多久取决于 Outlook（读一封邮件的收件人，每个人都要好几次调用）；在这么大的真实邮箱上**没有测量过**。仅供参考：48,800 封邮件，每秒 10 封约 80 分钟；每秒 2 封约 7 小时。
- 打不开邮件项的邮件仍没有收件人（只有它的发件人和管理员看得到）。连续 10 次失败会结束本次运行的这个阶段（Outlook 大概没在应答）；其余的在下一次运行再试。
- 一封邮件被再次读取（它被改过），而这次读不到它的收件人时，会保留已知的收件人，加上它现在的发件人，并回到这个阶段里，由这个阶段用 Outlook 说的内容替换名单。读取失败不会让任何人失去一封邮件。
- 永远读不了的邮件不会拖住这个阶段。`serve` 在进程存活期间记住哪些邮件失败了，并在接下来的 3 次运行里把它们排除在外，这样队伍最前面的那几封（连续 10 次失败会结束一次运行）就不会让更旧的邮件永远等下去。日志里会写 `messages whose recipients could not be read in an earlier run wait for their turn`，`sync finished` 那一行里有 `recipients_waiting`。重启后会重新尝试；单独运行一次 `maillens sync` 没有这种记忆。
- `maillens check` 会读几封邮件的收件人，并说明这些收件人里有多少有 SMTP 地址，以及花了多长时间（`recipients` 行）：用它乘以邮件数，就是这个阶段耗时的估计。
- 读取收件人时，每个人都要好几次 COM 调用，而且从现在起它是读取一封邮件的一部分，所以对空索引的第一次同步会比 0.1.3 更慢（没有测量）。
- `maillens sync -limit N` 也把这个阶段限制在整次运行最多 N 封邮件的收件人，与邮件和附件一样。

## 6. 页面

- **搜索和过滤**在左侧的一栏里，位于搜索框下面：**发件人**、**起始日期**、**截止日期**、**排序**、**有附件**，以及两个按钮：**清除全部**（清除搜索词和所有过滤条件，并重新从第一页显示最新的邮件），以及只给管理员的**未读**（只显示在 Outlook 中尚未阅读的邮件；开启时按钮保持按下）。没有文件夹可选，列表和邮件里也不显示任何 Outlook 文件夹。结果在旁边一栏里，每页 `web.page_size`（50）封。
- **分页。** 结果上方的一行说明搜索找到了多少封邮件（`GET /api/search` 返回 `total`，就是这个数字，以及 `pages`，即它们按每页 `web.page_size` 封占多少页，没有结果时是 0，另外还有 `page`、`has_more` 和 `truncated`）。列表上方和下方是翻页按钮**首页**、**上一页**、**下一页**和**末页**，它们中间是"第 [页码] 页，共 N 页"：输入页码后按回车（或点**跳转**）就会到那一页。大于最后一页的数字到最后一页，小于 1 的到第一页；输入框是空的，或者里面是已经打开的那一页时，不会发出请求。只有一页或没有结果时两个翻页栏都隐藏，不能用的按钮是禁用的。地址里的页码超出末尾时（旧链接，或者邮件在这期间被删除了）那一页没有结果，页面会改为显示最后一页。按相关度搜索只对最新的 `search.max_candidates` 个匹配结果排序，所以它的数量就是排过序的那些，后面带一个加号（`5,000+`），它的页数是排序结果的页数；按最新优先排序则包含所有匹配。这个数字和其他一切一样，是在这个人的范围里算出来的（第 4 节）：绝不会数到他们不能看的邮件。地址里的页码最大为 20,000（`maxPage`，这样本程序任何索引的最后一页都能到达）。
- **人**在所有地方都用同一种方式显示：头像（没有时显示首字母）在左，姓名在右上，邮箱地址在姓名下面。每条结果的发件人和邮件里的每个人（发件人、To、Cc、Bcc）都是这样；收件人名单很长时，先显示前六位，其余的用一个按钮展开。头像按"最新账号记录里有这个地址的那个人"的工号查找（`accounts.Directory.EEsByEmail`，记 10 分钟），地址是 `web.photo_url_template`；没有头像地址、没有账号库，或者没有人持有这个地址时，显示首字母。
- **邮件**在右侧的面板中打开，位于页头和页脚之间（绝不会盖住它们），显示成它在 Outlook 中的样子（6.1）。索引里没有排版的邮件显示为文字。窗口宽度至少 1,600 像素时，邮件打开期间搜索框和列表会向左移动，给它让出位置（面板宽 820 像素；页面在剩下的空间里居中，空间不够时变窄），关闭后再移回来；窗口更窄时，面板盖住页面的右侧。
- **你在邮件里的身份**（登录的人，主人也一样）：每条结果左边有一个圆形标记，打开的邮件的详情上方也有：你是发件人时是蓝色向外的箭头，邮件发给你（你在收件人里）时是绿色向内的箭头，你在抄送里时是**抄送**（青色），你在密送里时是**密送**（紫色）。没有点你名字的邮件没有标记。它按你账号的地址决定（`/api/search` 返回 `role`：`sender`、`to`、`cc`、`bcc` 或 `named`，`named` 画得和 `to` 一样：邮件与你有关，而它的名单暂时没有说明是怎样的），先看发件人，再看收件人、抄送、密送。它不说这封邮件里还有谁，也不说你能看到什么。没有登录时不知道任何人的地址，所以没有标记。
- **未读**（仅管理员）：未读的结果左侧有标记，主题加粗，日期旁有"未读"字样。
- **页头：** 带名字的标志（链接到首页）；右侧是主题按钮（浅色或深色；用过之前页面跟随系统）、语言切换（EN、中文）、使用手册（`/help`，在新标签页打开）、本页的导览（一个简短的引导，第一次访问某个页面时会自动开始），以及这个人：头像（来自 `web.photo_url_template`，没有时显示首字母）、姓名（工号在提示文字里）和**退出登录**按钮。没有指向其他应用的链接。
- **页脚：** 在每个页面的底部。在搜索页上它以一行关于索引的文字开头：管理员看到已索引邮件的数量和同步在做什么（一个打开状态对话框的按钮），其他人看到他们能看到的邮件数量。然后是带年份和版本的版权信息，以及全屏、回到页面顶部和底部的按钮。
- **语言：** Cookie `maillens_lang`（`en` 或 `zh`），没有它时用浏览器的 `Accept-Language`；两者都不明时用英文。页面上的每一段文字、错误信息和手册都有两种语言。
- **主题：** `localStorage` 的键 `maillens.theme`；没有选择时页面跟随系统。标志是两张图片，每个主题一张。
- **管理员专有：** 状态对话框（索引、同步、附件、尚未读取的收件人和排版）、"未读"按钮和标记，以及邮件里的"在 Outlook 中打开"（6.2）。

### 6.1 邮件在 Outlook 中的样子

`GET /api/message/{id}/html` 返回一个供搜索页的框架显示的文档；索引里有邮件排版时，`/api/message/{id}` 会告诉页面它在哪里（`html_url`）。文档是 Outlook 给出的邮件 HTML，经 `internal/mailhtml` 重写，图片放在文档里面：

- **墙。** 文档有自己的策略（`Content-Security-Policy: default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox`、`X-Frame-Options: SAMEORIGIN`、`no-store`、`nosniff`、`no-referrer`），并显示在 `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">` 里。两者都不允许脚本、请求或表单，沙箱还让文档拥有自己独立的来源，所以无论邮件里有什么，它都够不到本页面、它的 cookie 和它的 API。链接在新标签页打开（`target="_blank"`、`rel="noopener noreferrer"`）。程序的其他每个应答仍然带 `frame-ancestors 'none'` 和 `X-Frame-Options: DENY`。`internal/mailhtml` 在服务端的清理是第二层，不是第一层：它去掉脚本、框架、表单、事件属性、`javascript:` 和其他不安全的地址、会加载的样式和 `@import`，绝不把 SVG 当作图片，并转义可能被拼成标签的内容（design.md 第 12 节）。
- **图片。** 属于邮件的图片（`cid:` 引用）从附件文件夹读出，以 `data:` 地址放进文档（图片按内容识别：PNG、JPEG、GIF、WebP、BMP；每张最多 8 MB，一个文档最多 24 MB）。用 `data:` 地址，是因为沙箱让框架拥有一个不发送 cookie 的来源，框架为取本站的图片发出的请求会被拒绝。不存在的图片算作缺失。邮件想从其他网站加载的图片**不会**加载，并会被计数。
- **颜色。** 邮件是为白色页面写的。`GET /api/message/{id}/html?theme=dark` 会写出适合页面深色主题的文档；其他取值或没有这个参数，就是白色页面。页面会请求它当前的主题（`data-theme`），并在人切换主题时重新加载文档。邮件设置的颜色（在 `<style>` 里、`style` 属性里、`bgcolor`、`text`、`link`、`bordercolor` 和 `<font color>` 里）会按用途逐个、在 OKLab 里转换（`internal/mailhtml/dark.go`）：比大约 `#636363` 更亮的背景被折到它之下（白色变成 `#222222`），较暗的原样保持不变；比大约 `#929292` 更暗的文字被提亮（黑色变成 `#e4e4e4`），更亮的文字保持不变，并且与页面的对比度至少保持 4.7；边框无论原来是什么颜色，都落在大约 `#323232` 和 `#757575` 之间；色相保持不变，一个在新的亮度上显示不了的颜色会损失色度，绝不改变色相。颜色名、`#rgb`、`rgb()`、`hsl()`、Word 写的系统颜色（`windowtext`）和渐变里的颜色都会被读懂；`url()`、字符串和注释里的内容不会。图片不会被改动：透明底上的黑色标志在深色页面上仍然是黑的，这正是**原始颜色**按钮的用途。这个按钮在深色页面上、对有排版的邮件显示；它请求白色文档，而**深色配色**再次请求深色文档。它只对打开着的这封邮件有效，新的邮件从主题开始。错误文档和提示框也跟随主题。
- **提示。** 邮件上方的一个框会说明有来自其他网站的图片没有加载、以及邮件里有多少张图片不可用，语言与页面一致。
- **访问。** 规则与邮件相同：范围之外的（或不存在的）邮件是 `404`，没有邮箱地址的人不会让数据库被查询，应答不缓存。错误是一个带同样策略的小文档，显示在框架里面。
- **以下情况没有排版：** 排版尚未读取（0.1.5 之前索引的邮件，在这个阶段处理到它之前；管理员的状态里会说明还有多少封在等待）、邮件是纯文本、它的 HTML 超过 `sync.body_max_chars`，或者没有设置 `attachments.dir`。这时页面显示文字。

### 6.2 在 Outlook 和 Office 里打开

- **在 Outlook 中打开**（`POST /api/message/{id}/open`）。它在程序所在那台电脑上运行的 Outlook 里用一个窗口打开这封邮件，办法是 `Application.Session.GetItemFromID(entry id, store id)` 加 `Display`（`internal/source/outlook` 的 `Show`）。0.1.5 的 `outlook:<entry id>` 地址需要一个 Outlook 自己不会注册的协议，而这个项目所用的电脑没有注册它，所以按钮什么也不做。只有**邮箱主人**（这是主人的 Outlook）、在**运行程序的那台电脑上**才会显示这个按钮、才会应答这个调用：浏览器的地址（在 nginx 之后按 `web.trusted_proxies` 找出来的）必须是回环地址，或者是那台电脑自己的地址之一。否则窗口会在没人看的地方打开，或者在别人面前打开。请求必须来自页面自己的脚本（带头 `X-Requested-With`，并且没有别的网站作为来源）：有登录时由守卫检查，没有登录时由处理函数检查。程序为这一次点击连接正在运行的 Outlook，用完就放开；它绝不会为此启动 Outlook。回答用文字说明：Outlook 没有运行；邮件已经不在 Outlook 里（被移动或删除）；它的数据文件没有在 Outlook 中打开（已从配置文件中移除的 `.pst`）；Outlook 没有及时响应；或者 Outlook 自己说的话。窗口可能在浏览器后面打开：Windows 不允许一个程序把另一个程序的窗口放到最前面，而程序只是请 Outlook 这样做。打开一封邮件相当于双击它，所以 Outlook 可能把一封未读的邮件标为已读（没有试过：实机测试用的是已经读过的邮件）；索引会在下一次扫描该文件夹时跟上。
- **Excel、Word、PowerPoint**（`POST /api/message/{id}/attachment/{pos}/office`，然后是 `GET /office/{token}/{name}`）。Dash 应用打开这类文件的办法，是通过程序的地址方案把一个地址交给 Office（`ms-excel:ofe|u|http://host/file.xlsx`），由 Office 自己去取文件。Office 没有浏览器的 Cookie，所以需要会话的页面下载地址不能作为这个地址。页面在人点击的时候去要一个链接：服务器检查这个人能看到这封邮件、文件在这台机器上、类型是 `web.office_open` 里的一种，然后回答 `launch`（`ms-excel:ofv|u|`）、`path`（`<base>/office/<token>/<文件名>`）和 `program`；脚本把页面的地址放在 path 前面，再点击一个带这个方案的地址，浏览器就会问是否打开该程序。令牌是 32 个随机字节（base64url），保存在程序的内存里**十分钟**（重启会让全部失效；同时最多 5,000 个），只对**一个附件**和提出请求的人（他的工号）有效。`GET /office/{token}/{name}` 没有会话：令牌就是许可，而且会按这个人现在的情况再检查一次（账号被停用，或者邮件已经不是他的，链接就失效；日志里会写明）。地址的最后一段是文件名，因为 Office 靠它判断文件类型；服务器忽略它。应答是文件本身，类型来自自己的列表（Office 的类型；其余是 `application/octet-stream`，绝不是浏览器会显示的类型），没有 `Content-Disposition`（和 Dash 应用一样），带 `nosniff`、`no-store` 和一个让浏览器什么也不显示的策略（`default-src 'none'; sandbox`）；`HEAD` 和范围请求都可以。模式是 `ofv`（查看），除非 `web.office_open.mode` 写的是 `ofe`。这个链接和 `web.base_path` 之下的其他一切一样经过反向代理（2.2 的 `location /maillens/` 不需要改动）。Office 是否用受保护的视图打开文件取决于这台电脑的安全区域设置，这里不做决定。默认的类型和 Dash 应用打开的相同，包括可能带宏的（`xlsm`、`docm`、`pptm`、`xls`、`doc`、`ppt`）：如果外来的邮件不应该这样打开，请把它们从列表里去掉。
- **PDF**（`GET /attachment/{id}/{pos}?inline=1`）。页面在浏览器的新标签页里打开它。只有当名字以 `.pdf` 结尾**并且**文件在前 1 KB 里以 `%PDF-` 开头时，服务器才把它作为 `application/pdf`、`inline` 发送；其他任何要求 `inline` 的情况都是一直以来的下载（`application/octet-stream`，`attachment`）。访问规则和下载相同，所以需要会话。
- **点击做什么。** Excel、Word、PowerPoint：上面的链接。PDF：新标签页。其他一切：一直以来的下载。可以打开的文件，名字旁边还有一个小箭头用来下载。不在这台机器附件文件夹里的文件根本没有链接。
- **不做的事。** 服务器上不运行任何东西，不转换文件，Office 保存的任何东西也不会回来（服务器只应答 `GET` 和 `HEAD`：Office 没有地方可存）。

## 7. 日志

关于一个请求的日志行会写明问的是什么（`what=search`、`message`、`attachment`、`status` 等）、这个人的工号（`ee`），以及邮件的 id（如果有）。绝不写搜索的内容，绝不写地址、主题、姓名或附件名。登录失败时记录输入的账号的短哈希（口令可能被误输入到这个字段里）、客户端的地址和原因。Windows 登录的日志行里有登录成功者的工号和客户端的地址，绝不写 Windows 账号名（它可能是一个人的姓名或地址）；服务发来的、被当作工号的内容，除非它是某个账号的工号，否则只以短哈希（`acct`）的形式写出。

## 8. 故障排除

| 现象 | 原因与处理 |
|---|---|
| 每次登录都被拒绝（`403`） | 代理没有传递原始的 `Host`，或者打开页面用的名字与 `Origin` 里的不一致（2.2）。 |
| 页面对每个请求都回答 `403` | `web.allowed_hosts` 里没有地址栏里的名字，或者（没有 `auth.enabled` 时）这个名字不是回环名称。 |
| 每个地址都是 `404` | 代理去掉了前缀，或者打开页面时用的路径与 `web.base_path` 不同。 |
| 登录被拒绝，日志里有地址提示 | 3.2。 |
| 登录页提示账号未启用 | 账号在表里最新的一行没有启用。 |
| 除了主人，所有人都什么也看不到 | 收件人阶段还没有运行（第 5 节），或者 `auth.owner_email` 不是表里的地址，所以连主人也成了普通人。 |
| 主人成了普通人 | `auth.owner_email` 里的地址不是任何已启用账号的地址（`maillens check`）。 |
| 某人看不到一封邮件 | 4.3 和第 5 节：那个收件人没有 SMTP 地址、通讯组列表，或者这个阶段还没处理到它。 |
| 在运行 maillens 的电脑上通过 nginx 打开页面时，Windows 登录被拒绝（`address_mismatch`、`never taken for a local one`） | 带有代理痕迹的请求绝不会被当成同一台电脑上的浏览器（3.2）。请用其他电脑使用的名字来打开页面。 |
| 日志里有 `answered with a redirect` | 把 `auth.dash_api_url`（或 `auth.sso_server`）改成重定向指向的地址：重定向永远不会被跟随。 |
| 没有人员头像，只有首字母 | 页面是用程序自己的地址打开的，而不是通过代理（2.2）；`web.photo_url_template` 为空；没有配置账号库；或者这个人没有头像（Dash 应用对他们返回一张 480 x 320 像素的占位图，页面把它当作没有）。 |
| 邮件显示为文字，而不是它在 Outlook 中的样子 | 它的排版尚未读取（管理员的状态里会说明还有多少封在等待）、它是纯文本邮件、它的 HTML 超过 `sync.body_max_chars`，或者没有设置 `attachments.dir`（2.1，design.md 第 6 节）。 |
| 邮件里的图片缺失 | 邮件上方的提示会说明是哪一种：其他网站的图片从不加载；属于邮件的图片在没有保存时会缺失（类型在 `attachments.skip_types` 里、太大、文件不在这台机器的附件文件夹里）。 |
| 没有"未读"按钮 | 它只给管理员（4.2）。 |
| 没有"在 Outlook 中打开"，或者提示不能打开 | 6.2：它只给主人，并且只在运行程序的那台电脑上（代理在 `X-Forwarded-For` 里传来的地址必须是那台电脑的地址之一），Outlook 必须在与程序相同的权限级别上运行；数据文件没有在 Outlook 中打开的 `.pst` 里的邮件，或者已被删除的邮件，打不开。主人看不到按钮时，日志会对每个地址说一次：`Open in Outlook is not offered ... client=<地址>`；这个地址就是程序当作浏览器的地址。 |
| 点击 Excel、Word 或 PowerPoint 附件没有反应，或者 Office 说找不到文件 | 浏览器问是否打开该程序时被回答了"否"，没有安装 Office，链接已经失效（十分钟：再点一次），或者 Office 用浏览器所用的主机名访问不到 `<base>/office/` 之下的页面（代理必须不要求登录就放行；代理的日志里能看到这个请求）。文件名旁边的箭头可以下载文件。 |
| 深色主题下的邮件难以阅读 | 邮件上方的**原始颜色**按钮会按邮件原本的样子显示它（6.1）。透明底上的黑色线条图片，或者用作背景的图片，不会被改动。 |
| `503` 和"现在连接不到用户账号服务" | 账号表读不出来；读出来之前不放任何人进来。 |
| 重启之后所有人都退出了登录 | `auth.redis.host` 为空：会话在内存里。 |

## 9. 已验证与未验证

由测试验证的（这些测试里没有真实的 Outlook、Dash 应用、Redis 或反向代理）：第 4 节对每一种请求的访问矩阵，用一个假的账号表（`internal/web`）；同样的规则在 SQL 里对真实 PostgreSQL 的验证：每一种搜索、范围之外的邮件及其附件、文件夹和数量、排序、收件人阶段，以及升级 0.1.3 创建的 schema（`internal/store/pg`）；账号表"最新一行说了算"的规则对真实 PostgreSQL 的验证（`internal/accounts`）；会话在 Redis 替身（`miniredis`）和内存里；Dash API 和单点登录服务对会检查签名的替身，应答是 Python 生成的；页面（没有内联脚本和样式、没有 base path 之外的地址、每段文字都有两种语言、手册）；以及引擎里用假数据源做的收件人阶段。页面还在 Edge 里看过（由 Playwright 驱动，对着一个带虚构邮件和模拟登录的替身服务器）：登录、搜索、一封邮件、状态对话框、导览、使用手册、手机大小的窗口、浅色和深色、英文和中文，没有脚本错误，也没有被拦截的请求；"在 Outlook 中打开"按钮对其他人仍然显示的问题就是这样发现并修好的。真正的 `maillens.exe` 还在登录打开的情况下启动过，对着一个临时的 PostgreSQL 和一个 Dash 应用的替身（虚构的账号和邮件），并通过 HTTP 驱动：登录和退出登录、主人、一个普通人、一个没有地址的人、一个已停用的账号、登录失败的次数限制、代理头之后 Cookie 的标志、没有登录时用陌生 Host 名访问的页面，以及日志（里面没有地址，也没有主题）。另一个 agent（agy）对授权和登录的审查，逐条对照代码核实过；属实的都已修复，每一条都有一个检验新行为的测试（其中六条较重要的还把修复拿掉再试了一遍，测试都失败了）。

**0.1.5 已验证**（2026-12-03；测试数量见 README）：新的接口 `/api/message/{id}/html` 在第 4 节访问矩阵中的表现（每一种人和每一种请求、范围之外的邮件、没有地址的人、读不出来的账号表）、它的头和文档的策略（`internal/web`）；渲染器对敌意和怪异 HTML 的处理，包括它自己的检查规则（`problemsIn`）和模糊测试（`internal/mailhtml`）；未读过滤、排版和图片在 SQL 里对真实 PostgreSQL 的验证，包括升级版本 3 的 schema（`internal/store/pg`）；页面在 Edge 里对着带虚构邮件和头像的替身服务器：沙箱框架（它带着会话 Cookie 加载、脚本不运行、没有请求发往其他主机）、左侧的一栏、清除全部、只给主人的未读按钮、位于页头和页脚之间的面板、有头像和只有首字母的人、很长的收件人名单、英文和中文、浅色和深色、窄屏；以及**对真实 Outlook 只读**（缓存的邮箱，2,222 封邮件，写入临时 schema）：排版和图片阶段，以及其中全部 1,774 份真实 HTML 文档渲染后没有违反那项检查的任何规则，并且在 Edge 里被单独打开时没有失败、没有控制台消息，也没有画不出来的图片（数量见 README）。

**0.1.6 已验证**（2026-12-03；测试数量和其余清单见 README）：网页测试里的新调用，包括它们的访问规则，以及逐项拿掉保护后测试都会失败：每一种人、每一种请求的"在 Outlook 中打开"，传来客户端地址的代理之后的浏览器地址，Outlook 各种故障的回答，没有登录的页面（`internal/web`、`internal/auth`）；给 Office 的链接（谁能生成、一个附件、十分钟、再次检查的账号、错误的地址、只有浏览器绝不会显示的类型、`HEAD` 和范围请求、没有登录的页面），以及只有文件确实是 PDF 时浏览器才会显示的 PDF；邮件的深色版本，及其对颜色的扫描、颜色写法的表、深色文档上的恶意输入和模糊测试（`internal/mailhtml`）；**真实的 Outlook**（为一封已读的邮件打开了一个窗口，在 Outlook 的窗口列表里用项目自己报告的 entry id 找到了它，然后又关掉）；以及页面在 Edge 里对着带虚构邮件的替身服务器（46 项检查：这些按钮、跟随主题的框架、带完整地址的地址方案、Office 不带 Cookie 的请求、浏览器查看器里的 PDF、下载、两种语言）。

**0.1.8 已验证**（2026-12-03；测试数量和其余清单见 README）：结果的身份标记在真实 PostgreSQL 上的 SQL，每条规则都逐个拿掉过，都有测试因此失败（发件人先于收件人、先于抄送、先于密送、先于相关；地址的大小写；密送名单既取自 JSON 也取自它自己的列；没有地址的人没有标记；三种查询形式里都一样）；页面用来询问的地址（`meOf`：规范形式，没有地址的账号什么也没有，没有登录时什么也没有）以及回答里的身份（`internal/web`）；让出位置的三个部分；以及页面在 Edge 里对着装有虚构邮件的替身服务器、宽 3840、2560、1920 和 1366 像素、浅色和深色、英文和中文：2560 时列表向左移动 410 像素并在面板之前结束，1920 时变窄，1366 时和以前一样被盖住，面板关闭后移回来；两种主题下标记都清晰可读；使用手册里展示了它们。

**0.2.0 已验证**（2026-12-03；测试数量和其余清单见 README）：结果数量和页数在真实 PostgreSQL 上的 SQL，在邮箱主人、普通人和没有人的范围里，带着每一个过滤条件、搜索的每一种形态和每一种页（第一页、中间、最后一页、超出末尾），响应里的数字和页码的上限，每条规则都逐个拿掉并看到有测试失败；在 Edge 里用虚构邮件看页面（输入页码跳转、按钮、超出末尾的页、只有一页、被截断的排序、两种语言和主题、窄窗口）。

**未验证：** 读取真实 Exchange 邮箱里收件人的地址（纯逻辑部分有单元测试；COM 部分有需要主动开启的测试 `TestOutlookRecipients` 和 `maillens check` 的 `recipients` 行）、通讯组列表、这个阶段在大邮箱上要花多久、真实的 Dash 应用、单点登录服务和 Redis、真实的反向代理，以及页面在 Edge 以外的浏览器里的样子，和有真实头像服务器时的样子（替身没有：显示的是首字母）。0.1.5 方面：真实 Outlook 里的未读邮件（所用的邮箱里没有；已读标志是从真实的行里读出来的，但从未见过它被清零）、大型 `.pst` 上的排版阶段、Dash 应用真实的 nginx 和真实的头像文件（测试用的是替身；`nginx -t` 只在临时前缀上检查了改动后配置的语法），以及页面在 Edge 以外的浏览器里的样子。0.1.6 方面：用**真实 Office** 通过地址方案打开文件（服务器一侧有测试，没有打开过任何 Office 窗口：Office 是否接受这个地址、`ofv` 是否给出只读副本、是否用受保护的视图打开，取决于这台电脑的 Office 和安全区域设置）、**真实邮件**的深色版本（只看过虚构的邮件），以及 Edge 以外的浏览器里的 PDF 查看器。
