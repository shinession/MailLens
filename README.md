# English

# MailLens

Search a large Outlook mailbox in milliseconds. MailLens copies the text of your mail from the local Outlook into PostgreSQL, keeps the copy equal to the mailbox, saves the attachments as files, keeps each mail as it looked in Outlook (its layout and its pictures), and gives you a search page and a command line on top of PostgreSQL full text search. The mail itself stays in Outlook; everything stays on your computer (the one exception is the optional notice of unread mail, which is off until you switch it on: see "The notice of unread mail"). Since 0.1.4 the page can also be opened by other people behind a sign-in: the owner of the mailbox sees everything, everybody else only the mail they were the sender or a recipient of (see [docs/web.md](docs/web.md)).

Current version: **0.3.6** (see `VERSION`).

## Status: what has and has not been verified

- **Verified (2026-11-23):**
  - unit tests of the configuration, of the conversion of Outlook rows, of the sync logic (with a fake Outlook and a fake database: new, changed, moved, deleted and unreadable mail, interrupted runs, incomplete scans, the deletion safeguards) and of the web interface;
  - integration tests against a real PostgreSQL (a throw-away server): schema, ranking, filters, snippets, paging, moves, deletions, locks, odd text;
  - an end-to-end run of `bin\maillens.exe` against that server: commands, error messages, the search page and its interface.
- **Verified against a live Outlook (2026-12-01, version 0.1.1):** Outlook 16.0 with a Chinese user interface, a cached primary mailbox (2,252 messages) and a 45 GB `.pst` file on a network share (46,520 messages): `check`, a full `sync` (20 minutes, no unreadable item), `search`, `status` and the search page.
- **Verified for 0.1.2 (2026-12-02):**
  - unit tests of the new parts (the scan for changes and its watermarks and counts, the mailbox of a schema, the attachment files and their clean up, the attachment downloads of the page, the configuration, the example configuration) and the PostgreSQL tests (PostgreSQL 18.7 scratch server), including the upgrade of a schema made by 0.1.1;
  - **a real Outlook with a scratch `.pst` of invented mail** (`MAILLENS_TEST_OUTLOOK=1`, see Development): the time filter of the scan for changes is exact and in UTC; a change of flags moves the modification time, a move does not; a move gives a new entry id and a size that is a few hundred bytes larger and keeps the Message-ID and the time of delivery (which is why moves are recognised by those); and the whole chain with the engine and PostgreSQL: first run, runs that find nothing, a new mail with a mail attached to it, a category, a move, deletions, saved and shared and skipped attachments, the clean up, and a complete scan at the end that agrees with Outlook;
  - **the real mailbox** (2,256 messages): the first run of 0.1.2 on the stored index (23 s: 4 new, 2 moved, 14 deleted), runs for changes only (under a second), `serve` with its background sync and a kept connection to Outlook (a cycle with a new mail took 0.4 s), and a sample of the real attachments (the newest 400 messages: 62 with attachments, 63 files, 195 MB, 34 attachments recognised as already stored) that were downloaded through the page and had the MD5 of their name.
- **Verified for 0.1.3 (2026-12-02):** the logo and the program icon (see [docs/logo.md](docs/logo.md)):
  - `go vet` and `go test ./...` (the PostgreSQL and Outlook tests are skipped without `MAILLENS_TEST_PG` and `MAILLENS_TEST_OUTLOOK`; nothing they cover was changed), including the new tests: the three SVG files (logo, dark logo, tab icon) are served and are only drawings, and the check that says so refuses all 14 kinds of file it was tried with (a script, a style sheet, a `style` or event attribute, an external or quoted `url()`, and so on), and the icon generator (the whole resource object, the icon group and the PNG sizes, a few pixels, and that the committed `.syso` is the one the drawing makes);
  - `scripts\release.ps1`: the package, the folder and the zip, holds `docs\logo.md` and its preview and nothing of `docs\logo-alternatives`; the guard that stops the script when those are in the package was tried on stand-in folders (one item, a folder, a nested one);
  - the built `maillens.exe`: the icon resource holds 9 PNG images, and Windows returned the 16 to 256 px images; the page in Edge and Chrome, light and dark, served by a stand-in with the same security headers, shows the right logo file for each setting and requests the tab icon, and each logo file opened on its own is drawn in its colours.
  - Not looked at: the tab icon in a real browser tab, the icon in Explorer, in the task bar and in shortcuts, and the page in browsers other than Edge and Chrome.
- **Verified for 0.1.4 (2026-12-02):** the web interface with a sign-in, who sees which mail, and the recipients of the mail (see [docs/web.md](docs/web.md)):
  - `gofmt`, `go vet` and `go test ./...`: 359 tests pass and 43 are skipped without databases; with a scratch PostgreSQL 18.7 (`MAILLENS_TEST_PG`) 397 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - who sees what, for every kind of person (nobody signed in, the owner, a person, a person without an address or with a placeholder instead of one, a deactivated account, an account table that cannot be read) and every kind of request (page, search, message, attachment, folders, status), in the page with a fake table of accounts and in SQL against the real PostgreSQL: every shape of the search, a message and its attachments outside the scope (the same 404 as a message that does not exist), folders, counts, the candidates of the ranking, the folder and sender filters (their test fails when the parentheses around their OR groups are taken out), the state of the index refused to anybody but the owner, the recipients pass with its retries, and the upgrade of a schema made by 0.1.3;
  - the sign-in against stand-ins: the Dash API and the sign-on service (signatures, answers made by Python, a redirect is not followed), the sessions in memory and in a Redis stand-in (`miniredis`), the limits, the origin, host and next-address checks, the Windows sign-in with its address rules (a proxy that hides its clients never gets the local relaxation), and the decoder of the sign-on answer against input that expands without end;
  - **the real `maillens.exe` of the package**, started with the sign-in on against a scratch PostgreSQL and a stand-in of the Dash application (invented accounts and mail) and driven over HTTP (37 checks): sign-in and sign-out, the owner, a person, a person without an address, a deactivated account, the limit of failed sign-ins, the flags of the cookie behind a proxy header, the refusal of a foreign or `null` origin and of cross-site requests, and the log, which holds no address, no subject and no password; and without a sign-in: loopback names are answered, other and malformed Host names are refused;
  - the pages in Edge (Playwright, against a stand-in server with invented mail): login, search, a message, the status dialog, the tour, the user guide, phone width, light and dark, English and Chinese, no script error;
  - **a review by another agent** (`agy`, model neon, plan mode, one round: the authorization and what it reaches, then the sign-in and its clients), checked finding by finding against the code: 27 findings (9 and 18) and one note. 22 were fixed, each with a test of the new behaviour (for six of the more important ones the fix was taken out again and the test failed: the parentheses of the folder and sender filters, the limit on what a sign-on answer may expand to, redirects, the local relaxation behind a proxy, the check of the employee code, the old session at a new sign-in); 3 were fixed in part and the rest is documented (the table lock of migration 3, believing `X-Forwarded-Proto` from any peer, which can only make the sender's own cookie stricter, and the three spellings of one account in the limit); 1 was met only in part: the same few messages that fail for good could keep the older mail out of the recipients pass, and now wait 3 runs, kept in the memory of `serve` (the review suggested a column in the database); 1 is documented only (HSTS belongs to the proxy: an optional line in the nginx example). The note was not taken: nothing checks how old the time is that the sign-on service reports for a result (the token is random and used once, and a check would only fail with clock skew).
- **Verified for 0.1.5 (2026-12-03):** the mail as it looked in Outlook, the left column with the filters and the unread button, the people of a mail, and the nginx entry (see [docs/web.md](docs/web.md)):
  - `gofmt`, `go vet` and `go test ./...`: 435 tests pass and 53 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`) 483 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - the HTML of mail (`internal/mailhtml`): a table of hostile and odd inputs (scripts, frames, forms, event attributes, `javascript:`, `@import`, `expression()`, SVG, comments that would join text into a tag, styles that load, pictures by `cid:` and by file name, remote pictures), the rules that a rendered document must never break (`problemsIn`), and Go fuzzing of the renderer (runs of 150 and 60 seconds, no finding);
  - the layout pass of the sync with a fake Outlook and a fake database (what is read and kept, a message that vanished, HTML that is too large, an interrupted run, the failure limit, a read again only when the text changed), the SQL of migration 4 and of the new reads and writes against a real PostgreSQL (a schema made by 0.1.4 is upgraded, the unread filter, the pending index, the pictures of a message), and the read state taken from Outlook's flags (only a number counts; anything else is read);
  - who sees what, extended: the new endpoint `/api/message/{id}/html` for every kind of person and request (the same matrix as for a message), the unread button and the `unread` fields for the administrator only, and the rule for the Bcc lists of the people of a message;
  - the pages in Edge (Playwright, against a stand-in server with invented mail and photos): the panel below the header and above the footer, the document in the sandboxed frame loaded with the session cookie, scripts that did not run, no request to another host, the notices, photos and initials, long lists of recipients, the text fallback, the column on the left with the filters, Clear all (the search words, the filters and the address bar), the Unread button for the owner only, the tour, English and Chinese, light and dark, narrow width;
  - **a real Outlook, read only** (the cached mailbox store of 2,222 messages, into a scratch schema and a scratch attachment folder; nothing was written to Outlook or to the real index): `maillens check` with its new `layout` row; a complete sync: 1,774 messages with HTML and 448 without, 588 of them with pictures, 1,883 pictures found and saved and none failed (3 references of the HTML found no picture), 40,617 recipients of which 40,615 have an SMTP address; the layout pass took 3 minutes 19 seconds for 2,072 messages (about 10 per second); a second run with nothing new took 0.45 seconds; and all 1,774 real documents rendered without breaking a rule of `problemsIn` (2,035 pictures embedded, 212 remote pictures not loaded, 3 missing; 127 documents over 1 MB because of their pictures, the largest 9.8 MB);
  - **the real documents in Edge** (the same scratch data, served by the program itself with no sign-in, on this computer; counts only, and no mail was looked at): all 1,774 documents were opened on their own, so that the policy and the sandbox applied to each, and none failed or took longer than 0.74 seconds (median 0.13 s), with no console message and no page error; none of the 2,121 pictures that were embedded failed to draw (the 68 that were not drawn have no `src`: they are remote pictures, which are never loaded, and missing ones); 38 documents are wider than a window of 1,100 px and scroll sideways, and the tallest is 32,161 px; the first 40 results were opened in the viewer: none of the panels covered the header or the footer, no popup opened, 31 showed the layout and 9 the text (plain text mail);
  - the edited nginx configuration of the Dash application passes `nginx -t` (a syntax check on a scratch prefix; nginx was not reloaded).
- **Verified for 0.1.6 (2026-12-03):** the dark mail, "Open in Outlook" and the opening of attachments (see [docs/web.md](docs/web.md)):
  - `gofmt`, `go vet` and `go test ./...`: 473 tests pass and 53 are skipped without databases (the counts include the subtests); the PostgreSQL tests were not run again, because no SQL changed;
  - the dark version of a mail (`internal/mailhtml`): each of 5,832 text colours (a grid over the whole colour cube) keeps a contrast of at least 4.5 against the dark page, every background of that grid ends up dark (OKLab lightness at most 0.51) and every border can be seen, the hue of eight sample brand colours stays within 6 degrees, the colours that a style sheet, a `style` attribute, `bgcolor` and `<font color>` write (names, `#rgb`, `rgb()`, `hsl()`, system colours such as `windowtext`, gradients, `!important`; what is inside `url()`, strings and comments is left alone) are changed by what they are for, the table of hostile inputs of the renderer and its Go fuzzing (30 seconds, 632,329 runs, no finding) now run on the dark document as well, and a mail of 2.2 MB is written in 142 ms on the white page and 167 ms on the dark one;
  - the rules of the new calls, in the web tests: "Open in Outlook" (only the owner on the computer that runs the program: nobody signed in, another person, the owner at another computer, a request without the header of the page, from another site or marked cross-site, a message that does not exist or has no Outlook item, every kind of answer of Outlook, and the page without a sign-in) and the links for Office (who can make one, that a link is for one attachment, ends after ten minutes, ends with the account of the person it was made for, gives nothing for a wrong address, and only sends types that a browser never shows); a PDF is shown by the browser only when the file starts like one. Each of those protections was taken out in turn and a test failed;
  - **a real Outlook** (your running classic Outlook, one mail that was read already; no mail was read out or printed): the new `Show` opened it in a window, Outlook reported exactly one window that shows the item (a new one: 3 windows against 2 before), the window was closed again and the two windows of the person were not touched;
  - the page in Edge (Playwright, against a stand-in server with invented mail, 46 checks, English and Chinese, light and dark): the frame asks for the page of the theme, the buttons for the original colours and the dark ones, the switch of the theme while a mail is open, a plain text mail has no such button; the links for Office (the address scheme gets the whole address, and the request of Office, with no cookie, gets the file), the PDF in the viewer of the browser, the arrow that downloads; "Open in Outlook" and the message for a data file that is not open; no script error.
- **Verified for 0.1.7 (2026-12-03):** the copies of a mail that two stores hold (`maillens dedupe`, `sync.skip_duplicates`):
  - `gofmt`, `go vet` and `go test ./...`: 490 tests pass and 68 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 553 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - the rules, each taken out in turn so that a test failed (20 changes of the SQL, of the engine and of the safeguard; the guard of the sync against leaving out a stored message exists twice and was taken out in both places): the mailbox keeps its mail, and of two data files the one that was indexed first; two messages of one store are never copies of each other; a message without a Message-ID or a time of delivery is never matched; the time counts to the second and the subject to its first 255 characters; a copy goes only when the message that keeps the mail is read completely (its recipients, and in a data file its layout and attachments too); the removal takes away exactly the number the report counted; a sync leaves out only new items of a data file, indexes an item when it cannot ask, and counts what it left out;
  - `maillens.exe dedupe` against a scratch PostgreSQL with 125,000 invented messages (a mailbox and a data file, 12,000 copies): the report takes 0.7 s and the removal 0.9 s, a second removal finds nothing, 20,000 copies among 133,000 messages are refused by the safeguard until `-allow-mass-delete` is given (exit code 1), a running sync stops a removal but not a report, and the log gets one line of counts.
- **Verified for 0.1.8 (2026-12-03):** the sender of the mail you sent yourself (`maillens fixsenders` and the fill-in of the sync), the marks of the results and the viewer that makes room (see [docs/web.md](docs/web.md)):
  - `gofmt`, `go vet` and `go test ./...`: 510 tests pass and 87 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 592 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - **a real Outlook, read only** (the running classic Outlook; counts only: no name, address or text was printed or kept): in the Sent Items folder of the cached mailbox 126 of 138 items had no sender SMTP address (all 138 have the address type EX, and only 12 carry `PR_SENDER_SMTP_ADDRESS`), and the Exchange address of every one of those 126 was the account's own; the 2,089 items of the other folders all had the SMTP address, so the gap is in the account's own mail only. After the change, a complete scan of all 5 mail folders (2,228 items) gives every item a sender address (149 are the account's own, 126 of which had none before), and a first sync of that mailbox into a scratch schema (2 minutes 24 seconds; Outlook was only read) stored every message with its sender address and the account's address among the people of those 149. With the state that 0.1.7 leaves emulated (the sender address and the sender among the people taken away from those 149 messages in the scratch schema), a complete sync filled all 149 in without reading a mail (16 seconds: unchanged 2,228, sender addresses filled in 149), and with 126 of them emptied again `maillens fixsenders` found that all 126 have a name that the account's address has in the index, and changed them;
  - the rules, each taken out in turn so that a test failed (40 changes of the conversion of the rows, the plan, the engine, the SQL, the web layer and the command; the checks that are redundant by design were taken out in pairs): only the Exchange address of the account itself (compared without regard to case) gets the address of the account, never somebody else's and never in place of an SMTP address that the item has; a sender that the index knows is never replaced, by the sync, by a read that has none or by `fixsenders`; the sender joins the people of the message (who may see it) and nobody leaves; `fixsenders` changes only the messages with a name that the owner's address has in the index unless `-all` is given, shows without `-apply`, and changes exactly what its report counted (a message that it could not change stops it and nothing is changed); what the person is in a mail (sender, To, Cc, Bcc, or only named) is decided in that order, by address without regard to case, with the Bcc list read from the JSON and from the column that holds it;
  - `maillens.exe` built from this source against a scratch PostgreSQL: `maillens check` against the real Outlook shows the new row `own address: ok`; `maillens fixsenders` against a scratch PostgreSQL with 60,000 invented messages (bodies of about 1.5 KB, 6,666 without a sender address): the report takes 0.3 s, giving the address to the 532 messages with the owner's name 0.5 s and to the other 6,134 with `-all` 2.1 s, a second run finds nothing to change, and without `auth.owner_email` or `-as`, or with a text that is no address, it refuses (exit code 2);
  - the page in Edge (Playwright, against a stand-in server with invented mail, windows of 3840, 2560, 1920 and 1366 pixels, light and dark, English and Chinese): the search and the list move to the left while a message is open and back when it closes (at 2560 pixels by 410 pixels, and the list ends 140 pixels before the panel; at 1920 the page narrows to the room that is left, and touches the panel; at 1366 the panel covers the page as before), the marks are readable in both themes, and the user guide shows them.
- **Verified for 0.1.9 (2026-12-03):** the same mail twice in one store (`maillens dedupe` and `sync.skip_duplicates`):
  - `gofmt`, `go vet` and `go test ./...`: 531 tests pass and 96 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 622 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - **a real Outlook, read only** (the running classic Outlook; counts and facts only: no name, address or text was printed or kept): in the primary mailbox (5 mail folders, 2,228 items) 10 mails are in it twice, always the copy in Sent Items and a copy in another folder that arrived 0 to 81 seconds later, with the same Message-ID, subject and text in all 10 and another size in all 10 (11 other groups of items with the same sender, subject and minute but different Message-IDs have different texts in 10 of the 11, and are left alone). A first sync of that mailbox into a scratch schema with `sync.skip_duplicates` off indexed all 2,228 items (4 minutes 54 seconds; Outlook was only read); `maillens dedupe` found exactly those 10 as copies, all in the mailbox and all of the kind delivered twice, and removed them (2,218 left); a complete sync of that index with the setting on afterwards indexed nothing new and left the 10 out (34 seconds: unchanged 2,218, copies not indexed 10), so the removal stays; a first sync into another scratch schema with the setting on indexed 2,218 and left 10 out (5 minutes 31 seconds: both runs had other work going on on the computer, so the times say nothing about the cost of the comparison, which reads the text of the 20 items of those 10 pairs once more), and the two indexes hold exactly the same 2,218 messages, reached by two different ways (the order of the new items in the engine, and the window function of the SQL);
  - the rules, each taken out in turn so that a test failed (35 changes of the SQL and of the engine): what makes a mail the same (the Message-ID, the subject and the whole text; not the time and not the size), the order of the message that keeps it (the mailbox, then the one that arrived first, then the one that was indexed first), that a message that could not be read takes no part, that a copy goes only when the message that keeps the mail is read completely, that the people of a copy join the people of the message that stays, the numbers of the report (what goes, what is of the same store, what is held back, the near misses); in the sync: the question about the index (the rank, the item is not its own twin, a message that is not complete does not count, the subject, the text), the comparison of the text of a new item with the index and with the other new items, that an item whose text cannot be read is indexed, that a message that is stored already is never left out, and that the two ways of leaving out a copy are both counted;
  - `maillens.exe` built from this source against a scratch PostgreSQL: `maillens dedupe` against a scratch PostgreSQL with 60,000 invented messages (bodies of about 1.5 KB; a mailbox of 22,000 and a data file of 38,000: 12,000 copies of mailbox mails, 2,000 mails delivered twice into the mailbox and 3,000 into the data file): the report counts 17,000 copies (2,000 in the mailbox and 15,000 in the data file, 5,000 of them in the store of the message that keeps the mail) in 0.4 s; without `-allow-mass-delete` the safeguard refuses to remove 17,000 of the 60,000 messages; the removal takes 1.1 s and leaves 43,000 messages (every sent copy, no delivered one); a second run finds nothing; and the question of the sync for 1,000 items with their text takes 8 ms (an index scan on the Message-ID).
- **Not verified:** a scan for changes of the real `.pst`, and saving its attachments (the file was held by another process during the test, so Outlook skipped the store); the attachments of the whole real index of about 48,800 messages (measured only on the mailbox of about 2,250 messages and on samples); attaching to an Outlook that the user started (`GetActiveObject`; the tests use an Outlook that maillens starts); `serve` over days; the rule that leaves out hidden attachments (a test cannot create one: Outlook recomputes the flag). For 0.1.4: reading the recipient addresses of a real Exchange mailbox (the pure parts are unit tested; the COM part has the opt-in `TestOutlookRecipients` and the `recipients` row of `maillens check`, which need your Outlook), distribution lists (their members are not expanded), how long the recipients pass takes on the real index of about 48,800 messages, the real Dash application, Windows sign-on service and Redis, a real reverse proxy, the pages in browsers other than Edge, and with a real picture server. For 0.1.5: an **unread** mail (the mailbox used for the test had none: the read flag was read from real rows but never seen clear; mark a mail unread in Outlook and run `maillens check`, whose `layout` row counts the unread mail among the messages it reads), the layout pass over the large `.pst` on a share (only the cached mailbox was measured), the real nginx of the Dash application and its real photo files (the test used stand-ins), and mail that does not come from this mailbox. For 0.1.6: a file opened by **real Office** through `ms-excel:`, `ms-word:` and `ms-powerpoint:` (the side of the server is tested and the address schemes are registered on this computer, but no Office window was opened: whether Office takes the address, treats `ofv` as a read only copy, opens it in Protected View, and what the browser asks, depends on the Office and the security zones of the computer), the dark version of **real mail** (only invented mail was looked at in Edge, so how the odd mails of real life look, with black pictures on a transparent ground or a picture as a background, is not seen), whether opening an **unread** mail with the button marks it read in Outlook (the live test used a mail that was read already, so that the mailbox stayed as it was), and browsers other than Edge. For 0.1.7: the real index (nothing was run against it: `maillens dedupe` without `-apply` shows how many copies it holds and changes nothing), whether a copy that Outlook makes into a `.pst` keeps its Message-ID, time of delivery and subject (a move is known to keep the first two, see AGENTS.md; copying into a `.pst` was not tried), and a sync of a real Outlook with `sync.skip_duplicates` (the engine was run with a fake Outlook).
- **Not verified for 0.1.8:** `maillens fixsenders` on the real index (the SQL was run on a scratch server with a few rows; the time it takes for the 11,824 messages of the data file that the count of the owner showed is not measured: the search column of every changed message is made again), whether those messages are all the owner's (the report counts the ones with the owner's name and lists the other names for that reason), a sync that fills the sender in on a real mailbox as a whole run into a real index (the scan was seen on the real Outlook, with counts), an account that is not an Exchange account, and the marks and the layout on your own screen and scaling (they were looked at in Edge at the sizes above).
- **Not verified for 0.1.9:** `maillens dedupe` on the real index (nothing was run against it: the report shows how many mails are in the index twice, and in which stores; note that the repeats that 0.1.7 counted and left alone, one mail in two folders of one store with the same time, are copies now too, so a mail that was filed in two folders on purpose is one mail in the index), whether the mails that were delivered twice into the real data file have the same text in both messages (the rule needs the same text: in the mailbox all 10 pairs had it), the time of the first sync of a large `.pst` with `sync.skip_duplicates` (an item that has a twin by Message-ID and subject is read once more, to compare the text), and how a delivered copy that is left out looks to the person who reads it in Outlook (it stays there, and an unread one stays unread: the page does not show it).
- **Verified for 0.2.0 (2026-12-03):** the number of results, the number of pages and the jump to a page:
  - `gofmt`, `go vet` and `go test ./...`: 540 tests pass and 101 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 636 pass and 5 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - the SQL against that server: the total of every shape of the search (by relevance, by date, newest first) on the first page, a middle page, the last page, a page past the end and for a search that finds nothing; going through every page of a search with page sizes from 1 to more than there are results (every message once, every page says the same total); every filter; and the search in the scope of the owner, of three people, of somebody else and of nobody, so that a number never counts mail that is not theirs; a search by relevance that ranked only the newest matches says so (`5,000+`);
  - the rules, each taken out in turn so that a test failed (18 changes of the SQL and of the web layer): that the count has the scope and every filter of the search and the limit of a ranking, that the page says the total itself when it can and a statement counts only when it cannot, the figures of the response (a page that was served corrects the count; the pages are rounded up; a page past the end says how far the results reach) and the limit of the page number;
  - **the page in Edge** (Playwright, against a stand-in server with invented mail, windows of 1500, 760, 520 and 420 pixels, light and dark, English and Chinese): the line above the results says how many messages there are; the page buttons are above and below the list; typing a page number and pressing Enter or **Go** jumps to it (one request); a number that is too big goes to the last page, one below 1 to the first, a number with a fraction is rounded down, and an empty box or the number of the page that is open asks for nothing; an address with a page past the end shows the last page; one page shows no pager; a search by relevance that ranked 5,000 of 12,000 shows `5,000+` and 100 pages, and sorted by newest it shows all 12,000 and 240 pages; the buttons are disabled at the ends; no error in the console. This was looked at by hand: the script of the page has no automated test;
  - a layout fault of 0.1.8 that the check showed: on a page where no result has a role mark (nobody signed in, or an account without an address) the empty place of the mark took a cell of the grid and pushed the sender and the text out of their columns; it only exists now where other results of the page have a mark (looked at in Edge with the built program against a scratch schema: 130 invented messages, the real handler and the real SQL, in both languages; a test only checks that the rule is in the stylesheet);
  - the cost of the count, measured on a scratch PostgreSQL with 50,000 invented messages (bodies of about 1.5 KB; about the size of the real index): the statement that counts takes 5 to 15 ms (the newest mail: 15 ms the first time and 6 to 7 ms after that; the 15,012 matches of a common word by date: 8 ms; a person who may see a tenth of the mail: 6 ms, and 12 ms with a common word), so that a page of the newest mail with its number takes 12 to 25 ms in all, and a common word by date 22 ms; no statement is run for a search by relevance (its rows carry the number: its 77 ms are the ranking, as before), for the last page, for a search that finds nothing, or for a search that fits on a page (a rare word: 0.5 ms).
- **Not verified for 0.2.0:** the pages on the real index (nothing was run against it: the count is the same kind of statement as the counts that were measured, on invented data), the time of the count on an index much larger than the one measured, the page on your own screen and scaling (it was looked at in Edge at the sizes above only) and with a screen reader or only the keyboard (the box and the buttons are reached in the order of the page, and Enter in the box jumps).
- **Verified for 0.2.1 (2026-12-04):** the notice of unread mail (`hooks.unread_notify`, the `smtp` section, `maillens hook`):
  - `gofmt`, `go vet` and `go test ./...`: 604 tests pass and 112 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 710 pass and 6 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests. One test of a package that 0.2.1 does not touch, `TestADamagedCopyIsReplaced` of `internal/attach`, failed in one full run and in 2 of 6 repeated runs of it with "Access is denied" on a file rename (Windows holding the file for a moment), and passed in the full runs that give the counts above;
  - the SQL against that server: the unread mail of one folder of one store in the window of time (a mail that has waited exactly the time is in, one that is exactly as old as the longest age is out), oldest first, the limit, the start of the text counted in characters and not bytes, for the owner only; the decisions (one for each hook and message, the first one stays, another hook does not see them, they go with the message); the notices of the last hour counted by notice and not by mail; the lock between two sessions, and that a release frees it for the other sessions; the upgrade of a database of version 4 that holds mail (nothing is changed, nothing is scanned again, the notice finds the unread mail at once);
  - the mailer against a fake mail server (`internal/mailer/mailertest`): STARTTLS before the login and the mail, TLS from the first byte, PLAIN and LOGIN, no password over a connection that is not encrypted, no falling back to the clear when STARTTLS is not offered, errors that hold the phase and the code and nothing the server said, a refused login, a certificate that is not trusted, a line break in a header, the bare addresses in the headers, a server that never answers, a cancelled send, lines of dots and Chinese in the text;
  - the notice with a fake Outlook, a fake database and a fake mail server: a mail is told about once (also after a restart, and when the record could not be made), the window and its edges, mail that was read, moved or deleted meanwhile, the Inbox only (found, asked for again, followed when it is renamed), Outlook that is not running, the mail of its own addresses, twenty mails to a notice, the limit of an hour, the tries and giving up, two processes at once, a dry run, and that nothing of a mail reaches a log or an error;
  - the rules, each taken out in turn so that a test failed: 134 changes of the notice, the text of the notice, the SQL (and the upgrade of a database of version 4 to 5), the mailer, the settings and the command. The first round, of 132, caught 115; 6 of the others were mistakes of the script (code that did not compile) and 11 were real gaps: for 7 of them a test was added or sharpened (the cut of the address, what the notice shows of the text against what the database hands over, an Inbox that cannot be found again, the guard of a dry run, the reason a header is refused, the bare addresses in the headers, a lock that is released for other sessions), 3 were branches that could never be reached and were removed, and the dry run of the command was given no mail server at all; the second round caught every one;
  - `maillens.exe` built from this source (`.\scripts\build.ps1`) against a second, independent fake mail server (a small SMTP responder written for the purpose, in another language, on a local port): `hook -test` sends a mail that Python's e-mail parser reads (ASCII headers, the subject as encoded words, base64 text, English and Chinese, nothing of any mailbox in it); STARTTLS that is not offered, a refused connection and a login over a connection that is not encrypted are refused with their reason and without an address.
- **Not verified for 0.2.1:** a real mail server (nothing was sent to any real server: SMTP was tried against the fake ones only, and `maillens hook -test` is the first real try); the Inbox of your real Outlook and the read state of its mail (the opt-in, read only test `TestOutlookInboxAndReadStateOfTheRunningMailbox` compiles and passes `go vet`, and was **not run**: it needs your running Outlook, so whether the path of the Inbox is the path the index holds, and whether an unread mail really has the flag clear, which has never been seen in real data, is open until it is run); `maillens hook -dry-run` on the real index; `serve` with the notice on over days; an Outlook that `outlook.start_if_needed` started without a window (the notice cannot reach it); the time a notice takes on your real mail (it is estimated from the sync interval, not measured); and how the notice looks in your own mail client (it is plain text in UTF-8, as base64).
- **Verified for 0.2.2 (2026-12-04):** a login to a mail server on your own network that has no encryption (`smtp.security` `none` with a user and a password):
  - `gofmt`, `go vet` and `go test ./...`: 609 tests pass and 112 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 715 pass and 6 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - the mailer against the fake mail server (`internal/mailer/mailertest`): PLAIN and LOGIN without encryption to a server on this computer (the login is sent once, in clear text, and the mail is taken); to servers at private addresses, with a seam of the tests that gives the connection to the fake server the remote address it is meant to have (10.x, 172.20.x, 192.168.x, 100.100.x, fd12::, and an IPv4 address written as IPv6); a wrong password (refused, with the phase and the code, and neither the password nor what the server said); no password at all for a server at an address that is not private, for PLAIN and for LOGIN (a public IPv4 and IPv6 address, 172.32.x, 100.128.x, 11.x, a public IPv4 address written as IPv6, 0.0.0.0, a connection that has no network address): the server sees no login and takes no mail; a table of 17 addresses that are this computer or on a private network and 19 that are not, with both sides of every edge (172.15 and 172.32, 100.63 and 100.128, 192.167 and 192.169, 169.253 and 169.254); a login over an encrypted connection, which does not care where the server is; the settings (the security `none` with a login is valid for a host name, an address and `::1`; the user and the password still go together, and a word other than `starttls`, `tls` and `none` is still refused);
  - the rules, each taken out in turn so that a test failed: 66 changes of the mailer, the settings and the command, 17 of them new for this version (the address that decides, each kind of address that counts as private, the edges of 100.64.0.0/10, the IPv4 address written as IPv6, a connection that has no network address, both ways of logging in, the identity of PLAIN, the refusal that was taken out of the settings and must stay out, the hint for a server without STARTTLS); every one was caught. Three older changes had to be written again or dropped, because the code they changed was replaced or removed on purpose. The other 82 changes (of the notice, the text and the SQL) were not run again: nothing in those parts changed;
  - `maillens.exe` built from this source (`.\scripts\build.ps1`) against the independent fake mail server of 0.2.1 (a small SMTP responder in another language, now with a login), with the security `none` and a login: PLAIN when the server offers PLAIN and LOGIN, LOGIN when only LOGIN is offered (the mail is taken in both), a wrong password (the server answers 535, nothing is sent, the error holds the code only), a server that offers no login (the error says so before anything is sent), a server that asks for a login that is not set (the error holds the code 530); the password is in no output of the program.
- **Not verified for 0.2.2:** a real mail server (nothing was sent to any real server; the only contact with one was a read-only look at what it offers, its greeting and its answer to EHLO, with no login and no mail), so whether your server takes this login is tried with `maillens hook -test`; everything under "Not verified for 0.2.1" still holds. With `none` the password crosses your network in clear text: that is the price of a server without encryption, and the program sends it to a private address only.
- **Verified for 0.2.3 (2026-12-04):** a mail server that cannot be used no longer costs mails, and the first real run of the notice:
  - the first real run (the log of the owner's own `serve` from 14:58 to 16:10, and the owner's report, the same day): the notice of 0.2.1 found 3 real unread mails of the Inbox, matched them with the path of the Inbox that the index holds, and Outlook confirmed that they were still unread: so the path of the Inbox and the unread flag work on real mail, two of the points listed under "Not verified for 0.2.1". Then the mail server of the owner (no TLS, with a login) was refused for want of STARTTLS, and the three mails were given up within three minutes. With 0.2.2 (`smtp.security` `none` with the login) `maillens hook -test` sent a test mail, and after the records of the three given-up mails were deleted, a real notice about them arrived in the other mailbox (the owner's report);
  - `gofmt`, `go vet` and `go test ./...`: 619 tests pass and 112 are skipped without databases; with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`: a throw-away server of its own, on another port, never the real one) 725 pass and 6 are skipped (the opt-in tests that need a real Outlook); the counts include the subtests;
  - the notice with a fake Outlook, a fake database and a fake mail server: 12 kinds of failure of the server (nothing listens, nobody answers, STARTTLS is not offered, the greeting is refused, no login is offered, a temporary failure of the login, the sender or the recipient is refused, a temporary answer to the data, the connection breaks, the send is cancelled, an error that wraps one) use no try over ten checks, decide nothing and give nothing up, and the mail is told about once when the server is back; a mail older than the longest age is still never told about; a refusal of the text for good (a 5xx answer to the data), an error that nobody foresaw and a phase that is not known count and give the mail up after three tries; the tries of a mail survive a failure of the server in between; a login refused for good is tried once and then left alone for 30 minutes to the second (29 minutes 59 seconds: not asked, 30 minutes: asked), nothing is given up meanwhile, a mail that is read meanwhile is still recorded as read, and any other trouble is tried at every check; a trouble that does not change is warned about once and logged quietly at the checks in between, and warned about again when its text changes or when it begins again after a calm check;
  - the mailer against the fake mail server: a table of 23 pairs of phase and code with both sides of every edge (499 and 500, 599 and 600), eight real conversations that make the failures (nothing listens, nobody answers, the recipient is refused, the data is refused for good and for now, the login is refused, STARTTLS is not offered, no login is offered) and a send that is cancelled;
  - the rules, each taken out in turn so that a test failed: 156 changes of the notice (60), its text (13), the mailer (50), the settings (22) and the command (11), 32 of them new for this version (the use of the classification, the 30 minutes and their edges, what holds the server back, the text of the error, the log of a trouble that repeats, every phase of the classification and both sides of its edges); every one was caught. Three older changes had to be written again because the code they changed had been reworded or simplified, or now exists in two places, and the test of what reaches the log was widened for the second place. The 23 changes of the SQL were not run again: nothing in the store changed;
  - `maillens.exe` built from this source (`.\scripts\build.ps1`) against the independent fake mail server of 0.2.1, with the five login situations of 0.2.2 (the same results).
- **Not verified for 0.2.3:** the new rule against a real mail server that is down or refuses (only the fakes have been through it, a real relay was not stopped to see); the wait of 30 minutes after a refused login against a real server, and whether a server locks an account (not tried, and not to be tried); the opt-in test `TestOutlookInboxAndReadStateOfTheRunningMailbox` was not run (the first real run showed the same things from the log); `serve` with the notice on over days; the time a notice takes on real mail (it was not measured); and how the notice looks in your own mail client. What is listed under "Not verified for 0.2.1" and is not named above still holds.
- **Verified for 0.2.4 (2026-12-06):** the login of the mail server (`smtp.user`) is no longer left out of the notice like an address of the notice itself:
  - the cause was found in the owner's real index with a query that printed only the kind of sender and the outcome of each mail of two days (run by the owner in pgAdmin): of the nine mails, five had been told about, three had no decision and were read, and one, unread and in the Inbox, was from the login of the mail server and had been decided `skipped`; the log of the running program had a single line for it, `skipped=1`;
  - `gofmt`, `go vet` and `go test ./...`: 620 tests pass and 112 are skipped without databases (the counts include the subtests; the PostgreSQL tests were not run: nothing in the store changed); `.\scripts\build.ps1` builds `bin\maillens.exe`, which reports 0.2.4 (the tests were run on their own just before, so the build skipped them);
  - the rule, taken out in turn so that a test failed: with `smtp.user` put back into the list, the changed test of the list and the new `TestTheLoginOfTheMailServerIsNotLeftOut` (a login that is an address, one in capital letters, one with spaces around it, and one that is no address) both fail, and both pass without it; the earlier rounds of such changes were not run again, because only the list of the addresses that are left out changed;
  - a mail that was left out before this version keeps its decision (`skipped`) and is not told about afterwards: a mail with a decision is never a candidate again.
- **Not verified for 0.2.4:** a real notice about a real mail from the login of the mail server (the list was tested, and the notice has been through fakes and one real run before; the first real mail from the login that stays unread for 10 minutes shows it); whether the mail server rewrites the sender of a notice to the login, which would let a notice that is forwarded back through, with only the limit of 30 notices an hour to end such a loop (the owner's mail server and the other mailbox were not looked at). What is listed under "Not verified for 0.2.3" and older, and is not named above, still holds.
- **Verified for 0.2.5 (2026-12-13):** a key of the config file that this version does not know is ignored and named, not refused:
  - `gofmt`, `go vet` and `go test ./...` (without databases: the PostgreSQL and Outlook tests are skipped, nothing they cover was changed);
  - a key of a newer version and a misspelt key, at the top, inside a section and inside a hook, are listed as paths (`postgres.databse`, `hooks.unread_notify.also_to`), the keys it knows still apply (also a key in another case, as Go's JSON reader takes it), and a known key with a wrong value is still refused; the example file has no key the program does not know;
  - `gc`, `dedupe`, `fixsenders`, `hook -dry-run`, `sync`, `serve` and `run`, each started with such a file and a database that does not answer: each writes one warning with the keys to its log and goes on to the database; the rows of `check` (an `ok` row and a `WARN` row, and `FAILED` for a file that does not load);
  - 26 changes of the code (strict decoding, the list and its order, the look inside sections and lists, the case, the tag `-`, the path, the line and the rows of `check`, the warning, and the warning at each of the six places where a command opens its log), each taken in turn: every one made a test fail. One survived at first (`check` without its rows: `check` as a whole is not run by the tests, as it reads Outlook), so the loading of the file for `check` was moved into a function of its own with a test.
- **Not verified for 0.2.5:** `maillens check` as a whole with such a file (it also reads Outlook, so it was not run; its rows are tested by themselves); a real rollback. What is listed under "Not verified for 0.2.4" and older, and is not named above, still holds.
- **Verified for 0.2.7 (2026-12-16):** the Windows sign-in reads its result from the sign-on service with a key of MailLens (`auth.sso_key`): the tests of the client, the settings and `maillens check`; the client against a running sign-on service 0.1.3 with a Redis 5.0 (the result once, then "pending"; the log of the service names `maillens`). Not verified for 0.2.7: a Windows sign-in from a browser with the key.
- **Verified for 0.2.6 (2026-12-14):** the automatic update of `maillens serve` ([docs/auto_update.md](docs/auto_update.md), section 11): the code that comes from the other programs with its tests, the tests of the service under a launcher (its work starts only when a new program is accepted; a retired service lets the port go at once and still answers), the health route, the settings and `check -update`; a rehearsal with real programs against a scratch PostgreSQL and four clients that sent requests all the time: 0.2.6 to 0.2.7 with 2 ms between the old service giving up the port and the new one listening and no failed request (33,672 requests), a broken 0.2.8 taken back with 0.2.7 listening again 94 ms after it ended (the 4 requests that had reached the broken program failed) and not tried again, 16 of 16 checks; 22 changes of the new code each made a test fail (docs/auto_update.md, section 11); `scripts\release.ps1` with a test key (the manifest is the one the program checks); `gofmt`, `go vet` and `go test ./...`, also with a scratch PostgreSQL 18 (`MAILLENS_TEST_PG`).
- **Not verified for 0.2.6:** a real computer with Outlook and the sync on, the sign-in and Redis across a switch, a share as the release folder, a virus scanner of a server, a reverse proxy in front during a switch. What is listed under "Not verified for 0.2.5" and older, and is not named above, still holds.
- **Verified for 0.2.8 (2026-12-18):** `maillens copyindex` and a schema that an administrator made beforehand:
  - `gofmt`, `go vet` and `go test ./...`, also with a scratch PostgreSQL 18.7 (`MAILLENS_TEST_PG`): every table and sequence of a filled source (text with tabs, line breaks, backslashes and `\.`, a gap in the ids) is equal in the copy, row by row and with the search column; the copy is searched and a new message gets the next id of the source's sequence; each refusal (a target that holds a table, the same schema, no index, an older and a newer source, an unknown table, the same mailbox in another schema — also one from before the binding —, a running sync, a running notice, no right to create the schema or the tables, also in a schema made beforehand) and the warnings (a running maillens, a schema that cannot be looked into, also with the right to read its tables but not to use it); after an error in the middle nothing is left, not even the schema; the two checks of the numbers of rows reached through triggers that an event trigger puts on the new tables;
  - 32 changes of the new code taken in turn: 30 made a test fail; two did not, as expected: a read-write instead of a read-only snapshot (nothing writes) and the second look at the target inside the transaction (it only matters when two copies race);
  - the built `maillens.exe` against two scratch servers with an invented index of 19,998 messages (2.3 GB) and another mailbox in the target database: the report changes nothing and warns of a running maillens; a copy killed after 6 seconds leaves no schema and no session; the copy took 4 minutes 24 seconds (progress every 15 seconds) and every table and sequence is equal; `status`, `search` and `migrate` work on the copy; a second copy, and the copy of a "test database refreshed from production" (the same mailbox as the target database's other index), are refused; the other index is unchanged; the log has the counts and no text of a mail.
- **Not verified for 0.2.8:** a copy between the real servers, and the time it takes there (the invented index spent most of its time on the search column and its index on the target); a source behind a slow network. What is listed under "Not verified for 0.2.6" and older, and is not named above, still holds.
- **Verified for 0.2.9 (2026-12-18):** several mailboxes on one page ([docs/mailboxes.md](docs/mailboxes.md)):
  - `gofmt`, `go vet` and `go test ./...`, also with a scratch PostgreSQL 18.7: the register (the number and the mode stay when a mailbox registers again, no number of the identity is used up, the owner changes the mode, an unknown mailbox), the search of three mailboxes for the owner of each, a person, somebody else and nobody, in both orders and with words (a mail in two mailboxes once, from the person's own mailbox or else the lower number, and a copy the person may not see in the first mailbox hides nothing), the read state only for the owner, a message only inside the scope (another mailbox, a mailbox that is not there, an id without its mailbox, a scope without mailboxes), the status of the owner of each mailbox, the folders, pages and totals across mailboxes, an old index left off; the access rules per mailbox; the page with the real reader and the real sign-in: labels, the mode that only its owner may change (and only from the script of the page), the owner-only parts of a message following its mailbox, the attachment of each message from the folder of its own mailbox, the status and its cache per owner, Open in Outlook only for the mailbox of the process;
  - 39 changes of the new code taken in turn: 32 made a test fail; 7 did not, each because a second check stays (the read state is cut in the statement and again in Go, a scope that lets nothing through also says FALSE in the query, a request from another site is refused by the guard of the sign-in already, Open in Outlook checks the owner and the mailbox);
  - the speed with 50,000 and 20,000 invented messages: 12 to 75 ms a page against 5 to 30 ms for one mailbox, after the statement was changed so that the indexes are merged and every row of a page is one lookup (it had sorted all messages: 330 ms);
  - the built `maillens.exe` against a scratch PostgreSQL, a table of invented accounts and a stand-in of the Dash API, with two `serve`: a page with a sign-in for a shared mailbox and a "personal computer" without one for a private mailbox (19 of 19 checks, three runs): both registered with their names and modes, each person sees what the rules say, the owner switches their mailbox to shared and back and the others see it, the attachments of each mailbox come from its folder, the status of each owner, `maillens status` shows the register, the page without a sign-in shows its own mailbox only, the log holds no subject; the page in Edge (the labels of the results, the choice in the status dialog).
- **Not verified for 0.2.9:** the real servers, the real accounts and a Windows sign-in on such a page; an attachment folder on a share of another computer (the test used local folders); the time a search takes on the real indexes. What is listed under "Not verified for 0.2.8" and older, and is not named above, still holds.
- **Verified for 0.3.0 (2026-12-18):** single shared mails ([docs/mailboxes.md](docs/mailboxes.md), section 5):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18.7: the condition of a scope with keys of shares; a mail shared with one person, with somebody else, with everybody (an account without an address included), in a private and in a shared mailbox, seen by the people it is shared with only and without the read state of the owner, by date and by relevance, in counts and folders; the marks for the owner and the others; a mail in two mailboxes with a share (shown once, from the mailbox that comes first); a share only by the owner of the mailbox of every message of a request, whole or not at all, with keys that are keys; a share taken back from one person and from everybody; a share goes with its message, and `dedupe` moves the shares of a copy to the message that keeps the mail; an index without the table of the shares is shown and refuses shares; the access rules with keys; the people found by name, address or code among active accounts; the page with the real reader and the real sign-in: the controls only for an owner whose index holds shares, every refusal (nobody, no header, another site, somebody who owns nothing, the mail of another owner, no messages, nobody to share with, not an address, an address without an active account, which is named, a switched-off account), the shared mail for the person it is shared with (with its attachment), the list of shares, the people for the dialog (the owner not among them), the counts that follow a share at once, the log without addresses or subjects;
  - 42 changes of the new code taken in turn: 40 made a test fail (three had first been written so that they did not compile, three had first survived and got a test); 2 did not, as expected: the check of the header of the page in the handler (the guard of the sign-in checks it too) and an error check of a statement that cannot fail;
  - the speed with three mailboxes of 70,000 invented messages: 4 to 43 ms a page with shares (1,000 with everybody, 5,000 in one mailbox), 2 to 15 ms without;
  - the built `maillens.exe` against a scratch PostgreSQL, a table of invented accounts and a stand-in of the Dash API, with a page with a sign-in and a "personal computer" whose index starts at the version of an older maillens (35 of 35 checks, four runs): the older index is shown and refuses shares with a reason, the 0.3.0 of the "personal computer" migrates it and the page offers shares within 30 seconds, then every step of a share as above through the page, its attachment from the folder of the personal mailbox, the count of the status, the list of shares, taking back; the page in Edge, light and dark (selection, the dialog with a person found and chosen, the marks, a shared message for both sides, the list of shares).
  - Found and fixed on the way (0.2.9): `copyindex` read the register of the target database (`maillens_registry`, which has a table `mailbox` too) as an index and failed; it now looks only at a `mailbox` table with the column `mailbox_key`. `scripts\build.ps1` runs the PostgreSQL tests one package at a time, as three packages share the register of the scratch database.
- **Not verified for 0.3.0:** the real servers and accounts, a Windows sign-in on the page, the people search on the real account table (it reads the whole table at every look-up: a few thousand rows were assumed), a share from the page of one computer seen by the page of another computer beyond the 30 seconds of its register cache. What is listed under "Not verified for 0.2.9" and older, and is not named above, still holds.
- **Verified for 0.3.1 (2026-12-18):** a whole mailbox shared and the page **My shares** ([docs/mailboxes.md](docs/mailboxes.md), section 6):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18.7: a private mailbox shared whole with one person, who sees all of it and the mail that arrives later, in searches, counts and folders, without its read state and its Bcc list, and nobody else does; the reader may not see the state of the index, share a mail or the mailbox on, or change its mode; the owner of another mailbox may not share it; bad keys, the key of everybody, 50 people at most (the 51st changes nothing); taken back from one person at once and from everybody; a mailbox whose index an older maillens left at version 5 is shared whole all the same; a register of an older maillens gets the table at the first share, and a mailbox that leaves the register takes its people along; the lists of shares by key, text and part, the counts by person (everybody first), what is shared with a person (never whom else it is shared with), everything of a person taken back at once (never the shares of another owner); the page and its interface with the real reader and the real sign-in: every refusal (nobody, no header, another site, somebody who owns nothing, the owner of another mailbox, herself, everybody, an address without an active account, a switched-off account, a bad part of a list), the labels and the count of the reader that follow at once, the attachment for the reader, the overview for the owner and the reader, the link on the search page for an owner and for anybody else, a page of one mailbox without any of it, the log without addresses;
  - 37 changes of the new code taken in turn: 35 made a test fail (two had first been written wrongly, three first survived and got a test: the whole mailbox of an older index, everybody first in the counts, the cache key of a reader); 2 did not, as expected, each because a second check stays (the key of everybody refused again by the register and the page, the counter of the caches beside a key that changes anyway);
  - the built `maillens.exe` against a scratch PostgreSQL, a table of invented accounts and a stand-in of the Dash API, with a page with a sign-in and a "personal computer" (46 of 46 checks, three runs): every step above through the page, the mail that arrives later, a mail in both mailboxes shown once, what is shared with everybody that stays when the whole mailbox is taken back; in Edge, light and dark, Chinese and English: the page of the shares of an owner, the dialog with a person found, the list filtered by a person and a share taken back from it, a reader taken back with the × of the chip, the mode changed there, the page of a person who owns nothing and a subject that opens the mail on the search page, no error in the pages.
- **Not verified for 0.3.1:** the real servers and accounts; a page of 0.3.0 and one of 0.3.1 on the same database (the older page shows the people of a whole mailbox nothing of it). What is listed under "Not verified for 0.3.0" and older, and is not named above, still holds.
- **Verified for 0.3.2 (2026-12-18):** the client ([docs/client.md](docs/client.md)):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18.7: the engine syncing through the interface of the page with an Outlook of a JSON file (two runs: new, changed and deleted mail, recipients, HTML, an attachment uploaded once and found again by its MD5), the lock as a lease (a second client waits, a write without the lease and the lease of another person's index are refused, a lease that runs out ends and the next lock takes over at once), a mailbox that is not the one of the index, a message that is gone; the sign-in (a session traded for a token only with the header of a client; nobody, somebody not allowed, a made-up, revoked, unused-for-too-long token, an account that is off or has no address, clients off); the set up (bad modes and places, a folder for the pages only as a share, the mode changed, the owner and the computer in the register); uploads (only under the lease, only the file the uid names, the limit); the program of the page with its SHA-256; the app (sign-in with a password and with Windows, refusals in the language of the window, the token kept with DPAPI, the session ended, the set up, the stores asked of Outlook, the start with Windows on and off, sync now, a token the page takes back, sign-out); the page of the window (the secret, the header, the Host); the update (only to a newer version, a program of another version, SHA-256 or length refused and left nowhere, the swap, the clean up);
  - 36 changes of the new code taken in turn: 33 made a test fail (nine had first been written so that they did not compile, two first survived and got a test or a corrected test: an account without an address, the Host of the page of the window); 3 did not, as expected: a second check of the size of an upload, a second check of a download that was cut off, and an upload of a file the page holds already (it only costs time);
  - the built programs (a test build that reads Outlook from a JSON file) against a scratch PostgreSQL, a table of invented accounts and a stand-in of the Dash API: a page with clients, and the client started with `client -ui-only` and driven in Edge (23 of 23 checks, three runs): the window at the sign-in with the page of `config\client.json`, a wrong password, somebody not allowed, the set up with the name of the Outlook mailbox and its data files, the sync (the schema made and registered as the person's, private, the attachment uploaded and downloaded from the page, nobody else sees it), sync now, the settings, English and Chinese, the page restarted at 0.3.3 and the client following it (downloaded, checked, swapped, started again, the register says 0.3.3), sign-out (the token taken back, the start with Windows off; a test entry of the registry was used), no subject or token in a log; the real WebView2 window opened by a double click without a config file, the icon of the notification area, a second start that ends at once.
- **Not verified for 0.3.2:** the real servers, nginx in front of the interface, a real Outlook through the client (the engine is the one of `sync`, which was), the Windows sign-in from the client, the client on another computer and on Windows 10, an update when the folder of the program cannot be written, a person using the icon of the notification area (its menu was not driven by a test). What is listed under "Not verified for 0.3.1" and older, and is not named above, still holds.
- **Verified for 0.3.3 (2026-12-19):** the notice of unread mail of the client and the look of its window ([docs/client.md](docs/client.md)):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18.7: the hook with a relay (the mails go by number and no text is read; a failure of the server uses no try, one that is not the server's is the mail's, a refused login holds the server back), every check told to the window; `DueByID` (unread, undecided, any folder, the owner only); through the page: the lease of the notice and the one of the sync open nothing of each other, a second lock waits, the hook and the limit of 20 are the page's, a notice written by the page from its index (a mail read meanwhile, decided already or of another schema is left out; the mail of `smtp.from` and of the address of the notice is recorded as skipped), a refused login and a refused text reach the client as such, at most 30 notices an hour, the test mails (at most 5 an hour), a page without a mail server; the client: the checks of the settings, the password of the mail server kept with DPAPI and only for the same server and user (the window cannot claim one), defaults for settings of 0.3.2, the notice sent by the page and by its own mail server (a fake one with a login), the notice ending with the sync when the page takes the sign-in back and at the sign-out, the look kept and put on the page before its script runs;
  - 57 changes of the new code taken in turn: 56 made a test fail (two had first been written so that they did not compile; one first survived and changed the code: the window kept saying that the notice ran after the sync had ended by itself, now the notice is cleared then, and a test checks it); 1 did not, as expected: a second limit of the characters of the text, which the database applies again;
  - the built programs (a test build that reads Outlook from a JSON file) against a scratch PostgreSQL, a table of invented accounts, a stand-in of the Dash API and a stand-in of a mail server, the client driven in Edge (22 of 22 checks, three runs): the notice off at first, the test mail through the page, a wrong address said next to its button, the notice sent by the page about the one mail that stayed unread (not the old, read or young ones) and recorded once, the line of the notice in the window; then sent by the computer itself through a mail server with a login (a wrong password said with the answer of the server, the test mail, the next notice about the new mail only), the password kept encrypted and never shown again; the dark theme and larger text, kept across a reload, A− stopping at the smallest size, English; no error in the page; no subject, text, token, password or address of the notice in a log.
- **Not verified for 0.3.3:** the real servers and their mail server (the stand-ins of the tests take every mail), a real Outlook asked by the notice of the client, the new buttons in the real WebView2 window (the page is the one checked in Edge), a 0.3.3 client against a page that still runs 0.3.2 (the window then names the version the notice needs). What is listed under "Not verified for 0.3.2" and older, and is not named above, still holds.
- **Verified for 0.3.4 (2026-12-20):** every kind of item is read, and every unread one is told about ([docs/adr](docs/adr/README.md)):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18: a row of every message class, the time, the pattern and the place of a meeting, the repair of the text of a report, a room that is no Bcc, one complete scan after the rule changed and only one (directly and through the page), migration 7, a notice whoever sent the mail, only the notice that comes back left out, mail that a relay did not list not counted as told about;
  - the running Outlook 16.0 (Chinese user interface, read only, counts only): 5 folders hold 2,555 items and the scan reads 2,555 rows (2,270 before); all 285 meeting items (requests, cancellations, answers, forward notices) were read with text, recipients and a time that agrees with the local time Outlook gives, none failed; invented items of twenty kinds (reports, a recall, task requests, a share, a post, a document, a contact and others) opened from `.msg` files were all read;
  - an upgrade with the built programs, that mailbox synced into a scratch database: 0.3.3, then the migration, 0.3.3 once more on the migrated schema, then the first run of 0.3.4 scanned the 5 folders completely and added 283 items (2 more were copies of the same item), deleted nothing, failed at nothing and took 55 seconds; the second run looked for changes only and took less than a second;
  - 38 changes of the new code taken in turn: 35 made a test fail; 2 did not and showed checks that were superfluous, which were removed; 1 did not, as expected (a value that the answer of the page overwrites at once).
- **Not verified for 0.3.4:** a real report or receipt (the mailbox holds none; their objects were tried with `.msg` files, the broken text only in a unit test), a real recall, task request or share; a notice about a real unread meeting request (nothing in the Inbox was unread); the upgrade of the real servers and clients; a large `.pst` with such items. What is listed under "Not verified for 0.3.3" and older, and is not named above, still holds.
- **Verified for 0.3.5 (2026-12-21):** the client looks for a new version every few minutes, as set, and 0 switches the automatic update off ([docs/adr/0003](docs/adr/0003-when-the-client-updates-itself.md)):
  - `gofmt`, `go vet` and `go test -p 1 ./...` with a scratch PostgreSQL 18: the default for new settings and for those of 0.3.4, 0 kept as 0, numbers out of the limits, the look again and again and its time, a page that is away said in the window and logged once, the update put in place after a run; with 0 no look and no download, a look by hand that waits for the person before and after the set up, a newer and an older page meanwhile; switched off and on; another time counted from the last look; a download that fails tried again and logged once;
  - the built programs (a test build that reads Outlook from a JSON file), a page with the interface of `maillens serve` on a scratch PostgreSQL, the client driven in Edge (24 of 24 checks, with the last code once more): the section of the settings in both languages and themes, an empty number refused, 0 saved and nothing looked for, **Check now**, a sync that does not put the new program in place, **Restart now**, the new program running with the 0 kept; a client with 1 minute that updated itself 2 minutes after the page (the sync ran once a minute); a client of 0.3.4 that updated itself to 0.3.5 and then had 10 minutes;
  - 26 changes of the new code taken in turn: all make a test fail (5 did not at first and got a test; one more check was superfluous and was removed).
- **Not verified for 0.3.5:** the real page and a real client with it, the section of the settings in the real WebView2 window (the page is the one checked in Edge). What is listed under "Not verified for 0.3.4" and older, and is not named above, still holds.
- **Verified for 0.3.6 (2026-12-27):** the requests to the Dash application are signed with a program key ([docs/adr/0005](docs/adr/0005-program-key.md)): `go vet` and `go test ./...` without a PostgreSQL; the refusals of a key, `maillens check` with a right and a wrong key, and the settings with a key, with the salt and with neither, against stand-ins.
- **Not verified for 0.3.6:** the real API and a real key, the page on s3.

## Requirements

- Windows with **classic** Outlook (Microsoft 365 Apps, or Outlook 2016 and newer). The "new Outlook" has no COM interface and cannot be read.
- maillens must be started at the **same privilege level as Outlook**: from a normal terminal, not "Run as administrator".
- PostgreSQL 12 or newer (tested with 16.4 and 18.7), and a database with a user that may create a schema in it.
- To build: Go 1.27.

## Setup

1. Create the database, once (pgAdmin, or `psql` from the `bin` folder of PostgreSQL):

   ```sql
   CREATE ROLE maillens LOGIN PASSWORD '<choose a password>';
   CREATE DATABASE maillens OWNER maillens;
   ```

2. Configuration: copy `config\maillens.example.json` to `config\maillens.json` and edit it. Give the password in `postgres.password`, or in the environment variable `MAILLENS_PG_PASSWORD`. To save the attachments set `attachments.dir` to a folder with room (an index of 50 GB of mail can have 20 to 35 GB of attachments; the same file is kept once). The file is ignored by git. **One schema holds one mailbox**: give every mailbox its own `postgres.schema` (see "One schema, one mailbox").
3. Build: `.\scripts\build.ps1` (runs `go vet` and `go test`, then builds `bin\maillens.exe`).
4. In a **normal** terminal, with Outlook running: `bin\maillens.exe check`. With `-v` it lists the stores and folders that would be indexed. It prints counts and timings, never mail text.
5. First test: `bin\maillens.exe sync -limit 200`, then `bin\maillens.exe search <word>`.
6. Full sync: `bin\maillens.exe sync`. For a large mailbox this takes hours. It can be stopped with Ctrl+C and continued later (it carries on with what is missing), the newest mail comes first, the text of a message is searchable before its attachments are saved, and `sync.pause_ms` slows it down to keep Outlook responsive.
7. Daily use: `bin\maillens.exe serve` serves the search page **and keeps the index up to date** in a thread of its own, every `sync.interval_minutes`; the page shows what the thread is doing. To start it at log on, create a task in the Task Scheduler with the trigger "At log on", "Run only when user is logged on", and **without** "Run with highest privileges". With `outlook.start_if_needed` maillens starts Outlook itself (without a window) when it is not running, keeps it for as long as `serve` runs, and ends it with `serve`.

Open `http://127.0.0.1:8765/` (or the address in `web.listen`). To let other people open the page, set `web.base_path`, a reverse proxy and the `auth` section: [docs/web.md](docs/web.md).

## Deploying to another machine

`.\scripts\release.ps1` builds (and tests, unless `-SkipTests`) and packs `release\maillens-<version>-windows-amd64\` and a zip of it with `maillens.exe`, `config\maillens.example.json`, this README, `docs\` (without the logo options that were not chosen, `docs\logo-alternatives.md` and `docs\logo-alternatives\`, which stay in the repository), and `BUILDINFO.txt` (version, commit, date, SHA256), plus `release\SHA256SUMS.txt`. The folder `release\` is ignored by git. It never copies `config\maillens.json` (the password is in it); it stops if the package would hold a password, a log or a data file, or those logo options.

On the other machine: copy the folder (or unpack the zip), copy `config\maillens.example.json` to `config\maillens.json`, set `postgres.host` (the machine that runs PostgreSQL), the password, **a schema of its own for that mailbox**, and `attachments.dir` if it saves attachments; then `maillens.exe check` and `maillens.exe serve` from a normal terminal. A machine that only searches runs `maillens.exe serve -no-sync` (or `sync.background: false`).

## Upgrading from 0.3.4

1. Replace `maillens.exe` on the page; nothing is migrated. A client of 0.3.4 still looks once an hour, so it follows within an hour and one sync, or at once when it is quit and started again.
2. From then on a client looks for a new version **every 10 minutes** (Settings, "Updates"). **0 switches the automatic update off**: it then looks only with "Check now" and changes only with "Restart now" ([docs/client.md](docs/client.md), [docs/adr/0003](docs/adr/0003-when-the-client-updates-itself.md)).
3. Going back to 0.3.4 keeps the settings; a client of 0.3.4 that saves them drops the number of minutes, and the next update starts with 10 again.

## Upgrading from 0.3.3

1. Replace `maillens.exe` on the page first; the clients follow it by themselves. The index is migrated at the first start (schema version 7: one column of `scan_state`).
2. **Every kind of item is read now**, not only mail: meeting requests, cancellations and answers, reports (not delivered, read), recalls, task requests, calendar shares and documents in mail folders ([docs/adr/0001](docs/adr/0001-which-items-and-folders-are-read.md)). The first run scans every folder completely and reads the items that were left out so far; it takes as long as a daily complete scan and the reading of those items. What is of no use is deleted in Outlook, and the index follows. The folders that are not read stay the same.
3. The items of a `.pst` that is not open in Outlook any more cannot be read afterwards: open it once in Outlook and let a sync finish.
4. The text of a meeting begins with "When 时间" and "Where 地点", so that the search and the notice know them. A meeting is shown as text.
5. **The notice tells about every unread item of the Inbox**, whoever sent it ([docs/adr/0002](docs/adr/0002-every-unread-mail-is-told-about.md)). More notices can come than before: from programs that send through the address of `smtp.from`, and for answers to your meeting requests. Items that arrived earlier than `max_age_minutes` ago are not told about, so the upgrade sends no backlog.

## Upgrading from 0.3.2

1. Replace `maillens.exe` on the page first; the clients follow it by themselves (they take the program of their page). No index or register is migrated: the notice of a client uses the table `hook_notice` that every index has since 0.2.1.
2. **The notice of unread mail of the client** ([docs/client.md](docs/client.md)): in the settings of the window, as in `hooks.unread_notify`, sent by the client through a mail server it is given, or by the page. The page sends the notices of its clients through its own `smtp` section when `clients.notices` is on (the default) and that section is complete; a page whose `smtp` serves only its own notice and that shall not send for clients sets `clients.notices` to `false`. The log at the start says whether the page sends them.
3. A person who had the notice in a maillens with a config file and moved to the client switches it on again in the window: the client does not read the old config file.
4. **The look of the window:** the size of the text (A− / A+) and the light or dark theme, next to the language.

## Upgrading from 0.3.1

1. Replace `maillens.exe` (with `update.enabled` the release does it). No index is migrated; the register gets the table `client` (register version 3) at the first start.
2. **The client** ([docs/client.md](docs/client.md)): people can sync their own mailbox into the database without a config file and without a database password. On the page that they sync through: set `clients.enabled`, `clients.allowed` (their employee codes) and `clients.attachments_dir`, and let the reverse proxy take requests of `clients.max_upload_mb` (nginx: `client_max_body_size 110m;`). Hand them a folder with `maillens.exe` and `config\client.json` (from `config\client.example.json`, with the address of the page), without `config\maillens.json`: a double click opens the window.
3. A page without the `clients` section changes nothing.

## Upgrading from 0.3.0

1. Replace `maillens.exe` on the computer of the page (with `update.enabled` the release does it). The index is not migrated. The register gets the table `mailbox_reader` (register version 2) at the first start, or at the first share of a whole mailbox.
2. **Sharing a whole mailbox.** The owner shares all of a mailbox, the mail that arrives later as well, with named people on the new page **My shares** (the button below the search): [docs/mailboxes.md](docs/mailboxes.md), section 6. Only the page needs 0.3.1: the maillens that syncs the mailbox may be older.
3. **My shares** is a page now instead of a dialog: whole mailboxes, single mails by person with a filter, and what others share with you (**Shared with me**, for everybody).
4. A page of 0.3.0 on the same database does not know the people of a whole mailbox: update every page.

## Upgrading from 0.2.9

1. Replace `maillens.exe` (with `update.enabled` the release does it). The index is migrated at the first start (schema version 6: the table `share`, empty); nothing else changes in it.
2. **Sharing single mails.** On a page of a register the owner of a mailbox can share single messages with named people or with everybody who signs in: select results (or open a message) and **Share…**; **My shares** lists and takes back what is shared. In a private mailbox that is the only way anybody else sees a mail. [docs/mailboxes.md](docs/mailboxes.md), section 5.
3. A mailbox is shared only when the maillens that syncs it runs 0.3.0 (its index then has the table): update every maillens on the database.
4. `maillens copyindex` copies an index of its own schema version only: before copying an index that an older maillens made, run `maillens migrate` with the settings of the source.

## Upgrading from 0.2.8

1. Replace `maillens.exe` (with `update.enabled` the release does it). There is no migration of the index. At its first start every `serve` and `sync` creates the register of its database (`maillens_registry`, the database user needs the CREATE privilege on the database) and registers its mailbox.
2. **Several mailboxes on one page.** A page with a sign-in now shows every mailbox of the register of its database, each person seeing what the owner and the mode of each mailbox allow: [docs/mailboxes.md](docs/mailboxes.md). A mailbox is registered `shared` unless `mailbox.mode` says `private`, which is what every earlier version did; set `"mailbox": {"mode": "private"}` before the first start of a personal mailbox that others must not see.
3. The ids of the messages on such a page carry the number of their mailbox: an old link to a message no longer opens it.

## Upgrading from 0.2.7

1. Replace `maillens.exe` (with `update.enabled` the release does it). There is no migration and no new setting.
2. **New: `maillens copyindex`** copies a whole index into another database or schema, for example from a test database into a production database under a schema name of its own; see "Moving an index to another database or schema".
3. A schema that an administrator made beforehand for a database user without the CREATE privilege on the database is now used as it is: before, `migrate`, `sync` and `serve` tried to create it again and PostgreSQL refused.

## Upgrading from 0.2.5

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new: the `update` section is optional and off by default.
2. **The automatic update.** This is the last version that has to be installed by hand on a computer that turns it on: fill the `update` section of `config\maillens.json` (`enabled`, `release_dir`, `hmac_key`) and restart once; from then on `serve` installs the releases that are published in that folder without stopping the page. See [docs/auto_update.md](docs/auto_update.md).
3. `maillens check -update` is the check without Outlook that a new program has to pass; `<web.base_path>/api/health` answers the status and the version without a sign-in.

## Upgrading from 0.2.2

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new.
2. **A mail server that cannot be used no longer costs mails.** Until 0.2.2 a mail whose notice failed 3 times was given up for good, whatever the reason: a relay that was down for three minutes, or a setting that was wrong, lost the mails of that time and nothing brought them back. Now only a refusal of the text by the server itself counts. Failures of the connection, the security, the greeting, the login, the sender or the recipient, and temporary answers, use no try: the notice is tried again every minute for as long as the mail is younger than `hooks.unread_notify.max_age_minutes`, and the mail is told about when the server takes a notice again. A login that the server refused for good is tried again only every 30 minutes (a wrong password tried every minute could lock the account).
3. The log no longer repeats the same warning at every check while the server stays down: it warns when the trouble begins and when its text changes.
4. Mails that 0.2.2 or older gave up are still given up (they are recorded as `failed`). To have them told about, delete those records, for example `DELETE FROM maillens.hook_notice WHERE hook = 'unread_notify' AND outcome = 'failed';` (use the name of your schema): the next check tells about the ones that are still unread and younger than `max_age_minutes`.

## Upgrading from 0.2.1

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new.
2. **A mail server on your own network that has no encryption can be used with a login now.** 0.2.1 refused `smtp.security` `none` together with a user and a password. Now it works: PLAIN or LOGIN is sent in clear text, but only when the address that the program really connected to is this computer or on a private network (10.x, 172.16 to 172.31, 192.168.x, 100.64.0.0/10, link local, loopback). A server at a public address gets no password, whatever name `smtp.host` holds, and the error says that the password was not sent. `starttls` and `tls` are as before (the password goes over the encrypted connection), and a server that does not offer STARTTLS is never used in the clear unless you say `none`; the error for it now says what to set (see "The notice of unread mail").
3. If the notice failed before with "the server does not offer STARTTLS", set `smtp.security` to `none` (keep the user and the password if the server asks for a login), try `maillens hook -test`, and restart `serve`. A mail that the notice gave up on (three failures) is not told about again, and a mail that is older than `max_age_minutes` when the new build runs is not told about at all: the notice never sends a backlog (see "The notice of unread mail").

## Upgrading from 0.2.0

1. Stop `maillens serve`, replace `maillens.exe` and start it. The first start applies migration 5 (a sequence and a table; no message is changed and nothing is scanned again). The configuration needs nothing new: the notice of unread mail is **off** until you switch it on.
2. New: **the notice of unread mail** (see "The notice of unread mail"). With `hooks.unread_notify` switched on, `serve` lists the mail of your Inbox that is still unread 10 minutes after it arrived in a mail to another address, through an SMTP server that you name. **That lets the sender, the time, the subject and the start of the text of those mails leave this computer**, to that one address only (see "Privacy and security"); nothing of it happens unless you switch it on. To try it: fill in `smtp` and `hooks.unread_notify` in `config\maillens.json` (the example file shows every key), run `maillens hook -test` (a test mail, with nothing of yours in it) and `maillens hook -dry-run` (one check, counts only, nothing sent), then set `enabled` to `true` and restart `serve`.
3. A new command, `maillens hook`, and a new opt-in test, `TestOutlookInboxAndReadStateOfTheRunningMailbox` (see "Development"), which looks at the Inbox of your running Outlook and at the read state of its newest mail (read only, counts only) and is worth running once.

## Upgrading from 0.1.9

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new.
2. The search page now says how many messages a search found, has page buttons above and below the results (**First**, **Previous**, **Next**, **Last**) and a box with the number of the page and of the pages, where a page number can be typed (see "Searching"). `GET /api/search` answers with two more fields, `total` and `pages`; a script of your own that reads it keeps working. The page number in the address may now be as high as 20,000 (it was 1,000), and an address with a page past the end shows the last page there is instead of an empty page. A small fault of 0.1.8 is gone too: on a page where no result has a role mark the sender and the text were pushed out of their columns.

## Upgrading from 0.1.8

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new: `sync.skip_duplicates` is on by default.
2. **A mail that you sent to a group that you belong to is in the index twice**: in Sent Items, and in the folder it was delivered to (see "The same mail twice"). `maillens dedupe` now finds those as well, and the mail that was filed in two folders of one store. **That deletes rows from the index, so look first:** `maillens dedupe` only shows the numbers (the line "of them are in the store of the message that keeps the mail" is the new kind); back up the database (for example `pg_dump -h <host> -U <user> -n <schema> -Fc -f maillens.dump <database>`); then run `maillens dedupe -apply` (a sync that is running stops it: try again later), and `maillens gc` (or wait for `serve`) for the attachment files that only the copies used.
3. From now on a sync does not index the second copy of a mail either, in the mailbox as in a data file: it reads the text of the few new items that have a twin by Message-ID and subject, and leaves out the ones whose text is the same and whose twin arrived first (the copy in Sent Items is the one that stays). What it costs: the folder where the delivered copy is in Outlook is not in the index for that mail (a search restricted to that folder does not find it), and an unread delivered copy is not counted among the unread mail of the page. With `sync.skip_duplicates` off and no `dedupe`, the index keeps both.

## Upgrading from 0.1.7

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new.
2. **The mail you sent yourself gets a sender address** (see "The mail you sent yourself"): the scan gives it from now on, the sync fills it in for the mail that is stored already when it scans the folder completely (`sync.full_scan_hours`, or `maillens sync -full` now), and `maillens check` has a new row, `own address`.
3. For the messages that Outlook cannot be asked about any more (a `.pst` that was taken out of Outlook), and to do everything at once, run `maillens fixsenders`. **It changes the index, so look first:** it only shows numbers; back up the database (for example `pg_dump -h <host> -U <user> -n <schema> -Fc -f maillens.dump <database>`); then run `maillens fixsenders -apply`. The report says how many messages have a sender without an address and in which stores, how many of them have a name that your address has in the index, and lists the other names; add `-all` only when those are yours too. It makes the search column of every message it changes again, so tens of thousands take a few minutes.
4. Each result gets a round mark for what you are in the message (sent it, To, Cc, Bcc), and the search and the list move to the left while a message is open (see "The web page and who sees what"). Both need nothing from you; the marks need the e-mail address of your account.

## Upgrading from 0.1.6

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new: `sync.skip_duplicates` is on by default.
2. A mail that was backed up into a `.pst` is in the index twice: once as the mailbox's and once as the data file's. From now on a sync does not index an item of a data file when the index holds the same mail from another store (the same Message-ID, time of delivery and subject; an item of the mailbox is always indexed). The copies that are in the index already are removed by `maillens dedupe`. **That deletes rows from the index, so look first:** `maillens dedupe` only shows the numbers; back up the database (for example `pg_dump -h <host> -U <user> -n <schema> -Fc -f maillens.dump <database>`); then run `maillens dedupe -apply` (a sync that is running stops it: try again later), and `maillens gc` (or wait for `serve`) for the attachment files that only the copies used.
3. What it costs: the mailbox keeps its mail and the copy of the data file goes. If the mail is later deleted from the mailbox (or leaves it by the rules of the server), the index follows it (`sync.mirror_deletions`), and the copy that could have kept it is not there any more. A data file that is still open in Outlook indexes the mail again in the next complete scan of its folders; one that was taken out of Outlook cannot. That is the price of one copy. With `sync.skip_duplicates` off and no `dedupe`, the index keeps both.

## Upgrading from 0.1.5

1. Stop `maillens serve`, replace `maillens.exe` and start it. There is no migration, and the configuration needs nothing new: `web.office_open` has defaults (the table below).
2. **Open in Outlook** no longer uses the address `outlook:`, which this computer did not have registered, so the button did nothing. The program now asks the Outlook that runs on its own computer to open the message. The button is for the owner of the mailbox, on the computer that runs MailLens, while Outlook is running and the message is still in it; elsewhere it is not shown. Nothing has to be registered.
3. **Excel, Word and PowerPoint attachments** open in the program on the computer of the person who reads the mail, through the address schemes `ms-excel:`, `ms-word:` and `ms-powerpoint:` (the way the Dash application does it, with the same file types, but read only: `web.office_open.mode`). Office fetches the file itself and has no cookie of the browser, so the page first asks for a link that is good for ten minutes and for one attachment: `https://<host>/maillens/office/<token>/<name>`. If the reverse proxy passes everything below `/maillens/` to the program (the `location /maillens/` of 0.1.5), nothing has to change. A PDF opens in a tab of the browser. Details and the security rules: [docs/web.md](docs/web.md), 6.2.
4. **A mail in the dark theme** is shown with colours changed to fit it; a button above the mail switches to the original colours (6.1).

## Upgrading from 0.1.4

1. Stop `maillens serve`, replace `maillens.exe` (the package of `.\scripts\release.ps1`) and start it. The first start applies migration 4 (it only adds columns and a table; version 0.1.4 should keep working on it, which was not tried, but it writes mail without a layout, so update the machines together), and the first run scans every folder completely, to learn which mail is unread.
2. The mail that is indexed already gets its layout and its pictures in the background ("The mail as it looked in Outlook"); until then it is shown as text. This needs `attachments.dir`.
3. The photos of people are served by the Dash application below the host name that people use for it, so the page has to be opened at that host name, through the reverse proxy, and not at the address of the program (`web.listen`): there the photos would not be found and only initials would show. Give the proxy a `location /maillens/` that passes to the program (the example is in [docs/web.md](docs/web.md), 2.2), reload it, and set `web.base_path` to `/maillens` in `maillens.json`. The page is then at `https://<host>/maillens/`, and below `/maillens/` at the address of the program as well.

## Commands

| Command | What it does |
|---|---|
| `check [-v] [-update]` | tests the configuration, PostgreSQL, the sign-in (the account table and the account of the owner, the Dash API, the Windows sign-on service, Redis; with `auth.enabled`), the attachment folder, the mailbox of the schema and the connection to Outlook (reads a few rows, one message, and the recipients and the layout of a few to time them; the `layout` row says how many of the pictures that the HTML refers to were found, and saves nothing); `check -update` leaves Outlook out: the check that a new program passes before it takes over (see the automatic update) |
| `migrate` | creates or updates the tables (`sync`, `serve` and `gc` do it too) |
| `sync` | copies mail from Outlook into PostgreSQL once, the mailbox first and then the `.pst` files, saves the attachments, and reads the layout and the pictures of the mail; flags: `-limit N` (read at most N messages, and save the attachments of as many, in the whole run, newest first), `-store text`, `-folder text`, `-full` (scan every folder completely), `-retry-failed`, `-dry-run`, `-allow-mass-delete` |
| `serve` | serves the search page (behind the sign-in when `auth.enabled`) and keeps the index up to date from Outlook in the background, until Ctrl+C; when Outlook cannot be reached the page still works and the sync is tried again; `serve -no-sync` only serves the page (needs no Outlook); with `update.enabled` the process stays as the launcher of the page and moves it to each release without closing the port ([docs/auto_update.md](docs/auto_update.md)) |
| `run` | the old name of `serve` |
| `gc` | removes the attachment files that no message refers to any more (`serve` does it by itself every `attachments.gc_interval_hours`); flags: `-dry-run`, `-min-age 48h`, `-allow-mass-delete` |
| `dedupe` | shows the messages of the index that are copies of a mail that another message holds (a mail backed up into a `.pst`, a mail that was delivered to its own sender) and changes nothing; `dedupe -apply` removes them and keeps one message of each mail (see "The same mail twice"); flag: `-allow-mass-delete`; a running sync stops it |
| `fixsenders` | shows the messages whose sender has a name and no address (the mail that you sent yourself, which Outlook records without one) and changes nothing; `fixsenders -apply` gives them the address of the owner of the mailbox (see "The mail you sent yourself"); flags: `-as <address>` (default: `auth.owner_email`), `-all` (also the messages with another name); a running sync stops it |
| `hook` | tries the notice of unread mail (see "The notice of unread mail"): `hook -test` sends a test mail through the mail server of `smtp` (nothing of your mail is in it); `hook -dry-run` does one check of the unread mail the way the notice does and says how many mails a notice would be about, counts only, without sending or recording anything (Outlook must be running; the database gets migration 5 first when it does not have it, as `serve` would do); one of the two is needed. The notice itself runs inside `serve` |
| `copyindex -from <file>` | copies the whole index from the database and schema of the settings file `-from` into the database and schema of `-config` (see "Moving an index to another database or schema"): without `-apply` it only reports (the version and mailbox of the source, the rows of every table, the target, what refuses the copy) and changes nothing; `-apply` copies, only into a new or empty schema, in one transaction; the attachment files stay where they are |
| `search <query>` | searches all mail from the command line (it runs on the computer of the mailbox owner, without a sign-in); flags: `-from`, `-since`, `-until`, `-folder`, `-attach`, `-sort relevance\|date`, `-n`, `-page` (its last line says the page, the number of pages and how many messages were found) |
| `status` | what the index holds (messages, mailbox, attachments) and how the last sync went |
| `version` | prints the version |
| `client` | the client: a window that signs in to a page and keeps the mailbox of this computer's Outlook in sync through it, without a config file or a database password ([docs/client.md](docs/client.md)); `maillens.exe` started without arguments and without `config\maillens.json` is the client; flags: `-hidden` (in the notification area), `-ui-only` (no window: prints the address of its page) |

Every command takes `-config <file>` (default: `config\maillens.json` next to the program, or one folder above it).

## Searching

Words are combined with AND; `"an exact phrase"`, `a OR b` and `-excluded` work. The search is English: words are reduced to their stem (attached, attaching, attach), and very common words such as "the" or "after" are ignored, so a query made only of them finds nothing. Part numbers, lot numbers and error codes are ordinary words; text between angle brackets (`<ABC123>`) is searchable too. Sender, subject, recipients, attachment names and the body are searched; the subject weighs most. Filters (in the column on the left of the results): sender, received since/until, only mail with attachments, and, for the owner of the mailbox only, only unread mail; **Clear all** removes the search words and every filter and shows the newest mail again. The page has no folder filter and shows no folder (`maillens search -folder` and the `folder` parameter of the API still have it). Sort by relevance (ranks the newest `search.max_candidates` matches) or newest first. The text inside attachments is not searched.

Results come `web.page_size` to a page. The line above them says how many messages the search found, and above and below the list there are page buttons (**First**, **Previous**, **Next**, **Last**) and a box with the number of the page and of the pages: type a page number and press Enter (or **Go**) to jump to it; a number that is too big shows the last page. A search by relevance ranks the newest `search.max_candidates` matches only, so its number ends with a plus sign (`5,000+`) and its pages are those of the ranking; sorted by newest first it has every match. `maillens search` says the same on its last line (`page 2 of 25, 1,234 found`). Nothing counts mail that the person may not see: the number is made in their scope, like the results.

## What is indexed

- The primary Exchange mailbox and the `.pst` files attached to your Outlook. Shared mailboxes, the online archive, public folders and IMAP caches are not indexed. A `.pst` that is not attached to Outlook cannot be read: attach it in Outlook (File > Open & Export > Open Outlook Data File). A `.pst` on a share that another Outlook has open cannot be opened by a second one: it is skipped, with a warning, until the other lets go.
- All mail folders except Deleted Items, Junk E-mail, Drafts, Outbox, system folders (Sync Issues, RSS Feeds, Conversation History and the like), hidden folders and the folders in `outlook.exclude_folders`. Calendar, contacts and tasks are not mail and are skipped.
- Per message: folder, sender, recipients (as shown by Outlook, and their SMTP addresses, which decide who may see the message on a page with a sign-in), dates, size, importance, attachment **names**, and the body as plain text (cut at `sync.body_max_chars`). The attachments themselves are saved as files when `attachments.dir` is set (next section); their contents are not indexed. The HTML of the mail, its pictures and who it went to are kept as well, to show the mail as it looked in Outlook (the section after next); they are not searched, and whether a mail is unread is kept too.

## Attachments

With `attachments.dir` the attachments of every message are saved, after its text, newest first:

- One file per distinct content: the file is named `<md5>.<type>` (the MD5 of the content and the extension, lower case) and sits in a sub folder named after the first two characters of the MD5. Mails that carry the same file share it; the database links each mail to the file and keeps the name the mail gave it. The database holds the name of the file, not a path, so every machine can set its own `attachments.dir`.
- Not saved, but recorded with their name and why: file types of `attachments.skip_types` (by default programs and scripts: `exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`; `[]` saves everything), files larger than `attachments.max_size_mb` (0: no limit), and links. Not listed at all: the numbered signature pictures (`image001.png`) and the pictures that a mail shows inside its text. A mail attached to a mail is saved as a `.msg` file.
- The search page lists the attachments of a message. A click on a file of an Excel, Word or PowerPoint type opens it in that program on your computer (read only; `web.office_open`), a click on a PDF opens it in a tab of the browser, any other click is a download, and the small arrow next to a name that a click opens saves the file instead. A file is only handed to a person who may see its message, and the browser never shows a file of another type (it is sent as a download).
- Messages that were indexed before the attachments were saved (version 0.1.1) get theirs in the first run that has `attachments.dir`; that can take an hour or more. It can be stopped and continued, and in `serve` it happens in slices of `attachments.slice_minutes`, so that new mail is still picked up in between.
- **Deleting a message does not delete its files.** `maillens gc` removes the files that no message refers to (and that are at least `attachments.gc_min_age_hours` old); `serve` runs it every `attachments.gc_interval_hours`. A file that several mails carry stays until the last of them is gone. `gc` refuses to remove more than 100 files and more than 25 % at once (`-allow-mass-delete`).
- Saving stops when the disk has less than `attachments.min_free_mb` free.
- The folder holds files that came in mail: protect it like the mailbox (readable by you only, disk encryption). MailLens itself never opens or runs an attachment; it hands the file to the program of the person who asks (the browser, or Office through a link that lasts ten minutes).

## The mail as it looked in Outlook

The search page shows a mail the way Outlook shows it: its layout, colours, tables, links and pictures, not only the plain text that is searched. For that the sync keeps, after the attachments, newest first, in the same time slices of `attachments.slice_minutes`:

- the HTML of the mail (15 KB on average, before PostgreSQL compresses it; it is not searched, the search still uses the plain text) and who it went to, with names and addresses (to show them: who may see a mail is still decided by the addresses of the people, never by this);
- the pictures that are part of the mail (`cid:` in its HTML: logos, signatures, pictures pasted into the text) as files in the attachment folder, like attachments: one copy of the same picture however many mails carry it, and the same rules (`attachments.skip_types`, `attachments.max_size_mb`, the free space). This needs `attachments.dir`: without it the pass does not run, and a mail is shown as text and its people by name only (no address, no photo). A mail whose HTML is longer than `sync.body_max_chars` is shown as text too.

The page shows the mail in a frame that cannot run a script, send a request or reach the page, with a policy of its own, and the HTML is cleaned before: scripts, frames, forms, event attributes and unsafe addresses are dropped. Pictures that a mail would load from other websites are **never** loaded; a box above the mail says so. Details: [docs/web.md](docs/web.md), section 6.1.

In the dark theme of the page the mail is shown on a dark page, and the colours that the mail sets are changed to fit it, one by one, by what they are for: light backgrounds become dark, dark text becomes light, borders stay visible, and a colour that suits a dark page already (white text on a navy header) stays as it is; the hue is kept. Pictures are not changed (a black logo on a transparent ground stays black). The button above the mail, **Original colours**, shows the mail as it was written and **Dark colours** brings the conversion back; the choice is for that mail only.

The mail that was indexed before 0.1.5 gets its layout in the background after the update (newest first; until then it is shown as text). `maillens sync` does it too: `-limit N` limits it, and `-retry-failed` tries again a picture that failed. Measured on the cached mailbox store of 2,222 messages: the layout and the pictures of 2,072 messages took 3 minutes 19 seconds (about 10 messages per second; 565 new picture files of 93.5 MB, and 1,234 pictures that were in the folder already); at that rate 48,800 messages take about 80 minutes (not measured on the large `.pst`).

## Reading only what changed

A run does not read the whole mailbox again. Every folder has a **watermark**, the newest modification time seen in it, kept in the database; a run asks Outlook only for the items modified after the watermark (less `sync.watermark_overlap_minutes`). A scan for changes cannot see deletions, moves and mail that Outlook downloaded late, so a folder is scanned completely when its item count (`sync.check_folder_counts`) changed in a way that the new mail does not explain, when its last complete scan is older than `sync.full_scan_hours`, and with `sync -full`. A run that finds nothing takes about a second instead of the minutes a large `.pst` costs. `sync.incremental: false` brings back a complete scan in every run. Details and the cases in which the watermarks are not moved: `docs/design.md`, section 5.

## One schema, one mailbox

A schema holds the mail of one mailbox. The first sync binds the schema to the primary mailbox of the Outlook it reads, and a later run with another mailbox stops with an error that proposes a schema name (`mb_<name>`), so that the mail of two people is never mixed on a search page and one sync never deletes the mail of the other. Use another `postgres.schema` for another mailbox; the schemas can share a database. `maillens check` and `maillens status` show the mailbox.

## Moving an index to another database or schema

`maillens copyindex` copies everything the index of one mailbox holds from the database and schema of one settings file into those of another: the messages with their text and HTML, who they went to, the rows of the attachments and pictures, the watermarks of the folders, the mailbox the schema belongs to, the record of the notices, the log of the sync runs, and the positions of the sequences. The next sync then goes on where the old one stopped, and no mail is read from Outlook again. Use it to move an index out of a test database that is refreshed from the production database (the refresh would overwrite it), or to give it another schema name.

1. Stop the `maillens serve` that writes the index.
2. Copy `config\maillens.json` to another file, for example `config\maillens.old.json`: that is the source. In `config\maillens.json` change the `postgres` section to the new database and schema (`host`, `database`, `user`, `password`, `schema`).
3. `maillens copyindex -from config\maillens.old.json` shows what it found and changes nothing: the schema version and the mailbox of the source, its newest mail and last sync, the rows of every table, and the target. It refuses (`REFUSED:`) when
   - the source is not at the schema version of this program (run `maillens migrate -config config\maillens.old.json` first; a source of a newer version is copied with that version), or holds a table that maillens does not know;
   - the target schema holds anything (it only fills a new or an empty schema, it never overwrites), or the target user may not create the schema or its tables;
   - the target database already holds the index of the same mailbox in another schema: the source is then most likely a copy of it (a test database that was refreshed from the production database), or it was copied before;
   - the source and the target are the same schema.

   It warns (`WARNING:`) when a running maillens is connected to the source database, when `attachments.dir` differs, and when a schema of the target database could not be looked into.
4. `maillens copyindex -from config\maillens.old.json -apply` copies. The target schema is created and filled in one transaction: after an error, or Ctrl+C, the target is as it was. The source is read in one snapshot while the locks of its sync and of its notice of unread mail are held (a running sync makes the copy stop), and it is not changed. It prints the rows of every table and, every 15 seconds while a large table is copied, how much has been copied.
5. Start `maillens serve` with the new settings, and never again with the old ones (two programs would read the same Outlook and send the same notices). `maillens status` shows the copy.

The attachment files are not copied: the rows name files of `attachments.dir`, so keep the same folder (or copy it first). The target server computes the search column again. What is created belongs to the user of the target settings. `MAILLENS_PG_PASSWORD`, when it is set, is the password of both files.

## Keeping the index equal to the mailbox

A message that is gone from Outlook is removed from the index (`sync.mirror_deletions`, on by default). Because a missing store looks the same as deleted mail, there are safeguards: nothing is deleted from a store whose scan was incomplete, and a run that would remove more than `sync.mass_delete_min` messages and more than `sync.mass_delete_percent` of the store is refused (`maillens sync -allow-mass-delete` applies it anyway). Moving a mail to another folder is recognised (by its Message-ID and time of delivery) and does not read it again; reading or flagging a mail does not either. With `mirror_deletions` off a sync never removes anything and the index becomes an archive. Details: `docs/design.md`.

## The same mail twice

A mail can be in the index more than once, as messages with their own entry ids. Two ways were seen. A mail that was backed up into a `.pst` is in Outlook twice, in two stores. And a mail that you sent to a group that you belong to is in Sent Items and, delivered to you, in the folder it was delivered to (in the first mailbox that was looked at, 10 of 2,228 mails were like that: the delivered copy came 0 to 81 seconds after the sent one, always with another size and always with the same text). They are the same mail when they have the same Message-ID, the same subject (its first 255 characters: the scan cuts there) and the same text. The text is what makes the Message-ID safe to trust: a sender that reuses a Message-ID for different mails does not get them merged. The size and the time of delivery are not compared, because a copy has another size, as an item that was moved has, and a delivered copy comes later. A message without a Message-ID or a time of delivery, and a message whose text could not be read, cannot be matched; `maillens dedupe` counts those, and the ones that look like a copy in another store (the same sender, time and subject, but no Message-ID), and leaves them alone.

One message keeps the mail: the one in the mailbox, else the one that arrived first (in Sent Items that is the copy you sent, with its Bcc list), else the one that was indexed first. Two things follow from that:

- **The sync does not index a second copy.** A new item is left out (`sync.skip_duplicates`, on by default; the result of the run says how many: "copies not indexed") when the index holds its mail in a message that keeps it and is read completely. For an item of a `.pst` whose mail another store holds with the same Message-ID, time of delivery (to the second) and subject, this is decided without reading the item, as in 0.1.7. For every other new item that has a twin by Message-ID and subject (in the index, or among the new items of the same run) the text of the item is read and compared with the text of the twin, which costs what reading the item costs. A message that is stored already is never touched by a sync, and when the message that keeps the mail has left the index, the item is indexed in the next complete scan of its folder. Left out means that the page shows the mail once: Outlook has both copies still, and a delivered copy that is unread there stays unread there.
- **`maillens dedupe` removes the copies that are in the index already**, after showing them. A copy goes only when the message that keeps the mail has its text and its recipients and, when it is in a data file, its layout and its attachments: a data file can leave Outlook any day, and then nobody can read what is missing. The rest is counted as held back and goes in a later run. The people of a copy (who may see a mail) are added to those of the message that stays, so that nobody loses sight of a mail: a copy in Sent Items has the Bcc list, a delivered copy has not. The removal is one transaction, behind the safeguard of the sync (`sync.mass_delete_percent`, `sync.mass_delete_min`, `-allow-mass-delete`), and it takes the lock of the sync. The messages go with their attachment records; the files go with `maillens gc`.

What changed since 0.1.7: two messages of one store were never matched then (a mail may be filed in two folders on purpose), and the time of delivery was part of what made a mail the same. A mail that is filed in two folders of one store, with the same Message-ID, subject and text, is one mail now too, and the message that stays is the one that arrived first.

## The mail you sent yourself

Outlook records no SMTP address for the sender of most of the mail that the account sent itself (the copies in Sent Items). It records the Exchange address of the account (`/o=.../cn=Recipients/cn=...`) and the name. The index therefore had a name and no address for the sender of such a mail: no photo on the page, no way to tell it from the mail of other people, and no mark in the results. In the first mailbox that was looked at, 126 of the 138 items in Sent Items were like that, and no item of any other folder. Three things put the address in:

- **The scan.** An item whose sender has no SMTP address, and whose Exchange address is the account's own, gets the address of the account. The account is read from Outlook once per run (`Session.CurrentUser`); an address that the item carries itself always wins, and the Exchange address of anybody else gives nothing. `maillens check` says whether Outlook told the address (`own address`).
- **The sync.** A message that is stored without a sender address gets the one that the scan has now, without being read again; a sender that the index knows is never replaced, not even by a later read that has none. This happens when the folder is scanned completely (`sync.full_scan_hours`, or at once with `maillens sync -full`); the result of the run says how many ("sender addresses filled in").
- **`maillens fixsenders`** is for the rest: the messages of a data file that Outlook does not have open any more cannot be scanned again, and it does everything at once. It gives the address of the owner of the mailbox (`auth.owner_email`, or `-as <address>`) to the messages that have a sender without an address. It does not take them all: a message without a sender address is not always the owner's (mail that was delivered long ago, a system message). By default it changes only the messages whose sender name is a name that the owner's address has in the index already, and its report lists the other names with their counts; when they are all the owner's too, `-all` takes them as well. Like `dedupe` it shows first and changes only with `-apply`, takes the lock of the sync, runs as one transaction and checks that it changed what it counted. The owner becomes one of the people of a message that is given the address (who may see it), and the search column is made again, because the address is part of it.

## The web page and who sees what

Without the `auth` settings the page is for you alone: it listens on a loopback address, answers loopback names only, and shows all mail.

With `auth.enabled` the page can be served to other people, behind a reverse proxy that ends TLS (`web.base_path`, `web.trusted_proxies`, `web.allowed_hosts`). Nothing is shown before a sign-in: an account and a password that the Dash application checks, or Windows single sign-on. The person is found in the table `T_USER_ALL` by employee code, and:

- the **active** account whose e-mail address is `auth.owner_email` (the owner of the mailbox) is the **administrator**: it sees all mail, the Bcc lists, which mail is unread (the **Unread** button), the state of the index and "Open in Outlook" (on the computer that runs MailLens);
- every other active account sees only the mail in which its e-mail address is the sender or a To, Cc or Bcc recipient (matched by address, never by display name); it sees no Bcc list except its own address, and only the folders and counts of that mail;
- an account without an e-mail address, a deactivated account, and a table that cannot be read show nothing.

From 0.2.9 a page with a sign-in shows every mailbox of the register of its database in one list of results (several schemas in one database, for example a shared mailbox and the personal mailbox of a person, synced by different computers): the owner of each mailbox (its own `auth.owner_email`) sees all of it, and in a mailbox that its owner made **private** nobody else sees anything; a mail in two mailboxes is shown once. From 0.3.0 the owner can also share single mails with named people or with everybody who signs in (**Share…**, **My shares**); a shared mail is marked "Shared by …". From 0.3.1 the owner can share a whole mailbox with named people, the mail that arrives later as well, on the page **My shares**, which also lists and takes back every share and shows everybody what others share with them. Details, the mode in the status dialog, the shares and the `mailbox` keys: [docs/mailboxes.md](docs/mailboxes.md).

The SMTP addresses of the recipients are read from Outlook: for new mail together with the mail, for the mail indexed before 0.1.4 by a pass in the background (newest first, in the slices of `attachments.slice_minutes`), so until that pass has finished people see less than they will. A distribution list is one recipient: only mail addressed to the list itself matches its address.

The page has the search and its filters in a column on the left and the results beside it. The filters are the sender, the dates and attachments, a **Clear all** button (it removes the search words and every filter and shows the newest mail again, `web.page_size` to a page) and, for the owner of the mailbox only, an **Unread** button (only the mail that is not read yet in Outlook; the read state is the owner's, so nobody else is told it). A person is shown the same way everywhere: the photo on the left, the name at the top right and the address below it. A mail opens in a panel on the right that stays between the header and the footer; above the mail are **Open in Outlook** (for the owner, on the computer that runs MailLens) and, on a dark page, **Original colours**. Setup, an nginx example, every key, the rules in detail and what is not verified: [docs/web.md](docs/web.md).

Each result has a round mark on its left that says what the signed-in person is in that message: a blue arrow out for the mail they sent, a green arrow in for the mail that was sent to them, **Cc** (teal) or **Bcc** (purple) for those lists. A message that does not name them (one that went to a distribution list) has no mark. The mark goes by the e-mail address of the account (the owner's too), so a page without a sign-in has none; the same mark is above the details of an opened message. While a message is open on a window that is at least 1,600 pixels wide, the search and the list move to the left to make room for the panel and move back when it closes; on a narrower window the panel covers the right side of the page, as it did.

## The notice of unread mail

For the time when you are away from the computer. With `hooks.unread_notify` switched on, `serve` looks every minute at the mail of the **Inbox** of your mailbox that is **still unread** some minutes after it arrived, and sends **one notice** about it: a plain text mail to another address (your phone, a private mailbox). The mail itself stays where it is. It is off by default.

- **What is in the notice.** For each mail: the time, the sender, the subject and the first `body_chars` characters of the text (300; `0` shows none of it), at most 20 mails to a notice (the others follow in the next). Nothing else: no HTML, no picture, no attachment, not even the names of the attachments. The subject line of the notice is a count (`MailLens: 3 unread · 3 封未读邮件`) and holds nothing that a mail wrote.
- **Which mail.** Mail of the Inbox of the primary mailbox (its subfolders and the `.pst` files are not looked at), unread, received at least `after_minutes` (10) and less than `max_age_minutes` (60) ago, and not told about yet. Right before a notice goes out Outlook is asked about each mail whether it is unread **now**: the index is as old as the last sync, and a mail that you read at the desk meanwhile is not sent. Mail older than `max_age_minutes` is never told about, so switching the notice on, or starting the computer after a weekend, does not send the backlog. Whatever is unread is told about, whoever sent it: mail, meeting requests and every other kind of item (until 0.3.3 only mail, and not the mail of `smtp.from`, of the address the notices go to, of `auth.owner_email` and of the account). Only the notice itself is left out when it comes back, recognised by its subject, also when it was forwarded or could not be delivered: it must not make a notice about the notice.
- **Once.** What was decided about a mail (told about, read meanwhile, moved or deleted meanwhile, left out, given up) is kept in the database (the table `hook_notice`, migration 5), so a restart does not tell again. At most 30 notices go out in an hour. When the mail server cannot be used (it does not answer, the connection cannot be made secure, a login or an address is refused, or it says that it cannot take mail now) the notice is tried again each minute for as long as the mail is younger than `max_age_minutes`: no try is used up and no mail is given up, and the mail is told about when the server takes a notice again (an older mail is never told about). A login that the server refused for good (a wrong user or password) is tried again only every 30 minutes, because a try every minute could lock the account; putting the settings right and starting `maillens` again tries at once. A mail whose notice the server itself refuses 3 times (a permanent refusal of the text) is given up (the log says how many, never which). The log warns once about a trouble that does not change, and again when it changes.
- **How it is sent.** Through the SMTP server of the `smtp` section, with the standard library: `starttls` (usually port 587; a server that does not offer it is not used in the clear), `tls` (usually port 465) or `none` (a server on your own network that has no encryption), and a login with PLAIN or LOGIN. The password goes over the encrypted connection of `starttls` and `tls`; with `none` it goes in clear text, and the program sends it only to an address that is this computer or on a private network (10.x, 172.16 to 172.31, 192.168.x, 100.64.0.0/10, link local, loopback), judged by the address it really connected to: a name that points to the internet gets no password, and the error says so. NTLM and Kerberos are not supported. Outlook is not used to send, so nothing appears in Sent Items.
- **How it is set up.**
  1. In `config\maillens.json` fill in `smtp` (`host`, `port`, `security`, `user`, `password`, `from`) and `hooks.unread_notify` (`to`: the other mailbox, and `enabled`: `true`). Many servers insist that `smtp.from` is an address of the account that logs in.
  2. `maillens hook -test` sends a test mail through the server (it holds nothing of your mail; look in the other mailbox and in its spam folder). It works while `enabled` is `false`.
  3. `maillens hook -dry-run` does one check the way the notice does and says how many mails it would tell about (counts only; nothing is sent or recorded; Outlook must be running).
  4. Restart `maillens serve`. The notice runs inside it, and only while it syncs (not with `-no-sync`).
- **When it comes.** A mail is found when the sync has put it into the index, and the sync looks for new mail about every `sync.interval_minutes` (10 by default; a long run, such as the first complete scan or the passes for attachments and layout, makes it later). With the defaults a notice therefore usually comes 10 to 12 minutes after the mail was received. When `after_minutes` is small, lower the interval (2 or 3) to keep the notice close to it. While Outlook is not running nothing is sent (the log says so once), and a mail waits until it is older than `max_age_minutes`. The notice connects to the Outlook that a person started, the way `maillens check` does, and never starts one: an Outlook that `outlook.start_if_needed` started without a window cannot be reached that way (AGENTS.md, 10.1), so the notice waits for a person to start Outlook then, too.
- **What it asks of you.** It is the one way that mail text leaves your computer: the other mailbox, and the SMTP server on the way to it, see it. Choose a server and an address that you trust, keep `body_chars` as small as you need (`0` for no text at all), and protect `smtp.password` like the other secrets of the file. With `smtp.security` `none` and a login the password also crosses your own network in clear text: use that only for a server on a network that you trust.

**With the client (0.3.3).** A person who syncs with the client ([docs/client.md](docs/client.md)) has the same notice in the settings of its window, without a config file: the client asks its Outlook, the page keeps what was decided, and the notice goes out through a mail server the person fills in, or through the `smtp` of the page (`clients.notices`), which then writes the notice itself from the index of that mailbox.

## The automatic update

With `update.enabled`, `maillens serve` replaces itself with the releases that are published in `update.release_dir`, without stopping the page: the process that was started stays as a launcher, the page runs as its child, and a new program takes the port over from the running one (at the switch nobody listens for about a millisecond). The new program is checked first (its version, and `check -update` with the configuration of the running one), has to answer its health route as its version and keep running for a minute, and is taken back otherwise. Only when it is accepted does it start the sync and the notice of unread mail, so they never run twice. A release is signed with `update.hmac_key`; `scripts\release.ps1` makes it. Everything else: [docs/auto_update.md](docs/auto_update.md).

## Privacy and security

- Mail text never leaves your computer **unless you switch on the notice of unread mail** (`hooks.unread_notify`, off by default; see "The notice of unread mail"): then the sender, the time, the subject and the start of the text of the unread mail of your Inbox go to the one address you set, through the SMTP server you set, and nothing else does (no attachment, no HTML, nothing of other folders or of a `.pst`). Apart from that, the network connections of maillens are those to your PostgreSQL and, with `auth.enabled`, those of the sign-in: the Dash application (the account and password a person types, nothing else), the Windows sign-on service, Redis (the sessions) and the table of accounts (read only, its password column is never read).
- Without `auth.enabled` the search page listens on a loopback address only (other values of `web.listen` are refused), answers only requests addressed to a loopback name, only reads, and sets no CORS headers. With `auth.enabled` it may listen on another address, behind a reverse proxy that ends TLS; every page and every call then needs a signed-in person, and a person sees only the mail they were part of. An attachment is only sent to a person who may see its message: as a download, as a PDF for the viewer of the browser, or (an Excel, Word or PowerPoint file) through a link that holds a random token, is good for ten minutes and for one attachment, and is checked again against the account of the person who asked.
- The HTML of a mail is somebody else's markup, so it is shown in a frame that cannot run scripts, send requests, submit forms or reach the page (`sandbox`, and a policy of its own for the document), after the server cleaned it; pictures that a mail would load from other websites are never loaded. Whether a mail is unread is shown to the owner of the mailbox only.
- Logs and error messages contain counts, folder paths, error codes, the employee code of the person asking and the id of a message, never subjects, bodies, addresses, attachment names or what was searched for.
- **The database holds the text of all your mail in clear, and the attachment folder holds all your attachments in clear.** Protect both like the mailbox (disk encryption, access rights; the attachment folder must not be readable by groups that can read your other folders). If your backup scripts cover these folders, decide whether they belong in them.

## Configuration (`config\maillens.json`)

A key that is left out keeps its default. A key that this version does not know is ignored, not refused (since 0.2.5), so that the file of a newer version still starts an older one after a rollback: `maillens check` shows such keys in a `WARN` row and every command that writes a log names them in a warning (`settings not known to this version, ignored`), so a misspelt key is still seen. A key it knows with a wrong value is still an error. Up to 0.2.4 an unknown key was an error, so going back to 0.2.4 or earlier still needs such keys taken out of the file. Relative folders are relative to the folder above `config`.

| Key | Default | Meaning |
|---|---|---|
| `postgres.host` / `port` | `127.0.0.1` / `5432` | the server |
| `postgres.database` / `user` | `maillens` / `maillens` | |
| `postgres.password` | empty | or the environment variable `MAILLENS_PG_PASSWORD` |
| `postgres.sslmode` | `disable` | `disable`, `allow`, `prefer`, `require`, `verify-ca`, `verify-full` |
| `postgres.schema` | `maillens` | all tables live in this schema; one schema per mailbox |
| `outlook.stores` | `["mailbox", "pst"]` | what to index (without `"mailbox"` the schema is not tied to a mailbox) |
| `outlook.exclude_folders` | `[]` | folder names, or paths below the store (`Inbox\Newsletters`), left out with everything below them |
| `outlook.start_if_needed` | `false` | start Outlook (without a window) when it is not running |
| `sync.background` | `true` | `serve` keeps the index up to date in a thread |
| `sync.interval_minutes` | `10` | between the end of a sync and the start of the next, in `serve` |
| `sync.pause_ms` | `0` | pause after every message read |
| `sync.body_max_chars` | `2000000` | longer bodies are cut; a mail whose HTML is longer than this keeps no HTML and no pictures and is shown as text |
| `sync.batch_size` | `50` | messages per database write |
| `sync.mirror_deletions` | `true` | remove from the index what is gone from Outlook |
| `sync.mass_delete_percent` / `mass_delete_min` | `10` / `1000` | the deletion safeguard |
| `sync.skip_duplicates` | `true` | do not index an item when the index holds the same mail already: a copy in a `.pst` (the mailbox first), or the second delivery of a mail (the copy that arrived first stays) |
| `sync.incremental` | `true` | read only what changed since the watermark of a folder |
| `sync.watermark_overlap_minutes` | `30` | a scan for changes starts this long before the watermark |
| `sync.full_scan_hours` | `24` | the longest time a folder goes without a complete scan; `0`: every run |
| `sync.check_folder_counts` | `true` | scan a folder completely when its item count changed unexplained |
| `attachments.dir` | empty | the attachment folder; empty: attachments are not saved |
| `attachments.skip_types` | programs and scripts | file types (without the dot) that are not saved; `[]`: everything is saved |
| `attachments.max_size_mb` | `0` | larger attachments are not saved; `0`: no limit |
| `attachments.min_free_mb` | `2048` | saving stops when the disk has less free space |
| `attachments.slice_minutes` | `10` | one run of `serve` spends at most this long on attachments, then looks for new mail and carries on; `0`: no limit (`maillens sync` has none) |
| `attachments.gc_interval_hours` | `24` | `serve` removes unreferenced files this often; `0`: only `maillens gc` |
| `attachments.gc_min_age_hours` | `24` | the clean up leaves younger files alone |
| `web.listen` | `127.0.0.1:8765` | must be a loopback address unless `auth.enabled` |
| `web.page_size` | `50` | results per page (the page counts its pages from it) |
| `web.base_path` | empty | the prefix when a reverse proxy serves the page below a path, for example `/maillens`; the proxy keeps it |
| `web.trusted_proxies` | `["127.0.0.1", "::1"]` | proxies (addresses or networks such as `10.0.0.0/8`) whose `X-Forwarded-For` is believed |
| `web.allowed_hosts` | `[]` | with `auth.enabled`: the host names the page answers to; empty: any |
| `web.photo_url_template` | `/api/static/hr/{ee_code}.webp` | the picture of a person, an address below the same host; empty: initials only |
| `web.office_open.enabled` | `true` | a click on an Excel, Word or PowerPoint attachment opens it in that program (it needs `attachments.dir`) |
| `web.office_open.mode` | `ofv` | `ofv`: Office opens a read only copy; `ofe`: for editing (it is a copy: nothing is saved back into the mail) |
| `web.office_open.excel` / `word` / `powerpoint` | the lists of the Dash application | the file types (without the dot) that open in each program, for example `["xlsx", "csv"]`; a type that is in none of them is downloaded |
| `auth.enabled` | `false` | turns the sign-in on |
| `auth.owner_email` | empty | the e-mail address of the mailbox owner: the active account with this address is the administrator |
| `auth.session_hours` | `24` | how long an idle sign-in stays valid (1 to 168) |
| `auth.password_login` | `true` | the login page asks for an account and a password |
| `auth.dash_api_url` / `dash_api_key` | empty | the API of the Dash application including `/api`, and the program key of MailLens there (since 0.3.6): they check passwords and find the person behind a Windows sign-in |
| `auth.dash_api_salt` | empty | the `api.salt_3` of the Dash application, which signs when there is no `dash_api_key` |
| `auth.sso_server` | empty | the host of the Windows single sign-on service; empty: no Windows sign-in |
| `auth.sso_key` | empty | the key of MailLens at that service (since 0.2.7, made there with `scripts/new_key.py maillens`); needed with `auth.sso_server` |
| `auth.sso_require_same_ip` | `true` | a Windows sign-in only counts for the address it was started from |
| `auth.users.host` / `port` / `database` / `user` / `password` / `sslmode` / `schema` / `table` | empty / `5432` / `Auth` / empty / empty / `disable` / empty / `T_USER_ALL` | the table of accounts, read only; an empty schema uses the search path of the connection |
| `auth.redis.host` / `port` / `db` / `password` | empty / `6379` / `0` / empty | where the sessions are kept; an empty host keeps them in memory |
| `search.max_candidates` | `5000` | matches ranked by relevance |
| `smtp.host` / `port` | empty / `587` | the mail server that the notice of unread mail is sent through: the only connection of this program that carries mail text |
| `smtp.security` | `starttls` | `starttls` (upgraded before anything is sent), `tls` (encrypted from the first byte) or `none` (a server on your own network that has no encryption; with a login the password goes in clear text, to a private address only) |
| `smtp.user` / `password` | empty | the login (PLAIN or LOGIN); both or neither; the password goes over the encrypted connection, and with `none` in clear text to an address on this computer or on a private network (the program refuses any other) |
| `smtp.from` | empty | the address the notice is sent from (often it has to be an address of the account that logs in) |
| `hooks.unread_notify.enabled` | `false` | switches the notice of unread mail on (see "The notice of unread mail"); a section that is off is not checked |
| `hooks.unread_notify.to` | empty | the address of the other mailbox |
| `hooks.unread_notify.after_minutes` | `10` | a mail has to be unread this long (1 to 720) |
| `hooks.unread_notify.max_age_minutes` | `60` | older mail is never told about (more than `after_minutes`, at most 4320) |
| `hooks.unread_notify.body_chars` | `300` | how much of the text of a mail the notice shows; `0`: none (at most 2000) |
| `log.dir` / `log.level` | `logs` / `info` | one file per day; `debug`, `info`, `warn`, `error` |
| `update.enabled` | `false` | the automatic update of `serve` ([docs/auto_update.md](docs/auto_update.md)); a section that is off is not checked, except its interval |
| `update.release_dir` | empty | the folder of the releases (the program `maillens.exe` and its manifest `maillens.json`), on the disk or a share; relative to the folder above `config` |
| `update.hmac_key` | empty | the key the manifest of a release must be signed with (the same as for `scripts\release.ps1`); a secret |
| `update.interval_minutes` | `5` | minutes between two looks for a release (1 to 1440) |
| `mailbox.name` | empty | how the pages of the register call this mailbox ([docs/mailboxes.md](docs/mailboxes.md)); empty: its name in Outlook |
| `mailbox.mode` | `shared` | who besides the owner sees the mail when the mailbox is registered the first time: `shared` (every signed-in person the mail they are part of) or `private` (nobody); later the owner changes it on the page |
| `mailbox.attachments_path` | empty | the attachment folder as the other computers reach it (a share), for the pages of the register on other computers; empty: `attachments.dir` |
| `clients.enabled` | `false` | the page accepts the clients of maillens ([docs/client.md](docs/client.md)); needs `auth.enabled` |
| `clients.allowed` | `[]` | the employee codes that may sync a mailbox with the client |
| `clients.attachments_dir` | empty | the folder of the attachments that clients upload (one folder per schema below it); relative to the folder above `config`; empty: clients keep none on the page |
| `clients.max_upload_mb` / `clients.token_days` / `clients.schema_prefix` | `100` / `90` / `ml_` | the largest upload and request; the days a sign-in of a client lasts unused; the start of the schema of a person (then the employee code) |
| `clients.notices` | `true` | (0.3.3) the page sends the notice of unread mail of a client that asks it to, through `smtp` (which must be complete); `false`: the clients send their notices themselves |

## Troubleshooting

| Symptom | Cause and remedy |
|---|---|
| `cannot connect to Outlook (HRESULT 0x800401E3)` | Outlook is not running, or runs at another privilege level. Start Outlook, and start maillens from a normal (non-administrator) terminal, the way you start Outlook; or set `outlook.start_if_needed`. `serve` waits and tries again every two minutes. |
| `the schema belongs to another mailbox` | Another mailbox was synced into this schema before. Give this mailbox its own `postgres.schema` (the message proposes a name). |
| `a store could not be opened ... archive.pst cannot be opened` | Another Outlook (another machine?) has the `.pst` open. The store is skipped until it is free; nothing is deleted from it. |
| `the disk of the attachment folder has ... free` | Free some space or lower `attachments.min_free_mb`; saving continues in the next run. |
| `check` hangs at "reading a message" | Outlook shows a security prompt (programmatic access). Answer it, or see File > Options > Trust Center > Trust Center Settings > Programmatic Access. |
| `web server: listen tcp ... bind: ...` | Another program uses the port (the Baidu Pinyin input method listens on 8765, for example). Set `web.listen` to a free port such as `127.0.0.1:8766`. |
| `the password is wrong or missing` | Set `postgres.password` or `MAILLENS_PG_PASSWORD`. |
| `sign-in: ...` when `serve` starts | The account table, Redis or an `auth.*` setting cannot be used; `maillens check` shows which part. |
| the login page says "This account is not active" | The newest row of the account in `T_USER_ALL` is not activated. Ask the administrator of the Dash application. |
| a person sees nothing, with the notice that the account has no e-mail address | Its `Email` in `T_USER_ALL` is empty. Only an e-mail address lets a person see mail. |
| a person does not see a mail they were on | The recipients pass has not reached it yet (`maillens status`, the log lines "recipients progress"), the recipient was a name that never resolved to an SMTP address, or the mail went to a distribution list they are in (only the address of the list matches). |
| `check`: `accounts FAILED ... no active account has the address in auth.owner_email` | Nobody would be the administrator. Set `auth.owner_email` to the address that the owner has in the account table. |
| `the database does not exist` | Create it (Setup, step 1). |
| `another sync is already running` | `maillens serve` or another `maillens sync` is working on the same database. |
| `refusing to remove this many messages` | A store or folder may be missing from Outlook (a detached `.pst`?). Check with `maillens check -v`; if the removal is intended: `maillens sync -allow-mass-delete`. |
| an attachment cannot be downloaded: "not in the attachment folder of this machine" | The file was saved by another machine: set `attachments.dir` to its folder (a share), or run `maillens sync` here. |
| the **Open in Outlook** button is not there, or says it cannot | It is for the owner of the mailbox on the computer that runs MailLens (behind nginx too: the address that nginx passes in `X-Forwarded-For` must be one of that computer). Outlook has to be running at the privilege level of maillens, and the message has to be in it: a message of a `.pst` that was taken out of Outlook is not. When the owner misses the button, the log says so once for each address (`Open in Outlook is not offered ... client=<address>`). |
| a click on an Excel, Word or PowerPoint attachment does nothing, or Office reports that the file is not found | The browser asked whether to open the program and was answered no, or Office is not installed (the arrow next to the name saves the file). A link ends after ten minutes (click again), and Office has to reach the page at the same host name as the browser, below `/maillens/office/` (a proxy that asks for a sign-in there stops it). |
| no result for a word | Words such as "the" or "after" are ignored; try another word, or sort by newest first when the page says the ranking was cut. |
| no photos of people, only initials | The page was opened at the address of the program and not through the reverse proxy at the host name of the Dash application (the photos are found below that host name), `web.photo_url_template` is empty, or the person has no photo. |
| a mail is shown as text and not as it looked in Outlook | Its layout is not read yet (the status of the owner says how many wait), it is a plain text mail, its HTML is longer than `sync.body_max_chars`, or `attachments.dir` is not set. |
| `N folder(s) could not be scanned` | See the log (`logs\maillens-YYYYMMDD.log`); nothing was deleted from that store in that run. |
| a headless Outlook stays after `serve` was killed | Windows lets go of it after several minutes (8 in a test). To end it at once: `$env:MAILLENS_TEST_OUTLOOK_QUIT = "1"; go test -run TestOutlookQuitHeadless ./internal/source/outlook`. Never kill Outlook while a `.pst` on a share is open. |
| mail I sent shows my name, no photo and no mark | The sender has no address in the index: Outlook records none on most of the mail that the account sent itself. A sync fills it in when it scans the folder completely; for the rest back up the database and run `maillens fixsenders -apply` (look at the report first). `maillens check` shows `own address: ok` when Outlook says which address the account has. |
| the same mail is in the results twice | It is in the index twice: in two stores (a backup in a `.pst`), or twice in one (a mail that you sent to a group that you belong to is in Sent Items and in the folder it was delivered to). `maillens dedupe` shows how many copies there are and `maillens dedupe -apply` removes them; the sync does not bring them back (`sync.skip_duplicates`). A mail without a Message-ID cannot be matched; the report counts those. |
| `maillens hook -test`: `smtp connect failed`, `smtp tls failed`, `smtp auth failed: the server answered 535`, ... | The phase says where the conversation stopped and the code what the server answered (the text of the answer is not shown: it usually repeats an address). `connect`: `smtp.host`, `smtp.port` or a firewall. `tls`: `smtp.security` does not fit the port (587 is `starttls`, 465 is `tls`), this computer does not trust the certificate of the server, or the server has no encryption at all (the message says that it does not offer STARTTLS: some internal relays speak plain SMTP only). Set `smtp.security` to `none` for such a server; when it asks for a login, the user and the password may stay (the password then goes in clear text, to an address on this computer or on a private network only: a server at a public address is refused, and the error says that the password was not sent). `auth`: the user or the password, or the server offers no PLAIN or LOGIN. `from` and `to`: the server refuses an address (`smtp.from` often has to be an address of the account that logs in). |
| the notice of unread mail does not come | `maillens hook -dry-run` says what it sees: no mail that is old enough yet (the index is as old as the last sync, `sync.interval_minutes`), mail that Outlook says is read already, Outlook that cannot be reached, or 30 notices in the last hour. The mail has to be in the Inbox itself (not in a subfolder), and received at most `max_age_minutes` ago. `serve -no-sync` does not run the notice. When the log says `the notice of unread mail failed`, the mail server could not be used (the text names the phase, connect, tls, hello, auth, from, to or data, and the code of its answer): the mails wait and are told about as soon as it works again, if they are still younger than `max_age_minutes`; a login that was refused for good is tried again only every 30 minutes, and starting `maillens` again tries at once. |

## Limits

Classic Outlook only; the primary mailbox and attached `.pst` files only; in cached mode only the mail Outlook has downloaded; English text search (other languages are stored but neither stemmed nor, for Chinese and Japanese, split into words); attachment contents are not indexed; which folders are not read is listed in [docs/adr/0001](docs/adr/0001-which-items-and-folders-are-read.md); one schema holds one mailbox; a mail without a Message-ID cannot be recognised as a copy of mail in another store; "Open in Outlook" only works on the computer that runs MailLens, for its owner, with Outlook running and the message still in it; on a page with a sign-in a person is matched to mail by e-mail address only, so mail to a distribution list that they are in is not theirs, and until the recipients pass has finished (after the update to 0.1.4) people see less mail than they will. The layout of a mail is shown only with `attachments.dir` (otherwise the mail is shown as text), pictures from other websites are never loaded, and whether a mail is unread is shown to the owner of the mailbox only. The marks of the results go by the e-mail address of the account, so mail that went to a distribution list has none, and neither has a page without a sign-in; `maillens fixsenders` cannot know whose a message without a sender address is, it goes by the name (and `-all`). The notice of unread mail knows only the Inbox of the primary mailbox (not its subfolders), comes as late as the sync that finds the mail, sends nothing while Outlook is not running (or runs only without a window, started by `outlook.start_if_needed`), and cannot log in with NTLM or Kerberos. Full list: `docs/design.md` and `docs/web.md`.

## Development

```powershell
.\scripts\build.ps1                       # go vet, go test, go build
go test ./...                             # the PostgreSQL and Outlook tests are skipped without the variables below
$env:MAILLENS_TEST_PG = 'postgres://postgres@127.0.0.1:55439/postgres?sslmode=disable'
go test ./internal/store/pg/              # needs a SCRATCH PostgreSQL: it creates and drops the schema maillens_it
go test -p 1 ./...                        # with MAILLENS_TEST_PG: one package at a time (they share the register of the database)
go test -fuzz FuzzRender -fuzztime 60s ./internal/mailhtml/   # fuzzing of the renderer of mail HTML
.\scripts\release.ps1                     # the package for another machine, in release\
```

The tests against a **real Outlook** (`internal/source/outlook`, `TestOutlook...`) need `MAILLENS_TEST_OUTLOOK=1`, Outlook closed (the test starts its own, without a window, at its own privilege level), nobody starting Outlook meanwhile, and for `TestOutlookEndToEnd` also `MAILLENS_TEST_PG`. They attach a scratch `maillens-test-*.pst` with invented mail to your profile, work only with it, and remove it at the end; a crashed run's store is removed by the next run. They never write to the real mailbox (read `AGENTS.md`, 10.9, before changing them).

Three tests look at your **running** Outlook and need no scratch store, all with the same variable: `TestOutlookKindsOfItemsInTheRunningMailbox` reads every item that is no mail and compares the number of rows with the number of items, `TestOutlookKindsOfItemsFromFiles` opens invented items of twenty kinds from `.msg` files in a temporary folder (`-run TestOutlookKinds`; both store nothing in Outlook), and `TestOutlookInboxAndReadStateOfTheRunningMailbox` (`$env:MAILLENS_TEST_OUTLOOK_READONLY = "1"; go test -count=1 -v -run TestOutlookInboxAndReadState ./internal/source/outlook`, from the terminal that Outlook was started from). It finds the Inbox of the primary mailbox, checks that its path is the one the scan gives it (the path the notice of unread mail asks the index for), and compares the read state of its newest mail by the ways the scan and the notice read it. It only reads (no window, nothing marked as read, no Outlook started) and reports counts only; mark a mail of the Inbox as unread first, or it only sees read mail.

Layout: `cmd/maillens` (commands and the background thread), `internal/source` (the interface to Outlook) and `internal/source/outlook` (COM), `internal/engine` (sync), `internal/hook` (the notice of unread mail), `internal/mailer` (sending a mail through SMTP), `internal/attach` (the attachment folder), `internal/mailhtml` (the HTML of mail), `internal/store` and `internal/store/pg` (PostgreSQL), `internal/web` (pages and API), `internal/auth` (sessions, sign-in, guards), `internal/access` (who sees which mail), `internal/accounts` (the table of accounts), `internal/dashapi` (the Dash application and Windows sign-on service), `internal/i18n` (English and Chinese texts), `internal/config`, `internal/logx`, `internal/model`, `internal/version`, `scripts` (build, release and the icon generator). Rules for changes: `AGENTS.md`. Documents: `docs/README.md`.

---

# 中文

# MailLens

在毫秒内搜索一个很大的 Outlook 邮箱。MailLens 把本机 Outlook 里邮件的文本复制到 PostgreSQL，让这份副本始终与邮箱一致，把附件保存为文件，保存每封邮件在 Outlook 中的样子（排版和图片），并在 PostgreSQL 全文检索之上提供搜索页和命令行。邮件本身仍留在 Outlook；一切都留在你的电脑上（唯一的例外是可选的未读邮件通知，你不打开它就是关闭的：见"未读邮件通知"）。从 0.1.4 起，页面也可以在登录之后给其他人打开：邮箱的主人看到全部，其他人只能看到自己是发件人或收件人的邮件（见 [docs/web.md](docs/web.md)）。

当前版本：**0.3.6**（见 `VERSION`）。

## 状态：哪些验证过，哪些没有

- **已验证（2026-11-23）：**
  - 配置、Outlook 行转换、同步逻辑（用假 Outlook 和假数据库：新邮件、有变化的、被移动的、被删除的和读不了的邮件，被中断的运行，不完整的扫描，删除保护）以及 Web 接口的单元测试；
  - 对真实 PostgreSQL（一次性的临时服务器）的集成测试：表结构、排序、过滤、摘要、分页、移动、删除、锁、特殊文本；
  - 对该服务器端到端运行 `bin\maillens.exe`：各命令、错误提示、搜索页及其接口。
- **已对真实 Outlook 验证（2026-12-01，版本 0.1.1）：** 中文界面的 Outlook 16.0，缓存模式的主邮箱（2,252 封）和网络共享上 45 GB 的 `.pst` 文件（46,520 封）：`check`、完整 `sync`（20 分钟，没有读不了的邮件）、`search`、`status` 和搜索页。
- **0.1.2 已验证（2026-12-02）：**
  - 新部分的单元测试（只看变化的扫描及其水位线和条目数、schema 所属的邮箱、附件文件及其清理、网页的附件下载、配置、示例配置）以及 PostgreSQL 测试（PostgreSQL 18.7 临时服务器），包括升级 0.1.1 创建的 schema；
  - **真实 Outlook 加一个装着虚构邮件的临时 `.pst`**（`MAILLENS_TEST_OUTLOOK=1`，见"开发"）：只看变化扫描的时间过滤精确且按 UTC；改标记会更新修改时间，移动不会；移动会产生新的 entry id 和多几百字节的大小，但 Message-ID 和送达时间不变（所以按这两项识别移动）；以及引擎加 PostgreSQL 的完整链路：第一次运行、什么都没发现的运行、带一封被附加邮件的新邮件、分类、移动、删除、保存/共享/跳过的附件、清理，以及最后与 Outlook 一致的完整扫描；
  - **真实邮箱**（2,256 封）：0.1.2 对已存储索引的第一次运行（23 秒：4 封新邮件，2 封移动，14 封删除）、只看变化的运行（不到一秒）、带后台同步并保持着与 Outlook 连接的 `serve`（有一封新邮件的周期用了 0.4 秒），以及一批真实附件的抽样（最新的 400 封邮件：62 封有附件，63 个文件，195 MB，34 个附件被识别为已存在），这些文件通过页面下载，并且 MD5 与文件名一致。
- **0.1.3 已验证（2026-12-02）：** 标志和程序图标（见 [docs/logo.md](docs/logo.md)）：
  - `go vet` 和 `go test ./...`（没有设置 `MAILLENS_TEST_PG` 和 `MAILLENS_TEST_OUTLOOK` 时 PostgreSQL 和 Outlook 的测试会跳过；它们覆盖的部分没有改动），包括新增的测试：三个 SVG 文件（标志、深色标志、标签页图标）能被提供，并且只是图形，而做这项检查的代码对试过的 14 种文件（脚本、样式表、`style` 或事件属性、外部的或带引号的 `url()` 等等）全部拒绝；以及图标生成器（整个资源目标文件、图标组和 PNG 的尺寸、几个像素，以及已提交的 `.syso` 就是当前绘图画出来的）；
  - `scripts\release.ps1`：发布包（文件夹和 zip）里有 `docs\logo.md` 和它的预览图，没有任何 `docs\logo-alternatives` 的内容；在包里发现这些就中止脚本的保险检查，在替身文件夹上试过（一个文件、一个文件夹、嵌套的文件夹）；
  - 构建出的 `maillens.exe`：图标资源里有 9 张 PNG 图像，Windows 返回了 16 到 256 px 的图像；页面在 Edge 和 Chrome 里的浅色和深色效果，由发送相同安全头的替身服务器提供，页头在两种设置下都显示了正确的标志文件，浏览器也请求了标签页图标，两个标志文件单独打开时也都画出各自的颜色。
  - 没有看过：标签页图标在真实浏览器标签页里的样子，图标在资源管理器、任务栏和快捷方式里的样子，以及页面在 Edge 和 Chrome 以外的浏览器里的样子。
- **0.1.4 已验证（2026-12-02）：** 带登录的网页界面、谁能看哪些邮件，以及邮件的收件人（见 [docs/web.md](docs/web.md)）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 359 个测试通过、43 个跳过；有临时的 PostgreSQL 18.7（`MAILLENS_TEST_PG`）时 397 个通过、5 个跳过（需要真实 Outlook 的、要主动开启的测试）；数字包含子测试；
  - 谁能看什么，对每一种人（没有登录的人、邮箱主人、普通人、没有地址或地址处是占位符的人、已停用的账号、读不出来的账号表）和每一种请求（页面、搜索、邮件、附件、文件夹、状态），在页面里用假的账号表测试，在 SQL 里对真实 PostgreSQL 测试：每一种搜索、范围之外的邮件及其附件（与不存在的邮件同样的 404）、文件夹、数量、排序的候选项、文件夹和发件人过滤（把它们的 OR 组外面的括号拿掉时，它的测试会失败）、对邮箱主人之外的任何人拒绝的索引状态、带重试的收件人阶段，以及升级 0.1.3 创建的 schema；
  - 登录部分对替身的验证：Dash API 和单点登录服务（签名、Python 生成的应答、不跟随重定向）、会话在内存和 Redis 替身（`miniredis`）里、各种限制、来源、主机和 next 地址的检查、Windows 登录及其地址规则（隐藏客户端的代理永远得不到本机的宽容），以及单点登录应答的解码器对无限膨胀的输入的处理；
  - **发布包里真正的 `maillens.exe`**：在登录打开的情况下启动，对着临时的 PostgreSQL 和 Dash 应用的替身（虚构的账号和邮件），通过 HTTP 驱动（37 项检查）：登录和退出登录、主人、普通人、没有地址的人、已停用的账号、登录失败的次数限制、代理头之后 Cookie 的标志、对陌生的或 `null` 来源以及跨站请求的拒绝，以及日志（里面没有地址、主题和口令）；没有登录时：回环名称能访问，其他的和格式错误的 Host 名被拒绝；
  - 页面在 Edge 里（Playwright，对着带虚构邮件的替身服务器）：登录、搜索、一封邮件、状态对话框、导览、使用手册、手机宽度、浅色和深色、英文和中文，没有脚本错误；
  - **另一个 agent 的审查**（`agy`，模型 neon，plan 模式，一轮：先是授权及其触及的部分，然后是登录及其客户端），逐条对照代码核实：27 条意见（9 条和 18 条）和一条备注。22 条已修复，每一条都有一个检验新行为的测试（其中六条较重要的还把修复拿掉再试了一遍，测试都失败了：文件夹和发件人过滤的括号、单点登录应答可展开的上限、重定向、代理之后的本机宽容、工号的检查、再次登录时的旧会话）；3 条部分修复，其余写入文档（迁移 3 的表锁、对任何来源都相信 `X-Forwarded-Proto`——它只会让发送者自己的 Cookie 更严格——以及一个账号的三种写法在次数限制里的计数）；1 条只解决了一部分：总是失败的那几封邮件可能让更旧的邮件进不了收件人阶段，现在它们会等 3 次运行，记在 `serve` 的内存里（审查建议的是数据库里的一列）；1 条只写入文档（HSTS 属于代理：nginx 示例里有一行可选的）。那条备注没有采纳：没有检查单点登录服务为一个结果报告的时间有多旧（令牌是随机的而且只用一次，检查只会在时钟有偏差时失败）。
- **0.1.5 已验证（2026-12-03）：** 邮件在 Outlook 中的样子、左侧的过滤栏和未读按钮、邮件里的人，以及 nginx 的条目（见 [docs/web.md](docs/web.md)）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 435 个测试通过、53 个跳过；有临时的 PostgreSQL 18（`MAILLENS_TEST_PG`）时 483 个通过、5 个跳过（需要真实 Outlook 的、要主动开启的测试）；数字包含子测试；
  - 邮件的 HTML（`internal/mailhtml`）：一张敌意输入和怪异输入的表（脚本、框架、表单、事件属性、`javascript:`、`@import`、`expression()`、SVG、会把文字拼成标签的注释、会加载东西的样式、按 `cid:` 和按文件名引用的图片、远程图片），生成的文档绝不能违反的规则（`problemsIn`），以及对渲染器的 Go 模糊测试（运行了 150 秒和 60 秒，没有发现问题）；
  - 同步的排版阶段对假 Outlook 和假数据库的测试（读取并保存什么、中途消失的邮件、过大的 HTML、被中断的运行、失败的上限、只有文本变了才重新读取）、迁移 4 以及新增的读写的 SQL 对真实 PostgreSQL 的测试（升级 0.1.4 创建的 schema、未读过滤、待处理的索引、一封邮件的图片），以及取自 Outlook 标志的已读状态（只有数字才算数；其他一律按已读）；
  - 谁能看什么的扩展：新的接口 `/api/message/{id}/html` 对每一种人和每一种请求（与邮件同样的矩阵）、未读按钮和 `unread` 字段只给管理员、邮件里的人的密送名单规则；
  - 页面在 Edge 里（Playwright，对着带虚构邮件和头像的替身服务器）：面板在页头之下、页脚之上，沙箱框架里的文档带着会话 Cookie 加载，脚本没有运行，没有向其他主机发出请求，提示，头像和首字母，很长的收件人名单，纯文本的退路，左侧带过滤条件的一栏，"清除全部"（搜索词、过滤条件和地址栏），"未读"按钮只给主人，导览，英文和中文，浅色和深色，窄屏；
  - **真实 Outlook，只读**（缓存的邮箱存储，2,222 封邮件，写入临时的 schema 和临时的附件文件夹；没有向 Outlook 或真实索引写入任何东西）：`maillens check` 及其新的 `layout` 行；一次完整同步：1,774 封有 HTML、448 封没有，其中 588 封带图片，找到并保存了 1,883 张图片，没有失败（HTML 里有 3 个引用没有找到图片），40,617 个收件人里有 40,615 个有 SMTP 地址；2,072 封邮件的排版阶段用了 3 分 19 秒（约每秒 10 封）；没有新邮件的第二次运行用了 0.45 秒；全部 1,774 份真实文档渲染后没有违反 `problemsIn` 的任何规则（嵌入 2,035 张图片，212 张远程图片没有加载，3 张缺失；127 份文档因图片而超过 1 MB，最大的 9.8 MB）；
  - **Edge 里的真实文档**（同样的临时数据，由程序自己在这台电脑上提供，没有登录；只有数量，没有看过任何邮件）：全部 1,774 份文档都被单独打开，使策略和沙箱对每一份都生效，没有一份失败，也没有一份超过 0.74 秒（中位数 0.13 秒），没有控制台消息，也没有页面错误；嵌入的 2,121 张图片没有一张画不出来（没有画出来的 68 张没有 `src`：它们是从不加载的远程图片和缺失的图片）；38 份文档比 1,100 px 的窗口更宽，需要横向滚动，最高的 32,161 px；前 40 条结果在查看面板里打开：没有一次面板盖住页头或页脚，没有弹出窗口，31 封显示排版，9 封显示文字（纯文本邮件）；
  - 改过的 Dash 应用 nginx 配置通过了 `nginx -t`（在临时前缀上的语法检查；没有重新加载 nginx）。
- **0.1.6 已验证（2026-12-03）：** 深色邮件、"在 Outlook 中打开"和附件的打开方式（见 [docs/web.md](docs/web.md)）：
  - `gofmt`、`go vet` 和 `go test ./...`：473 个测试通过，没有数据库时跳过 53 个（数量包含子测试）；没有再运行 PostgreSQL 的测试，因为没有改动任何 SQL；
  - 邮件的深色版本（`internal/mailhtml`）：覆盖整个色彩立方体的网格上的 5,832 种文字颜色，每一种与深色页面的对比度都不低于 4.5；这个网格里的每一种背景色都变成深色（OKLab 亮度不超过 0.51），每一种边框都看得见，八种样本品牌色的色相保持在 6 度以内；样式表、`style` 属性、`bgcolor` 和 `<font color>` 里写的颜色（颜色名、`#rgb`、`rgb()`、`hsl()`、`windowtext` 这类系统颜色、渐变、`!important`；`url()`、字符串和注释里的内容不动）按用途被转换；渲染器原有的恶意输入表和它的 Go 模糊测试（30 秒，632,329 次运行，没有发现问题）现在也对深色文档运行；一封 2.2 MB 的邮件，白色版写出用 142 毫秒，深色版用 167 毫秒；
  - 新调用的规则（网页测试）："在 Outlook 中打开"（只有运行程序的那台电脑上的主人：没有登录的人、其他人、在别的电脑上的主人、没有页面自己的请求头的请求、来自其他网站或被标为跨站的请求、不存在的邮件或没有 Outlook 项目的邮件、Outlook 的各种回答，以及没有登录的页面），以及给 Office 的链接（谁能生成、一个链接只对应一个附件、十分钟后失效、随生成它的人的账号一起失效、错误的地址什么也得不到、只发送浏览器绝不会显示的类型）；浏览器显示 PDF 只在文件开头确实像 PDF 时才会发生。每一项保护都逐个拿掉过，都有测试因此失败；
  - **真实的 Outlook**（你正在运行的经典版 Outlook，一封已读的邮件；没有读出或打印任何邮件内容）：新的 `Show` 用一个窗口打开了它，Outlook 报告恰好有一个窗口显示这个项目（是新窗口：3 个窗口，之前是 2 个），之后窗口被关掉，你自己的那两个窗口没有被碰；
  - 页面在 Edge 里（Playwright，对着带虚构邮件的替身服务器，46 项检查，英文和中文，浅色和深色）：框架请求与主题相符的页面，"原始颜色"和"深色配色"按钮，打开邮件时切换主题，纯文本邮件没有这个按钮；给 Office 的链接（地址方案得到完整地址，Office 不带 Cookie 的请求能取到文件），浏览器自带查看器里的 PDF，下载箭头；"在 Outlook 中打开"和数据文件未打开的邮件的提示；没有脚本错误。
- **0.1.7 已验证（2026-12-03）：** 两个存储里同一封邮件的副本（`maillens dedupe`、`sync.skip_duplicates`）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 490 个测试通过、68 个跳过；有临时的 PostgreSQL 18（`MAILLENS_TEST_PG`：专门启动的一次性服务器，用另一个端口，绝不是真实的那台）时 553 个通过、5 个跳过（需要真实 Outlook 的、要主动开启的测试）；数量包含子测试；
  - 这些规则，每一条都逐个拿掉过，都有测试因此失败（对 SQL、引擎和保护措施共做了 20 处改动；同步里"不要把已存储的邮件漏掉"这道保护有两处，两处都拿掉过）：邮箱保留它的邮件，两个数据文件之间则是先进入索引的那个保留；同一个存储里的两封邮件绝不互为副本；没有 Message-ID 或没有送达时间的邮件绝不参与匹配；时间按秒比较，主题比较前 255 个字符；只有保留这封邮件的那条记录读取完整（它的收件人，在数据文件里还有它的排版和附件）时才会删除副本；删除的数量恰好等于报告数出来的数量；同步只会漏掉数据文件里新出现的项目，无法询问时就照常索引，并且数出漏掉了多少；
  - `maillens.exe dedupe` 对着装有 125,000 封虚构邮件的临时 PostgreSQL（一个邮箱和一个数据文件，12,000 份副本）：报告用 0.7 秒，删除用 0.9 秒，第二次删除什么也找不到，133,000 封邮件里的 20,000 份副本在给出 `-allow-mass-delete` 之前被保护措施拒绝（退出码 1），正在运行的同步会拦住删除但不会拦住报告，日志里留下一行计数。
- **0.1.8 已验证（2026-12-03）：** 你自己发出的邮件的发件人（`maillens fixsenders` 和同步的补全）、结果里的标记，以及让出位置的查看面板（见 [docs/web.md](docs/web.md)）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 510 个测试通过、87 个跳过；有临时的 PostgreSQL 18（`MAILLENS_TEST_PG`：专门启动的一次性服务器，用另一个端口，绝不是真实的那台）时 592 个通过、5 个跳过（需要真实 Outlook 的、要主动开启的测试）；数量包含子测试；
  - **真实的 Outlook，只读**（正在运行的经典版 Outlook；只数数：没有打印或保存任何姓名、地址或文字）：缓存邮箱的"已发送邮件"文件夹里 138 项中有 126 项没有发件人的 SMTP 地址（138 项的地址类型都是 EX，只有 12 项带有 `PR_SENDER_SMTP_ADDRESS`），而这 126 项的 Exchange 地址全是账号自己的；其他文件夹的 2,089 项都有 SMTP 地址，所以缺口只在账号自己发出的邮件里。改动之后，对 5 个邮件文件夹（2,228 项）做一次完整扫描，每一项都有发件人地址（149 项是账号自己的，其中 126 项以前没有），并且把这个邮箱第一次同步到一个临时 schema 里（2 分 24 秒；对 Outlook 只是读取），每封邮件都存下了它的发件人地址，这 149 封邮件的相关人里也有账号的地址。把 0.1.7 留下的状态模拟出来（在临时 schema 里去掉这 149 封邮件的发件人地址，并把发件人从相关人里去掉）之后，一次完整同步把 149 封都补上了，而且没有读取任何邮件（16 秒：不变 2,228，补全发件人地址 149），再把其中 126 封清空，`maillens fixsenders` 发现这 126 封的姓名全都是账号的地址在索引里已有的姓名，并改动了它们；
  - 这些规则，每一条都逐个拿掉过，都有测试因此失败（对行的转换、计划、引擎、SQL、网页层和命令共做了 40 处改动；按设计本来就是多余的检查是成对拿掉的）：只有账号自己的 Exchange 地址（不区分大小写地比较）会得到账号的地址，别人的绝不会，项目自己带有 SMTP 地址时也绝不会代替它；索引里已知的发件人绝不会被替换，不论是同步、没有地址的重新读取，还是 `fixsenders`；发件人加入这封邮件的相关人（谁能看到它），并且没有人离开；`fixsenders` 除非给出 `-all`，只改姓名是主人的地址在索引里已经使用过的那些邮件，不带 `-apply` 时只显示，并且改动的数量恰好等于报告数出来的数量（有一封改不了它就停下，什么也不改）；一个人在一封邮件里是什么身份（发件人、收件人、抄送、密送，或者只是相关）按这个顺序决定，地址不区分大小写，密送名单既从 JSON 里读，也从保存它的那一列里读；
  - 用这份源码编译的 `maillens.exe` 对着临时的 PostgreSQL：`maillens check` 对着真实 Outlook 显示新的一行 `own address: ok`；`maillens fixsenders` 对着装有 60,000 封虚构邮件的临时 PostgreSQL（正文约 1.5 KB，6,666 封没有发件人地址）：报告用 0.3 秒，把地址给姓名是主人的 532 封用 0.5 秒，再用 `-all` 给其余的 6,134 封用 2.1 秒，第二次运行没有什么可改的，没有 `auth.owner_email` 也没有 `-as`、或者给的文本不是地址时，它拒绝运行（退出码 2）；
  - 页面在 Edge 里（Playwright，对着装有虚构邮件的替身服务器，窗口宽 3840、2560、1920 和 1366 像素，浅色和深色，英文和中文）：打开邮件时搜索框和列表向左移动，关闭后移回来（2560 像素时移动 410 像素，列表在面板前 140 像素处结束；1920 时页面收窄到剩下的空间，紧贴面板；1366 时面板和以前一样盖住页面），两种主题下标记都清晰可读，使用手册里也展示了这些标记。
- **0.1.9 已验证（2026-12-03）：** 同一个存储里同一封邮件出现两次（`maillens dedupe` 和 `sync.skip_duplicates`）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 531 个测试通过、96 个跳过；有临时的 PostgreSQL 18（`MAILLENS_TEST_PG`：自己的一次性服务器，用另一个端口，绝不是真实的那个）时 622 个通过、5 个跳过（需要真实 Outlook 的那些主动开启的测试）；数字包含子测试；
  - **真实的 Outlook，只读**（正在运行的经典版 Outlook；只有数量和事实：没有打印也没有保留任何姓名、地址或文字）：在主邮箱里（5 个邮件文件夹，2,228 项）有 10 封邮件出现了两次，总是"已发送邮件"里的一份，加上另一个文件夹里晚 0 到 81 秒到达的一份，这 10 对的 Message-ID、主题和正文都相同，大小也全都不同（另外 11 组发件人、主题和分钟都相同、但 Message-ID 不同的项目，其中 10 组正文不同，所以不去动它们）。把这个邮箱第一次同步到临时 schema 里、并且 `sync.skip_duplicates` 关闭时，全部 2,228 项都进了索引（4 分 54 秒；对 Outlook 只是读取）；`maillens dedupe` 恰好把这 10 封找出来作为副本，全部在邮箱里，全部属于"被投递了两次"，并且把它们删除了（剩下 2,218 封）；之后在设置开启的情况下对这个索引做一次完整同步，没有索引任何新的东西，并且漏掉了这 10 封（34 秒：不变 2,218，漏掉的副本 10），所以删除是持久的；在设置开启的情况下，把邮箱第一次同步到另一个临时 schema 里，索引了 2,218 封、漏掉 10 封（5 分 31 秒：两次运行期间电脑上都还有别的工作在进行，所以这些时间说明不了比较的代价；比较的代价是把这 10 对的 20 个项目的正文再读一遍），而且两个索引里恰好是同样的 2,218 封邮件，是通过两条不同的路得到的（引擎里新项目的顺序，和 SQL 的窗口函数）；
  - 这些规则，每一条都逐个拿掉过，都有测试因此失败（对 SQL 和引擎做了 35 处改动）：什么让一封邮件成为同一封（Message-ID、主题和完整的正文；不看时间，也不看大小）、保留它的那条记录的顺序（邮箱，然后是最先到达的，然后是最先进入索引的）、读取失败的记录不参加匹配、只有保留这封邮件的记录读取完整副本才会被删除、副本的相关人并入留下那条记录的相关人、报告里的数字（删除的、属于同一个存储的、暂缓的、差一点就匹配的）；在同步里：对索引的询问（排序、项目不是它自己的副本、不完整的记录不算数、主题、正文）、新项目的正文与索引以及与其他新项目的比较、读不出正文的项目照常索引、已经存储的记录绝不被漏掉，以及两种漏掉副本的办法都会被数进去；
  - 用这份源码构建的 `maillens.exe` 对着临时 PostgreSQL：`maillens dedupe` 对着装有 60,000 封虚构邮件的临时 PostgreSQL（正文约 1.5 KB；一个 22,000 封的邮箱和一个 38,000 封的数据文件：12,000 封是邮箱邮件的副本，2,000 封在邮箱里被投递了两次，3,000 封在数据文件里被投递了两次）：报告数出 17,000 份副本（邮箱里 2,000 份，数据文件里 15,000 份，其中 5,000 份与保留这封邮件的记录在同一个存储里），用 0.4 秒；不加 `-allow-mass-delete` 时，保护措施拒绝删除 60,000 封里的 17,000 封；删除用 1.1 秒，剩下 43,000 封（每一份发送的副本都在，没有一份投递的副本）；第二次运行没有什么可删的；同步对 1,000 个带正文的项目提出的询问用 8 毫秒（Message-ID 上的索引扫描）。
- **未验证：** 真实 `.pst` 的只看变化扫描和附件保存（测试时文件被别的进程占着，Outlook 跳过了这个存储）；整个真实索引（约 48,800 封邮件）的附件（只在约 2,250 封邮件的邮箱和抽样上测量过）；连接用户自己启动的 Outlook（`GetActiveObject`；测试用的是 maillens 自己启动的 Outlook）；`serve` 连续运行几天；跳过隐藏附件的规则（测试造不出隐藏附件：Outlook 会重新计算该标志）。0.1.4 方面：读取真实 Exchange 邮箱里收件人的地址（纯逻辑部分有单元测试；COM 部分有需要主动开启的 `TestOutlookRecipients` 和 `maillens check` 的 `recipients` 行，这两项需要你的 Outlook）、通讯组列表（成员不会被展开）、收件人阶段在约 48,800 封邮件的真实索引上要花多久、真实的 Dash 应用、Windows 单点登录服务和 Redis、真实的反向代理、页面在 Edge 以外的浏览器里的样子，以及有真实头像服务器时的样子。0.1.5 方面：**未读**的邮件（测试所用的邮箱里没有：已读标志是从真实的行里读出来的，但从未见过它被清零；请在 Outlook 里把一封邮件标为未读再运行 `maillens check`，它的 `layout` 行会在读到的邮件中数出未读的邮件）、大型共享 `.pst` 上的排版阶段（只测量了缓存的邮箱）、Dash 应用真实的 nginx 和它真实的头像文件（测试用的是替身），以及不是来自这个邮箱的邮件。0.1.6 方面：用**真实 Office** 通过 `ms-excel:`、`ms-word:`、`ms-powerpoint:` 打开文件（服务器一侧有测试，这些地址方案也已注册在这台电脑上，但没有打开过任何 Office 窗口：Office 是否接受这个地址、是否把 `ofv` 当作只读副本、是否用受保护的视图打开，以及浏览器会问什么，取决于这台电脑的 Office 和安全区域设置）、**真实邮件**的深色版本（在 Edge 里只看过虚构的邮件，所以现实中那些奇怪的邮件——透明底的黑色图片、用图片做背景——的效果没有看过），用这个按钮打开一封**未读**邮件是否会在 Outlook 里把它标为已读（实机测试用的是已经读过的邮件，所以邮箱保持原样），以及 Edge 以外的浏览器。0.1.7 方面：真实的索引（没有对它运行过任何东西：不带 `-apply` 的 `maillens dedupe` 会显示它有多少份副本，并且不改动任何东西）、Outlook 把邮件复制进 `.pst` 时副本是否保留 Message-ID、送达时间和主题（已知移动会保留前两项，见 AGENTS.md；复制进 `.pst` 没有试过），以及真实 Outlook 上带 `sync.skip_duplicates` 的同步（引擎是用假的 Outlook 运行的）。
- **0.1.8 未验证：** 真实索引上的 `maillens fixsenders`（SQL 在临时服务器上用几行数据跑过；主人那次计数里数据文件的 11,824 封邮件要花多长时间没有测量：每封被改动邮件的搜索列都要重新生成）、这些邮件是不是都是主人的（报告会数出姓名是主人的那些，并为此列出其他姓名）、在真实邮箱上让同步补全发件人并整体跑进真实索引（扫描在真实 Outlook 上看过，只数了数）、不是 Exchange 账号的账号，以及你自己屏幕和缩放比例下的标记和布局（只在上面这些尺寸的 Edge 里看过）。
- **0.1.9 未验证：** 真实索引上的 `maillens dedupe`（没有对它运行过任何东西：报告会显示有多少封邮件在索引里出现了两次、在哪些存储里；注意 0.1.7 数出来并放着不管的那些重复，即同一个存储的两个文件夹里时间相同的同一封邮件，现在也是副本了，所以有意放在两个文件夹里的邮件在索引里只算一封），真实的数据文件里被投递两次的邮件，两条记录的正文是否相同（规则要求正文相同：在邮箱里 10 对全都相同），对大型 `.pst` 第一次同步时 `sync.skip_duplicates` 花的时间（Message-ID 和主题上有对应的项目会多读一次，用来比较正文），以及被漏掉的投递副本在 Outlook 里读邮件的人看来是什么样子（它还在那里，未读的仍然未读：网页不显示它）。
- **0.2.0 已验证（2026-12-03）：** 结果的数量、总页数和跳转到某一页：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 540 个测试通过、101 个被跳过；有临时的 PostgreSQL 18（`MAILLENS_TEST_PG`：专门起的一次性服务器，用另一个端口，绝不是真实的那个）时 636 个通过、5 个被跳过（需要真实 Outlook 的、需主动开启的测试）；数量包含子测试；
  - 对这台服务器的 SQL：搜索的每一种形态（按相关度、按日期、最新的在前）在第一页、中间一页、最后一页、超出末尾的一页以及什么也没找到时的总数；用从 1 到大于结果数的各种每页数量翻遍每一页（每封邮件只出现一次，每一页给出同一个总数）；每一个过滤条件；以及在邮箱主人、三个人、别人和没有人的范围里搜索，所以这个数字绝不会数到不属于他们的邮件；只对最新的匹配结果排了序的按相关度搜索会说明这一点（`5,000+`）；
  - 规则，每一条都逐个拿掉并看到有测试失败（对 SQL 和网页层做了 18 处改动）：计数带着搜索的范围和每一个过滤条件以及排序的数量上限，页面自己能说出总数时就不数，只有它说不出时才用一条语句去数，响应里的数字（已送出的这一页会纠正计数；页数向上取整；超出末尾的一页说明结果到哪里为止），以及页码的上限；
  - **在 Edge 里看页面**（Playwright，对着装有虚构邮件的替身服务器，窗口宽度 1500、760、520 和 420 像素，浅色和深色，英文和中文）：结果上方的一行说明有多少封邮件；翻页按钮在列表上方和下方；输入页码后按回车或点**跳转**就到那一页（一次请求）；太大的数字到最后一页，小于 1 的到第一页，带小数的数字向下取整，空的输入框或者已经打开的那一页的页码不会发出请求；地址里的页码超出末尾时显示最后一页；只有一页时没有翻页栏；按相关度搜索（12,000 封里排了 5,000 封）显示 `5,000+` 和 100 页，按最新优先排序则显示全部 12,000 封和 240 页；两端的按钮是禁用的；控制台没有错误。这是手工看的：页面的脚本没有自动化测试；
  - 检查中发现的 0.1.8 的一个排版错误：在没有任何一条结果带身份标记的页面上（没有人登录，或者账号没有地址），标记的空位会占掉网格里的一格，把发件人和正文挤出它们的列；现在只有当页面上其他结果带标记时它才存在（用构建出来的程序在临时 schema 上、在 Edge 里看过：130 封虚构邮件，真实的处理函数和真实的 SQL，两种语言；测试只检查这条规则在样式表里）；
  - 计数的代价，在装有 50,000 封虚构邮件的临时 PostgreSQL 上测量（正文约 1.5 KB；大小与真实索引相当）：去数的那条语句用 5 到 15 毫秒（最新的邮件：第一次 15 毫秒，之后 6 到 7 毫秒；一个常见词按日期搜索的 15,012 个匹配：8 毫秒；只能看到十分之一邮件的人：6 毫秒，带一个常见词 12 毫秒），所以最新邮件的一页连同它的数量一共用 12 到 25 毫秒，一个常见词按日期搜索用 22 毫秒；按相关度搜索不运行这条语句（它的每一行都带着这个数量：它的 77 毫秒是排序，和以前一样），最后一页、什么也没找到的搜索、一页就放得下的搜索（一个罕见的词：0.5 毫秒）也都不运行。
- **0.2.0 未验证：** 真实索引上的这些页面（没有对它运行过任何东西：计数和已经测量过的计数是同一类语句，只在虚构的数据上测过）、比测量时大得多的索引上计数所用的时间、在你自己的屏幕和缩放下的页面（只在上面这些尺寸的 Edge 里看过），以及用读屏软件或只用键盘（输入框和按钮按页面的顺序可以到达，在输入框里按回车就会跳转）。
- **0.2.1 已验证（2026-12-04）：** 未读邮件通知（`hooks.unread_notify`、`smtp` 部分、`maillens hook`）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 604 个测试通过、112 个被跳过；用临时 PostgreSQL 18（`MAILLENS_TEST_PG`：自己的一个用完即弃的服务器，在另一个端口，绝不是真实的那个）时 710 个通过、6 个被跳过（需要真实 Outlook 的、要主动开启的测试）；计数包括子测试。0.2.1 没有改动的一个包里的一个测试，`internal/attach` 的 `TestADamagedCopyIsReplaced`，在一次完整运行中失败过，在对它的 6 次重复运行中也有 2 次因重命名文件时"Access is denied"（Windows 一时占着这个文件）而失败，而在给出上面计数的完整运行中是通过的；
  - 对那台服务器的 SQL：一个存储的一个文件夹里、在这个时间窗口内的未读邮件（恰好等了那么久的邮件算在内，恰好和最长时限一样旧的邮件不算），从旧到新，数量上限，正文开头按字符而不是按字节计数，只对主人；决定（每个 hook 对每封邮件一条，第一条保留，别的 hook 看不到，随邮件一起删除）；最近一小时的通知按通知而不是按邮件计数；两个会话之间的锁，以及释放之后别的会话可以取得它；已经有邮件的版本 4 数据库的升级（什么也不改动，什么也不重新扫描，通知马上就能找到未读邮件）；
  - mailer 对着一个假的邮件服务器（`internal/mailer/mailertest`）：在登录和发邮件之前先 STARTTLS，从第一个字节起 TLS，PLAIN 和 LOGIN，口令绝不在没有加密的连接上发送，没有提供 STARTTLS 时不退回明文，错误里有阶段和代码而没有服务器说的任何话，被拒绝的登录，不被信任的证书，头部里的换行，头部里只有裸地址，永远不回答的服务器，被取消的发送，正文里的点号行和中文；
  - 通知本身用假 Outlook、假数据库和假邮件服务器：一封邮件只通知一次（重启之后也一样，记录没能做成时也一样），时间窗口和它的两端，期间已读、被移动或删除的邮件，只有收件箱（找到它、再问一次、改名时跟随），Outlook 没在运行，自己的地址的邮件，一次通知二十封邮件，一个小时的上限，尝试和放弃，两个进程同时检查，试运行，以及邮件的任何内容都不会进入日志或错误；
  - 这些规则，每一条都逐个拿掉并看到有测试失败：对通知、通知的文字、SQL（以及版本 4 的数据库升级到 5）、mailer、设置和命令做了 134 处改动。第一轮的 132 处抓住了 115 处；其余的 6 处是脚本的错误（改后的代码编译不过），11 处是真正的缺口：其中 7 处加了或加强了测试（地址的截断、通知显示的正文与数据库交出的正文的对比、再也找不到的收件箱、试运行的保护、头部被拒绝的原因、头部里的裸地址、释放后对别的会话也释放了的锁），3 处是永远走不到的分支，已经删除，命令的试运行则干脆不再交给它任何邮件服务器；第二轮全部抓住；
  - 用这份源码构建的 `maillens.exe`（`.\scripts\build.ps1`）对着第二个、独立的假邮件服务器（为此另用一种语言写的一个小的 SMTP 应答程序，在本机的一个端口上）：`hook -test` 发出的邮件，Python 的邮件解析器能读（头部都是 ASCII，主题是编码字，正文是 base64，英文和中文并排，里面没有任何邮箱的内容）；没有提供的 STARTTLS、被拒绝的连接、以及在没有加密的连接上登录，都被拒绝，并说明原因，不带地址。
- **0.2.1 未验证：** 真实的邮件服务器（没有给任何真实的服务器发过邮件：SMTP 只对着假的试过，`maillens hook -test` 是第一次真实的尝试）；你真实 Outlook 的收件箱和其中邮件的已读状态（需要主动开启、只读的测试 `TestOutlookInboxAndReadStateOfTheRunningMailbox` 能编译，也通过了 `go vet`，但**没有运行**：它要用你正在运行的 Outlook，所以收件箱的路径是否就是索引里保存的路径，以及未读邮件的那个标志是否真的是清零的（真实数据里从来没有见到过），在运行它之前都还没有答案）；真实索引上的 `maillens hook -dry-run`；打开通知之后 `serve` 连续运行几天；由 `outlook.start_if_needed` 启动的没有窗口的 Outlook（通知连不上它）；一封通知在你真实邮件上要花的时间（它是按同步间隔估计的，没有测量）；以及通知在你自己邮件客户端里的样子（它是 UTF-8 的纯文本，用 base64 编码）。
- **0.2.2 已验证（2026-12-04）：** 登录你自己网络里没有加密的邮件服务器（`smtp.security` 为 `none`，并带用户名和口令）：
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 609 个测试通过、112 个被跳过；用临时 PostgreSQL 18（`MAILLENS_TEST_PG`：自己的一个用完即弃的服务器，在另一个端口，绝不是真实的那个）时 715 个通过、6 个被跳过（需要真实 Outlook 的、要主动开启的测试）；计数包括子测试；
  - mailer 对着假邮件服务器（`internal/mailer/mailertest`）：对本机上的服务器，不加密地用 PLAIN 和 LOGIN 登录（登录只发一次，是明文，邮件被收下）；对私有地址上的服务器，用测试的一个接缝让连到假服务器的连接带上它应该有的远端地址（10.x、172.20.x、192.168.x、100.100.x、fd12::，以及写成 IPv6 的 IPv4 地址）；错误的口令（被拒绝，错误里有阶段和代码，既没有口令，也没有服务器说的话）；对不在私有网络里的地址上的服务器，PLAIN 和 LOGIN 都完全不发口令（公网的 IPv4 和 IPv6 地址、172.32.x、100.128.x、11.x、写成 IPv6 的公网 IPv4 地址、0.0.0.0、没有网络地址的连接）：服务器看不到登录，也收不到邮件；一张表，17 个是本机或私有网络的地址，19 个不是，每条边界的两侧都有（172.15 和 172.32、100.63 和 100.128、192.167 和 192.169、169.253 和 169.254）；加密的连接上的登录，不管服务器在哪里；设置（`none` 加登录，对主机名、地址和 `::1` 都有效；用户名和口令仍然要成对出现，`starttls`、`tls`、`none` 之外的词仍然被拒绝）；
  - 规则，逐个拿掉，看有测试失败：对 mailer、设置和命令的 66 处改动，其中 17 处是这个版本新加的（起决定作用的地址、每一类算作私有的地址、100.64.0.0/10 的边界、写成 IPv6 的 IPv4 地址、没有网络地址的连接、两种登录方式、PLAIN 的身份部分、已经从设置里拿掉而且必须保持拿掉的那项拒绝、没有 STARTTLS 的服务器的提示），每一处都被发现了。三处较早的改动因为它们所改的代码被有意替换或去掉，要重写或舍弃。另外 82 处改动（关于通知、文字和 SQL 的）没有再运行：那些部分没有任何改动；
  - 由这份源代码构建的 `maillens.exe`（`.\scripts\build.ps1`）对着 0.2.1 里那个独立的假邮件服务器（另一种语言写的一个小 SMTP 应答程序，现在带登录），`security` 为 `none` 并带登录：服务器提供 PLAIN 和 LOGIN 时用 PLAIN，只提供 LOGIN 时用 LOGIN（两种情况邮件都被收下），错误的口令（服务器回答 535，什么也没发出，错误里只有代码），服务器没有提供登录（错误在任何东西发出之前就说明了这一点），服务器要求登录而没有设置登录（错误里有代码 530）；口令不在程序的任何输出里。
- **0.2.2 未验证：** 真实的邮件服务器（没有给任何真实的服务器发过邮件；和真实服务器唯一的接触，是只读地看它提供什么：它的问候和对 EHLO 的回答，没有登录，也没有邮件），所以你的服务器是否接受这种登录，要用 `maillens hook -test` 来试；"0.2.1 未验证"里列出的一切仍然成立。`none` 时口令在你的网络里以明文传送：这是没有加密的服务器的代价，程序只把它发给私有网络的地址。
- **0.2.3 已验证（2026-12-04）：** 邮件服务器用不了时不再丢邮件，以及通知的第一次真实运行：
  - 第一次真实运行（主人自己的 `serve` 在 14:58 到 16:10 的日志，以及主人当天的说明）：0.2.1 的通知找到了收件箱里 3 封真实的未读邮件，把它们和索引里保存的收件箱路径对上了，Outlook 也确认它们仍是未读：所以收件箱的路径和未读标志在真实邮件上是对的，这是"0.2.1 未验证"里列出的两点。随后主人的邮件服务器（没有 TLS，要登录）因为缺少 STARTTLS 被拒绝，三封邮件在三分钟内被放弃。用 0.2.2（`smtp.security` 为 `none`，带登录）时，`maillens hook -test` 发出了测试邮件，删除那三封被放弃的邮件的记录之后，另一个邮箱里收到了关于它们的真实通知（主人的说明）；
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 619 个测试通过、112 个被跳过；用临时 PostgreSQL 18（`MAILLENS_TEST_PG`：自己的一个用完即弃的服务器，在另一个端口，绝不是真实的那个）时 725 个通过、6 个被跳过（需要真实 Outlook 的、要主动开启的测试）；计数包括子测试；
  - 通知对着假 Outlook、假数据库和假邮件服务器：服务器的 12 种失败（没有东西在监听、没有人应答、没有提供 STARTTLS、问候被拒绝、没有提供登录、登录的临时失败、发件人或收件人被拒绝、对数据的临时应答、连接断了、发送被取消、包着其中一种的错误）在十次检查里都不消耗尝试，不做任何决定，也不放弃任何邮件，服务器恢复后这封邮件只被通知一次；比最长时间更旧的邮件仍然永远不会被通知；对正文的永久拒绝（对数据的 5xx 应答）、没人预见到的错误、以及不认识的阶段都算数，三次之后放弃这封邮件；一封邮件的尝试次数不会因为中间服务器的一次失败而丢掉；永久被拒绝的登录试一次，然后搁置整整 30 分钟（29 分 59 秒：不问，30 分钟：再问），期间不放弃任何邮件，期间被读过的邮件仍然被记录为已读，而其他任何故障每次检查都会再试；不变的故障只警告一次，中间的检查只安静地记一笔，它的文字变了，或者在平静的一次检查之后又开始，才再警告；
  - mailer 对着假邮件服务器：一张 23 对阶段和代码的表，每条边界的两侧都有（499 和 500、599 和 600），八个做出这些失败的真实对话（没有东西在监听、没有人应答、收件人被拒绝、对数据永久拒绝和暂时拒绝、登录被拒绝、没有提供 STARTTLS、没有提供登录），以及一次被取消的发送；
  - 规则，逐个拿掉，看有测试失败：对通知（60）、通知的文字（13）、mailer（50）、设置（22）和命令（11）的 156 处改动，其中 32 处是这个版本新加的（分类的使用、30 分钟和它的边界、什么会让服务器被搁置、错误的文字、重复故障的日志、分类的每一个阶段以及它的边界两侧），每一处都被发现了。三处较早的改动要重写，因为它们所改的代码被改了措辞、被简化了，或者现在在两处存在，对"什么会进入日志"的测试也因第二处而加宽了。SQL 的 23 处改动没有再运行：存储层没有任何改动；
  - 由这份源代码构建的 `maillens.exe`（`.\scripts\build.ps1`）对着 0.2.1 里那个独立的假邮件服务器，试了 0.2.2 的五种登录情形（结果相同）。
- **0.2.3 未验证：** 新规则对着一个真实的、停了或拒绝的邮件服务器（只有假的服务器试过，没有真的把一个中继停下来看）；登录被拒绝之后等 30 分钟，对着真实服务器的情形，以及服务器是否会锁账号（没有试，也不该去试）；需要主动开启的测试 `TestOutlookInboxAndReadStateOfTheRunningMailbox` 没有运行（第一次真实运行已经从日志里显示了同样的东西）；`serve` 打开通知连续运行几天；一封通知在真实邮件上要花的时间（没有测量）；以及通知在你自己邮件客户端里的样子。"0.2.1 未验证"里列出而上面没有提到的，仍然成立。
- **0.2.4 已验证（2026-12-06）：** 邮件服务器的登录名（`smtp.user`）不再像通知自己的地址那样被排除：
  - 原因是在主人真实的索引里找到的，用的是一条只输出两天内每封邮件的发件人类别和结果的查询（主人自己在 pgAdmin 里运行）：9 封邮件里，5 封已被通知，3 封没有决定而且已读，另有 1 封，未读、在收件箱里，来自邮件服务器的登录名，被记成 `skipped`；正在运行的程序的日志里对它只有一行 `skipped=1`；
  - `gofmt`、`go vet` 和 `go test ./...`：没有数据库时 620 个测试通过、112 个被跳过（计数包括子测试；PostgreSQL 的测试没有运行：存储层没有任何改动）；`.\scripts\build.ps1` 构建出 `bin\maillens.exe`，它报告的版本是 0.2.4（测试刚刚单独跑过，所以这次构建跳过了测试）；
  - 规则，拿掉看有测试失败：把 `smtp.user` 放回名单时，修改过的名单测试和新的 `TestTheLoginOfTheMailServerIsNotLeftOut`（是地址的登录名、大写的、前后有空格的，以及不是地址的）都会失败，拿掉它就都通过；之前几轮这样的改动没有再运行，因为只有被排除的地址的名单变了；
  - 这个版本之前被排除的邮件保持它的决定（`skipped`），之后也不会被通知：有了决定的邮件不会再成为候选。
- **0.2.4 未验证：** 对一封来自邮件服务器登录名的真实邮件发出的真实通知（名单测试过，通知以前对着假对象和一次真实运行试过；第一封来自登录名、在收件箱里未读满 10 分钟的真实邮件会显示结果）；邮件服务器是否会把通知的发件人改写成登录名，那样转发回来的通知就会漏过去，只有每小时 30 次通知的上限能结束这个循环（没有看主人的邮件服务器和另一个邮箱）。"0.2.3 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.2.5 已验证（2026-12-13）：** 配置文件里本版本不认识的键会被忽略并列出，不再被拒绝：
  - `gofmt`、`go vet` 和 `go test ./...`（没有数据库：PostgreSQL 和 Outlook 的测试被跳过，它们覆盖的部分没有改动）；
  - 较新版本的键和拼错的键，不论在最外层、某一节里面还是某个 hook 里面，都以路径列出（`postgres.databse`、`hooks.unread_notify.also_to`），认识的键照样生效（包括大小写不同的键，与 Go 的 JSON 解析一致），认识的键如果值不对仍然被拒绝；示例文件里没有程序不认识的键；
  - `gc`、`dedupe`、`fixsenders`、`hook -dry-run`、`sync`、`serve` 和 `run` 各自用这样的文件和一个不应答的数据库启动：每个都在日志里写一条列出这些键的警告，然后继续走到数据库这一步；`check` 的行（一行 `ok` 和一行 `WARN`，文件读不进来时是 `FAILED`）；
  - 对代码做了 26 处改动，逐一测试（严格解析、列表及其顺序、查看节和列表内部、大小写、标签 `-`、路径、`check` 的那一行和那几行、警告，以及命令打开日志的六个地方各自的警告）：每一处都让测试失败。其中一处起初没被发现（`check` 不输出那几行：测试不会完整运行 `check`，因为它会读取 Outlook），所以把 `check` 读取文件的部分移到一个单独的函数里，并加了测试。
- **0.2.5 未验证：** 带这种文件完整运行 `maillens check`（它还会读取 Outlook，所以没有运行；它的那几行单独测试过）；真实的回退。"0.2.4 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.2.7 已验证（2026-12-16）：** Windows 登录用 MailLens 自己的 key（`auth.sso_key`）从登录服务读取结果：客户端、设置和 `maillens check` 的测试；客户端对正在运行的登录服务 0.1.3 和 Redis 5.0（结果只给一次，之后是 "pending"；该服务的日志写明是 `maillens`）。0.2.7 未验证：用 key 从浏览器完成一次 Windows 登录。
- **0.2.6 已验证（2026-12-14）：** `maillens serve` 的自动更新（[docs/auto_update.md](docs/auto_update.md) 第 11 节）：从其他程序搬来的代码及其测试，服务在 launcher 下的测试（新程序被接受后才开始后台工作；被替换的服务立刻让出端口并仍然应答），健康检查接口、设置和 `check -update`；用真实程序连接临时 PostgreSQL、四个客户端一直发请求的演练：0.2.6 换到 0.2.7，旧服务让出端口与新程序开始监听相差 2 毫秒，没有一个请求失败（33,672 个请求）；一个坏的 0.2.8 被退回，它结束后 94 毫秒 0.2.7 重新监听（已到达坏程序的 4 个请求失败），且没有再被尝试，16 项检查全部通过；对新代码做的 22 处改动每一处都让测试失败（docs/auto_update.md 第 11 节）；用测试 key 运行 `scripts\release.ps1`（清单与程序检查的一致）；`gofmt`、`go vet` 和 `go test ./...`，也连接临时的 PostgreSQL 18（`MAILLENS_TEST_PG`）跑过。
- **0.2.6 未验证：** 装着 Outlook、开着同步的真实电脑，切换时的登录和 Redis，用共享文件夹做发布文件夹，服务器上的杀毒软件，切换时前面有反向代理的情况。"0.2.5 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.2.8 已验证（2026-12-18）：** `maillens copyindex`，以及管理员事先建好的 schema：
  - `gofmt`、`go vet` 和 `go test ./...`，也连接临时的 PostgreSQL 18.7（`MAILLENS_TEST_PG`）跑过：一个填好的源（文本里有制表符、换行、反斜杠和 `\.`，id 中间有空缺）的每张表和每个序列在副本里都相同，逐行比较，包括搜索列；副本能搜索，新邮件拿到的是源序列的下一个 id；每一种拒绝（目标里有表、同一个 schema、没有索引、源版本更旧和更新、不认识的表、另一个 schema 里有同一个邮箱（包括绑定出现之前的）、正在同步、正在发通知、没有权限创建 schema 或表（包括事先建好的 schema））和每一种警告（有 maillens 在运行、某个 schema 看不了，包括有表的读权限却没有 schema 使用权限的情况）；中途出错后什么都不留下，连 schema 都没有；两项行数检查通过事件触发器给新表加上的触发器触发到；
  - 对新代码逐一做了 32 处改动：30 处让测试失败；两处没有，与预期一致：只读快照改成读写快照（本来就没有写），以及事务内对目标的第二次查看（只有两次复制同时进行时才有意义）；
  - 构建出的 `maillens.exe` 连接两台临时服务器，用一个编造的 19,998 封邮件（2.3 GB）的索引，目标数据库里还有另一个邮箱：报告什么也不改，并对正在运行的 maillens 给出警告；复制 6 秒后被杀掉，不留下 schema，也不留下会话；完整复制用了 4 分 24 秒（每 15 秒报告进度），每张表和每个序列都相同；`status`、`search` 和 `migrate` 在副本上正常；第二次复制，以及复制一个"从生产库刷新过来的测试库"（与目标数据库另一个索引是同一个邮箱），都被拒绝；另一个索引没有变化；日志里只有计数，没有邮件文本。
- **0.2.8 未验证：** 在真实服务器之间复制，以及在那里需要的时间（编造的索引大部分时间花在目标端的搜索列和它的索引上）；网络慢时的源。"0.2.6 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.2.9 已验证（2026-12-18）：** 一个页面上的多个邮箱（[docs/mailboxes.md](docs/mailboxes.md)）：
  - `gofmt`、`go vet` 和 `go test ./...`，也连接临时的 PostgreSQL 18.7 跑过：登记表（邮箱再次登记时编号和模式不变、不会用掉自增标识的号、所有者修改模式、不存在的邮箱），三个邮箱的搜索，分别以各邮箱所有者、普通人、其他人和没有人的身份，两种排序以及带关键词（同一封邮件在两个邮箱里只出现一次，取这个人自己的邮箱，否则取编号小的；排在前面的邮箱里这个人看不到的副本不会挡住任何东西），已读状态只给所有者，邮件只在范围内能找到（另一个邮箱、不存在的邮箱、不带邮箱的 id、没有邮箱的范围），每个邮箱所有者的状态，跨邮箱的文件夹、分页和总数，旧索引不出现；按邮箱的访问规则；用真实读取器和真实登录的页面：标签、只有所有者能改（且只能从页面脚本改）的模式、邮件中只有所有者才能看到的部分跟着邮件所在邮箱走、每封邮件的附件来自它所在邮箱的文件夹、按所有者分开的状态和缓存、只对本进程邮箱提供的在 Outlook 中打开；
  - 对新代码逐一做了 39 处改动：32 处让测试失败；7 处没有，每一处都是因为还有第二道检查（已读状态在语句里和 Go 里各截一次，什么也不让看的范围在查询里也是 FALSE，来自别的网站的请求已经被登录守卫拒绝，在 Outlook 中打开既检查所有者也检查邮箱）；
  - 用 50,000 和 20,000 封编造邮件测速度：一页 12 到 75 毫秒，单邮箱是 5 到 30 毫秒；这是在改写语句之后的结果，现在会合并各个索引，一页的每一行只查一次（改写前会把所有邮件排序：330 毫秒）；
  - 构建出的 `maillens.exe` 连接临时 PostgreSQL、一张编造账号的表和 Dash API 的替身，运行两个 `serve`：一个是开启登录、对应共享邮箱的页面，一个是不开登录、对应私有邮箱的"个人电脑"（19 项检查全部通过，跑了三遍）：两个邮箱都带着名字和模式登记，每个人看到规则允许的内容，所有者把自己的邮箱改成共享再改回来，其他人随之看到或看不到，每个邮箱的附件来自它自己的文件夹，每个所有者的状态，`maillens status` 显示登记表，不开登录的页面只显示自己的邮箱，日志里没有主题；页面在 Edge 中的样子（结果上的标签、状态对话框里的选择）。
- **0.2.9 未验证：** 真实服务器、真实账号，以及在这种页面上的 Windows 登录；放在另一台电脑共享文件夹上的附件文件夹（测试用的是本地文件夹）；在真实索引上搜索需要的时间。"0.2.8 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.3.0 已验证（2026-12-18）：** 按单封邮件分享（[docs/mailboxes.md](docs/mailboxes.md) 第 5 节）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，连接临时的 PostgreSQL 18.7 跑过：带分享对象的范围条件；分享给一个人、分享给别人、分享给所有人（包括没有地址的账号），私有邮箱和共享邮箱里的分享，只有被分享的人能看到，看不到所有者的已读状态，按日期和按相关度，在计数和文件夹里；给所有者和给其他人的标记；在两个邮箱里且有分享的同一封邮件（只显示一次，取排在前面的邮箱）；只有请求里每封邮件所在邮箱的所有者才能分享，要么全部完成要么什么都不做，对象必须有效；对一个人取消和全部取消；分享随邮件一起删除，`dedupe` 把副本的分享转到保留的那封邮件上；没有分享表的索引照样显示并拒绝分享；带对象的访问规则；按姓名、地址或工号在有效账号里找人；用真实读取器和真实登录的页面：只有索引能保存分享的所有者才有分享控件，每一种拒绝（没登录、没有请求头、来自别的网站、什么都不拥有的人、别的所有者的邮件、没有邮件、没有分享对象、不是地址、没有有效账号的地址（会列出来）、停用的账号），被分享的人看到的邮件（包括附件），分享列表，对话框里的人（不包括所有者自己），分享后立刻更新的计数，日志里没有地址和主题；
  - 对新代码逐一做了 42 处改动：40 处让测试失败（其中三处最初写得编译不过、三处最初没被发现并为它们补了测试）；2 处没有，与预期一致：处理函数里对页面请求头的检查（登录守卫也会检查），以及一个不会失败的语句的错误检查；
  - 用三个邮箱共 70,000 封编造邮件测速度：带分享时（1,000 封分享给所有人、一个邮箱里 5,000 个分享）一页 4 到 43 毫秒，不带分享 2 到 15 毫秒；
  - 构建出的 `maillens.exe` 连接临时 PostgreSQL、一张编造账号的表和 Dash API 的替身，运行一个开启登录的页面和一台"个人电脑"，个人电脑的索引一开始是旧版 maillens 的版本（35 项检查全部通过，跑了四遍）：旧索引照样显示，分享被拒绝并说明原因；"个人电脑"的 0.3.0 迁移它之后，页面在 30 秒内提供分享，然后通过页面完成上面分享的每一步，附件来自个人邮箱的文件夹，状态里的计数，分享列表，取消分享；页面在 Edge 中浅色和深色的样子（多选、找到并选中一个人的对话框、标记、双方看到的分享邮件、分享列表）。
  - 顺便发现并修复（0.2.9 的问题）：`copyindex` 会把目标数据库的登记表（`maillens_registry`，里面也有一张 `mailbox` 表）当成索引去读，然后失败；现在只看带 `mailbox_key` 列的 `mailbox` 表。`scripts\build.ps1` 现在一次只跑一个包的 PostgreSQL 测试，因为有三个包共用临时数据库的登记表。
- **0.3.0 未验证：** 真实服务器和账号，页面上的 Windows 登录，在真实账号表上找人（每次查找都读整张表：假定只有几千行），一台电脑的页面上做的分享在另一台电脑的页面上要等它的登记表缓存（30 秒）过期后才生效的情况。"0.2.9 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.3.1 已验证（2026-12-18）：** 分享整个邮箱和**我的分享**页（[docs/mailboxes.md](docs/mailboxes.md) 第 6 节）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，使用临时 PostgreSQL 18.7：一个私有邮箱整个分享给一个人，他在搜索、计数和文件夹里看到全部邮件和以后收到的邮件，看不到已读状态和密送名单，别人都看不到；他不能看索引状态、不能再分享邮件或邮箱、不能改模式；另一个邮箱的所有者不能分享它；错误的对象、"所有人"这个对象、最多 50 人（第 51 个什么都不改）；从一个人立刻收回，从所有人收回；旧版 maillens 留在版本 5 的索引也能整个分享；旧版 maillens 建的登记表在第一次分享时得到这张表，离开登记表的邮箱带走它的分享对象；按对象、文字和分段列出分享，按人计数（所有人排第一），分享给一个人的邮件（从不显示还分享给了谁），一次收回分享给一个人的全部（从不动另一个所有者的分享）；用真实的读取器和真实的登录测试页面和接口：每一种拒绝（没有登录、没有请求头、别的网站、什么都不拥有的人、另一个邮箱的所有者、自己、所有人、没有有效账号的地址、已停用的账号、错误的分段参数），立刻跟着变化的标签和计数，读者能下载附件，所有者和读者的概览，搜索页上给所有者和其他人的链接，单邮箱页面上没有这些，日志里没有地址；
  - 依次对新代码做了 37 处修改：35 处让测试失败（两处一开始写错了，三处起初没有被发现，补了测试：旧索引的整个邮箱、计数里所有人排第一、读者的缓存键）；2 处没有，符合预期，因为每处都还有第二道检查（"所有人"这个对象会被登记表和页面再次拒绝，缓存计数器旁边的键本来就会变）；
  - 构建出的 `maillens.exe` 连接临时 PostgreSQL、一张编造账号的表和 Dash API 的替身，运行一个开启登录的页面和一台"个人电脑"（46 项检查全部通过，跑了三遍）：通过页面完成上面每一步，以后收到的邮件，两个邮箱里的同一封邮件只显示一次，整个邮箱收回后分享给所有人的邮件仍然可见；在 Edge 中浅色和深色、中文和英文：所有者的分享页，找到一个人的对话框，按人筛选的列表和从他收回一个分享，用名字旁边的 × 收回一个读者，在那里改模式，什么都不拥有的人的页面，点主题在搜索页打开邮件，页面没有错误。
- **0.3.1 未验证：** 真实服务器和账号；同一个数据库上 0.3.0 和 0.3.1 的页面同时存在的情况（旧页面对整个邮箱的分享对象什么都不显示）。"0.3.0 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.3.2 已验证（2026-12-18）：** 客户端（[docs/client.md](docs/client.md)）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，使用临时 PostgreSQL 18.7：引擎用一个 JSON 文件模拟的 Outlook，通过网页的接口同步（两轮：新增、修改和删除的邮件、收件人、HTML、附件只上传一次、按 MD5 再次认出）；同步锁变成租约（第二个客户端等待，没有租约或拿别人索引的租约写入被拒绝，过期的租约结束，下一次加锁立即接手）；不是这个索引的邮箱；已经消失的邮件；登录（只有带客户端请求头时才能用会话换令牌；未登录、不被允许、伪造的、被收回的、太久没用的令牌，已停用或没有地址的账号，网页关闭客户端）；设置（错误的模式和位置、给网页的文件夹只能是共享路径、修改模式、登记表里的所有者和电脑）；上传（只能在租约下、只接受 uid 所指的文件、大小上限）；网页的程序及其 SHA-256；应用（密码和 Windows 登录、用窗口语言显示的拒绝原因、用 DPAPI 保存令牌、结束会话、设置、向 Outlook 要的数据文件、开机启动的开和关、立即同步、网页收回令牌、退出登录）；窗口页面（密钥、请求头、Host）；更新（只更新到更新的版本，版本、SHA-256 或长度不对的程序被拒绝且不留下，替换，清理）；
  - 依次对新代码做了 36 处修改：33 处让测试失败（其中 9 处一开始写得编译不过，2 处起初没被发现，补了测试或改正了测试：没有地址的账号、窗口页面的 Host）；3 处没有，符合预期：上传大小的第二道检查、下载被截断的第二道检查，以及重复上传网页已有的文件（只多花时间）；
  - 构建出的程序（一个从 JSON 文件读 Outlook 的测试构建）连接临时 PostgreSQL、一张编造账号的表和 Dash API 的替身：一个接受客户端的网页，客户端用 `client -ui-only` 启动并在 Edge 中操作（23 项检查全部通过，跑了三遍）：窗口打开时是登录页，带着 `config\client.json` 的网页地址；错误的密码；不被允许的人；带着 Outlook 邮箱名称和数据文件的设置；同步（schema 被创建并登记为本人、私有，附件上传后能从网页下载，别人看不到）；立即同步；设置；中英文；网页以 0.3.3 重启后客户端跟随更新（下载、检查、替换、重新启动，登记表显示 0.3.3）；退出登录（令牌被收回，开机启动关闭；用的是注册表里的测试项）；日志里没有主题和令牌；没有配置文件时双击打开真实的 WebView2 窗口、通知区域图标、第二次启动立即结束。
- **0.3.2 未验证：** 真实服务器、接口前面的 nginx、通过客户端读真实的 Outlook（引擎就是 `sync` 用的那个，已经验证过）、从客户端做 Windows 登录、在另一台电脑和 Windows 10 上运行客户端、程序所在文件夹不能写入时的更新、有人使用通知区域图标（它的菜单没有用测试操作过）。"0.3.1 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.3.3 已验证（2026-12-19）：** 客户端的未读邮件提醒和窗口外观（[docs/client.md](docs/client.md)）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，用临时 PostgreSQL 18.7：带中继的钩子（按编号交出邮件、不读正文；服务器的问题不算尝试次数，不是服务器的问题算邮件自己的，登录被拒后暂停发送），每次检查都告诉窗口；`DueByID`（未读、尚无决定、任何文件夹、只限所有者）；通过网页：提醒的租约和同步的租约互相打不开对方的请求，第二个锁要等，钩子名和 20 封的上限由网页决定，由网页从索引写出的提醒（期间已读、已有决定或属于别的 schema 的邮件不算；来自 `smtp.from` 和提醒收件地址的邮件记为跳过），登录被拒和正文被拒按原样传给客户端，每小时最多 30 封提醒，测试邮件（每小时最多 5 封），没有邮件服务器的网页；客户端：设置的检查，邮件服务器密码用 DPAPI 保存、只对同一个服务器和账号保留（窗口不能谎称已保存），0.3.2 设置的默认值，由网页发送和由自己的邮件服务器（带登录的假服务器）发送提醒，网页收回登录时和退出登录时提醒随同步结束，外观的保存以及在脚本运行之前就放到页面上；
  - 对新代码逐个做了 57 处改动：56 处让测试失败（两处最初写得不能编译；一处最初没被发现并因此改了代码：同步自己结束后窗口还说提醒在运行，现在那时会清掉提醒，并有测试检查）；1 处没有，符合预期：正文字数的第二道上限，数据库还会再限一次；
  - 用构建出的程序（从 JSON 文件读 Outlook 的测试版）对临时 PostgreSQL、一张虚构账号表、Dash API 的替身和一个邮件服务器的替身，在 Edge 里操作客户端（22 项检查全部通过，跑了三遍）：提醒一开始是关的，通过网页发测试邮件，错误的地址显示在按钮旁边，由网页发送关于唯一一封仍未读邮件的提醒（不含太旧、已读和太新的）并只记录一次，窗口里的提醒那一行；然后改为由电脑自己通过带登录的邮件服务器发送（错误的密码连同服务器的回答显示出来，测试邮件，下一封提醒只含新邮件），密码加密保存且不再显示；深色主题和放大文字，重新加载后保持，A− 到最小一档就停，英文；页面没有错误；日志里没有主题、正文、令牌、密码或提醒收件地址。
- **0.3.3 未验证：** 真实服务器和它们的邮件服务器（测试的替身什么邮件都收），客户端的提醒去问真实的 Outlook，真实 WebView2 窗口里的新按钮（页面就是在 Edge 里检查过的那个），0.3.3 的客户端连仍在运行 0.3.2 的网页（这时窗口会说明提醒需要的版本）。"0.3.2 未验证"及更早的"未验证"里列出而这里没有提到的，仍然成立。
- **0.3.4 已验证（2026-12-20）：** 读取每一种项目，以及有未读就通知（[docs/adr](docs/adr/README.md)）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，用临时 PostgreSQL 18：每种消息类别的行，会议的时间、重复方式和地点，报告文本的修复，会议室不算密送，规则改变后只完整扫描一次（直接连接和通过网页），第 7 次迁移，不管谁发的都通知，只排除回到这里的通知，代发方没有列出的邮件不算已通知；
  - 正在运行的 Outlook 16.0（中文界面，只读，只报告数量）：5 个文件夹有 2,555 个项目，扫描读到 2,555 行（以前是 2,270 行）；285 个会议项目（请求、取消、答复、转发通知）全部读到正文、收件人和时间，时间与 Outlook 的本地时间一致，没有失败；从 `.msg` 文件打开的二十种虚构项目（报告、邮件撤回、任务分配、共享、帖子、文档、联系人等）全部能读；
  - 用构建出的程序把这个邮箱同步到临时数据库做了一次升级：先用 0.3.3，再迁移，0.3.3 在迁移过的 schema 上又运行了一次，然后 0.3.4 的第一次运行完整扫描 5 个文件夹、加入 283 个项目（另外 2 个是同一封的副本）、没有删除、没有失败，用时 55 秒；第二次运行只看变化，用时不到 1 秒；
  - 逐个破坏新代码 38 处：35 处让测试失败；2 处没有，说明那两处检查是多余的，已经删除；1 处按预期没有（赋值马上会被网页的回答覆盖）。
- **0.3.4 未验证：** 真实的退信和回执（邮箱里没有；它们的对象用 `.msg` 文件试过，错误的文本只在单元测试里）、真实的邮件撤回、任务分配和共享；对一封真实的未读会议请求发出通知（收件箱里当时没有未读的项目）；真实服务器和客户端的升级；含有这些项目的大 `.pst`。"0.3.3 未验证"及更早列出的内容，凡上面没有提到的，仍然有效。
- **0.3.5 已验证（2026-12-21）：** 客户端按设置每隔几分钟检查一次新版本，填 0 关闭自动更新（[docs/adr/0003](docs/adr/0003-when-the-client-updates-itself.md)）：
  - `gofmt`、`go vet` 和 `go test -p 1 ./...`，用临时 PostgreSQL 18：新设置和 0.3.4 的设置得到默认值，0 保持为 0，超出范围的数字，反复检查及其间隔，网页连不上时窗口会说明而日志只记一次，一次同步后换上新程序；填 0 时不检查也不下载，手动检查后在设置邮箱之前和之后都等本人决定，期间网页又变新或变旧；关闭后再打开；改成别的间隔时从上次检查算起；下载失败后再试并只记一次日志；
  - 构建出的程序（从 JSON 文件读 Outlook 的测试构建）、一个在临时 PostgreSQL 上提供 `maillens serve` 接口的网页，在 Edge 中操作客户端（24 项检查全部通过，用最后的代码又跑了一遍）：两种语言和两种主题下的设置部分，空着的数字被拒绝，保存 0 之后什么都不检查，**立即检查**，同步不会换上新程序，**立即重启**，新程序运行后仍是 0；设为 1 分钟的客户端在网页更新 2 分钟后自己换上（同步每分钟一次）；0.3.4 的客户端自己更新到 0.3.5，之后是 10 分钟；
  - 逐个破坏新代码 26 处：全部让测试失败（其中 5 处起初没有，已补上测试；另有一处检查是多余的，已经删除）。
- **0.3.5 未验证：** 真实的网页和真实的客户端，真实 WebView2 窗口里的这部分设置（页面就是在 Edge 里检查过的那个）。"0.3.4 未验证"及更早列出的内容，凡上面没有提到的，仍然有效。
- **0.3.6 已验证（2026-12-27）：** 发往 Dash 应用的请求用程序密钥签名（[docs/adr/0005](docs/adr/0005-program-key.md)）：`go vet` 和 `go test ./...`，未使用 PostgreSQL；针对替身检查了密钥被拒绝的各种情况、`maillens check` 使用正确和错误的密钥，以及设置中只有密钥、只有盐值和两者都没有的情况。
- **0.3.6 未验证：** 真实的 API 和真实的密钥、s3 上的页面。

## 要求

- Windows，安装并运行着**经典版** Outlook（Microsoft 365 应用，或 Outlook 2016 及更新版本）。"新版 Outlook"没有 COM 接口，无法读取。
- 启动 maillens 的**权限级别必须与 Outlook 相同**：用普通终端，不要"以管理员身份运行"。
- PostgreSQL 12 或更新（测试过 16.4 和 18.7），以及一个数据库和一个能在其中创建 schema 的用户。
- 构建需要 Go 1.27。

## 安装与使用

1. 创建数据库（只需一次；用 pgAdmin，或 PostgreSQL 的 `bin` 文件夹里的 `psql`）：

   ```sql
   CREATE ROLE maillens LOGIN PASSWORD '<自己选一个密码>';
   CREATE DATABASE maillens OWNER maillens;
   ```

2. 配置：把 `config\maillens.example.json` 复制为 `config\maillens.json` 并修改。密码写在 `postgres.password`，或放在环境变量 `MAILLENS_PG_PASSWORD` 里。要保存附件，把 `attachments.dir` 设为一个空间足够的文件夹（50 GB 邮件的索引可能有 20 到 35 GB 附件；相同的文件只存一份）。该文件被 git 忽略。**一个 schema 只放一个邮箱**：每个邮箱用自己的 `postgres.schema`（见"一个 schema，一个邮箱"）。
3. 构建：`.\scripts\build.ps1`（先运行 `go vet` 和 `go test`，再构建 `bin\maillens.exe`）。
4. 在**普通**终端里，Outlook 正在运行时：`bin\maillens.exe check`。加 `-v` 会列出将被索引的存储和文件夹。它只输出数量和耗时，绝不输出邮件文本。
5. 先试一下：`bin\maillens.exe sync -limit 200`，然后 `bin\maillens.exe search <词>`。
6. 完整同步：`bin\maillens.exe sync`。大邮箱要花几个小时。可以按 Ctrl+C 停下，之后继续（会接着处理缺少的部分）；最新的邮件在最前面；邮件的文本先于它的附件变得可搜索；`sync.pause_ms` 可以放慢速度，让 Outlook 保持流畅。
7. 日常使用：`bin\maillens.exe serve` 提供搜索页，**并且在自己的线程里让索引保持最新**，每隔 `sync.interval_minutes` 同步一次；页面会显示这个线程在做什么。要在登录时启动，请在任务计划程序里创建任务：触发器选"登录时"，选"只在用户登录时运行"，并且**不要**勾选"使用最高权限运行"。设置 `outlook.start_if_needed` 后，Outlook 没在运行时 maillens 会自己启动它（没有窗口），在 `serve` 运行期间一直保持，并随 `serve` 一起结束。

打开 `http://127.0.0.1:8765/`（或 `web.listen` 里的地址）。要让其他人打开页面，请设置 `web.base_path`、反向代理和 `auth` 部分：[docs/web.md](docs/web.md)。

## 部署到另一台机器

`.\scripts\release.ps1` 会构建（除非加 `-SkipTests`，否则先测试），并打包出 `release\maillens-<版本>-windows-amd64\` 及其 zip，里面有 `maillens.exe`、`config\maillens.example.json`、本 README、`docs\`（不含没有被选中的标志备选方案 `docs\logo-alternatives.md` 和 `docs\logo-alternatives\`，它们只留在仓库里）和 `BUILDINFO.txt`（版本、提交、日期、SHA256），另有 `release\SHA256SUMS.txt`。`release\` 文件夹被 git 忽略。脚本绝不会复制 `config\maillens.json`（密码在里面）；如果包里会有密码、日志或数据文件，或者那些标志备选方案，它会停下。

在另一台机器上：复制这个文件夹（或解压 zip），把 `config\maillens.example.json` 复制为 `config\maillens.json`，设置 `postgres.host`（运行 PostgreSQL 的那台机器）、密码、**该邮箱专用的 schema**，如果要保存附件还有 `attachments.dir`；然后从普通终端运行 `maillens.exe check` 和 `maillens.exe serve`。只搜索的机器运行 `maillens.exe serve -no-sync`（或 `sync.background: false`）。

## 从 0.3.4 升级

1. 替换网页那台电脑上的 `maillens.exe`；没有迁移。0.3.4 的客户端仍然每小时检查一次，所以会在一小时加一次同步之内跟上；退出后重新启动则马上跟上。
2. 之后客户端**每 10 分钟**检查一次新版本（设置里的"更新"）。**填 0 关闭自动更新**：只有按"立即检查"才会检查，按"立即重启"才会换上（[docs/client.md](docs/client.md)、[docs/adr/0003](docs/adr/0003-when-the-client-updates-itself.md)）。
3. 退回 0.3.4 时设置保留；0.3.4 的客户端保存设置时会丢掉这个分钟数，下次更新后又从 10 开始。

## 从 0.3.3 升级

1. 先替换网页那台电脑上的 `maillens.exe`，客户端会自己跟上。第一次启动时迁移索引（schema 版本 7：`scan_state` 多一列）。
2. **现在读每一种项目**，不只是邮件：会议请求、取消和答复，报告（未送达、已读），邮件撤回，任务分配，日历共享，以及邮件文件夹里的文档（[docs/adr/0001](docs/adr/0001-which-items-and-folders-are-read.md)）。第一次运行会完整扫描每个文件夹，并读入以前漏掉的项目；所需时间是一次每日完整扫描加上读取这些项目的时间。没用的在 Outlook 里删掉，索引会跟着删。不读的文件夹不变。
3. 已经不在 Outlook 里打开的 `.pst`，其中的这些项目之后读不到：请在 Outlook 里打开它一次，等一次同步完成。
4. 会议的正文以"When 时间"和"Where 地点"开头，这样搜索和通知都知道时间和地点。会议按文本显示。
5. **收件箱里有未读就通知**，不管是谁发的（[docs/adr/0002](docs/adr/0002-every-unread-mail-is-told-about.md)）。通知可能比以前多：用 `smtp.from` 地址发信的程序的邮件，以及别人对你的会议请求的答复。早于 `max_age_minutes` 到达的项目不会通知，所以升级不会补发积压的邮件。

## 从 0.3.2 升级

1. 先替换网页的 `maillens.exe`；客户端会自己跟上（它们取用自己网页的程序）。没有索引或登记表迁移：客户端的提醒用的是每个索引自 0.2.1 起就有的 `hook_notice` 表。
2. **客户端的未读邮件提醒**（[docs/client.md](docs/client.md)）：在窗口的设置里，和 `hooks.unread_notify` 一样，由客户端通过给它的邮件服务器发送，或者由网页发送。`clients.notices` 开着（默认）且网页的 `smtp` 一节完整时，网页用它替客户端发送提醒；`smtp` 只用于网页自己的提醒、不想替客户端发送的网页，把 `clients.notices` 设为 `false`。启动日志会说明网页是否替客户端发送。
3. 以前在有配置文件的 maillens 里开着提醒、后来改用客户端的人，要在窗口里重新打开它：客户端不读旧的配置文件。
4. **窗口外观：** 语言切换旁边可以调文字大小（A− / A+）和切换浅色 / 深色。

## 从 0.3.1 升级

1. 替换 `maillens.exe`（开启了 `update.enabled` 时由发布自动完成）。没有索引迁移；登记表在第一次启动时增加 `client` 表（登记表版本 3）。
2. **客户端**（[docs/client.md](docs/client.md)）：个人可以不用配置文件、不用数据库密码，把自己的邮箱同步进数据库。在他们通过的网页上：设置 `clients.enabled`、`clients.allowed`（他们的工号）和 `clients.attachments_dir`，并让反向代理放行 `clients.max_upload_mb` 大小的请求（nginx：`client_max_body_size 110m;`）。给他们一个文件夹，里面有 `maillens.exe` 和 `config\client.json`（从 `config\client.example.json` 复制，写上网页地址），不要放 `config\maillens.json`：双击就打开窗口。
3. 没有 `clients` 一节的网页什么都不变。

## 从 0.3.0 升级

1. 替换页面所在电脑上的 `maillens.exe`（开启了 `update.enabled` 时由发布自动完成）。索引没有迁移。登记表在第一次启动时，或第一次分享整个邮箱时，增加 `mailbox_reader` 表（登记表版本 2）。
2. **分享整个邮箱。** 所有者在新的**我的分享**页（搜索框下面的按钮）把整个邮箱（包括以后收到的邮件）分享给指定的人：[docs/mailboxes.md](docs/mailboxes.md) 第 6 节。只需要页面是 0.3.1：同步这个邮箱的 maillens 可以是旧版本。
3. **我的分享**现在是单独的一页，不再是对话框：整个邮箱、按人列出并可筛选的单封邮件，以及别人分享给你的（**分享给我的**，每个人都有）。
4. 同一个数据库上 0.3.0 的页面不知道整个邮箱分享给了谁：请把每个页面都更新。

## 从 0.2.9 升级

1. 替换 `maillens.exe`（开启了 `update.enabled` 时由发布自动完成）。索引在第一次启动时迁移（schema 版本 6：新建空的 `share` 表）；索引里其他东西都不变。
2. **按单封邮件分享。** 在登记表的页面上，邮箱的所有者可以把单封邮件分享给指定的人或所有登录的人：选中结果（或打开一封邮件）后点**分享…**；**我的分享**列出已分享的邮件，也可以在那里取消。私有邮箱里的邮件，别人只能通过这种方式看到。[docs/mailboxes.md](docs/mailboxes.md) 第 5 节。
3. 只有同步该邮箱的 maillens 是 0.3.0 时（索引里才有这张表），它的邮件才能分享：请把这个数据库上的每个 maillens 都更新。
4. `maillens copyindex` 只复制和它自己 schema 版本相同的索引：复制旧版 maillens 建的索引之前，先用源的设置运行 `maillens migrate`。

## 从 0.2.8 升级

1. 替换 `maillens.exe`（开启了 `update.enabled` 时由发布自动完成）。索引没有迁移。每个 `serve` 和 `sync` 第一次启动时会创建自己数据库的登记表（`maillens_registry`，数据库用户需要数据库上的 CREATE 权限），并登记自己的邮箱。
2. **一个页面上的多个邮箱。** 开启登录的页面现在显示自己数据库登记表里的每个邮箱，每个人看到各邮箱的所有者和模式允许的部分：[docs/mailboxes.md](docs/mailboxes.md)。邮箱登记时是 `shared`，除非 `mailbox.mode` 写的是 `private`；这与以前每个版本的做法一样。不想让别人看到的个人邮箱，要在第一次启动之前设置 `"mailbox": {"mode": "private"}`。
3. 这种页面上邮件的 id 带着它所在邮箱的编号：以前指向某封邮件的链接不会再打开它。

## 从 0.2.7 升级

1. 替换 `maillens.exe`（开启了 `update.enabled` 时由发布自动完成）。没有迁移，也没有新设置。
2. **新增 `maillens copyindex`**：把整个索引复制到另一个数据库或 schema，例如从测试库复制到生产库，用一个自己的 schema 名；见"把索引搬到另一个数据库或 schema"。
3. 管理员事先为一个没有数据库 CREATE 权限的数据库用户建好的 schema，现在会直接使用：之前 `migrate`、`sync` 和 `serve` 会再去创建它，被 PostgreSQL 拒绝。

## 从 0.2.5 升级

1. 停掉 `maillens serve`，替换 `maillens.exe`，再启动。没有迁移，配置也不需要新内容：`update` 部分可选，默认关闭。
2. **自动更新。** 对要开启它的电脑来说，这是最后一个需要手动安装的版本：填写 `config\maillens.json` 的 `update` 部分（`enabled`、`release_dir`、`hmac_key`），重启一次；之后 `serve` 会安装发布到那个文件夹的版本，页面不停。见 [docs/auto_update.md](docs/auto_update.md)。
3. `maillens check -update` 是新程序必须通过的、不含 Outlook 的检查；`<web.base_path>/api/health` 不需要登录，返回状态和版本。

## 从 0.2.2 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 再启动。没有迁移，配置里也不需要任何新东西。
2. **邮件服务器用不了，不会再丢邮件。** 到 0.2.2 为止，一封邮件的通知失败 3 次就被永久放弃，不管原因：中继停了三分钟，或者某项设置写错了，那段时间的邮件就丢了，也没有任何办法找回。现在只有服务器自己拒收正文才算数。连接、安全、问候、登录、发件人或收件人的失败，以及临时性的应答，都不消耗尝试：只要邮件还比 `hooks.unread_notify.max_age_minutes` 新，就每分钟再试一次，服务器重新收通知时再通知这封邮件。服务器永久拒绝的登录只每 30 分钟再试一次（每分钟拿错误的口令去试，可能把账号锁住）。
3. 服务器一直不通时，日志不会再在每次检查时重复同一条警告：故障开始时警告一次，故障的文字变了才再警告。
4. 0.2.2 及更早版本放弃的邮件仍然是被放弃的（记录为 `failed`）。想让它们被通知，删除这些记录，例如 `DELETE FROM maillens.hook_notice WHERE hook = 'unread_notify' AND outcome = 'failed';`（用你自己的 schema 名）：下一次检查会通知其中仍未读、又还比 `max_age_minutes` 新的邮件。

## 从 0.2.1 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 再启动。没有迁移，配置里也不需要任何新东西。
2. **你自己网络里没有加密的邮件服务器，现在可以带登录使用了。** 0.2.1 拒绝 `smtp.security` 为 `none` 同时又有用户名和口令。现在可以了：PLAIN 或 LOGIN 以明文发送，但只在程序实际连上的地址是本机或私有网络（10.x、172.16 到 172.31、192.168.x、100.64.0.0/10、链路本地、回环）时才发。公网地址的服务器拿不到口令，不管 `smtp.host` 里写的是什么名字，错误信息会说明口令没有发出。`starttls` 和 `tls` 和以前一样（口令走加密的连接），不提供 STARTTLS 的服务器除非你写 `none`，否则绝不会被明文使用；这时的错误信息现在会说明该怎么设置（见"未读邮件通知"）。
3. 如果通知以前因为"the server does not offer STARTTLS"而失败，把 `smtp.security` 设为 `none`（服务器要求登录时，用户名和口令照填），先用 `maillens hook -test` 试一下，再重启 `serve`。通知已经放弃的邮件（失败三次）不会再被通知；新版本开始运行时，如果邮件已经比 `max_age_minutes` 更旧，也完全不会被通知：通知从不补发积压的邮件（见"未读邮件通知"）。

## 从 0.2.0 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 再启动。第一次启动会应用迁移 5（一个序列和一张表；不改动任何邮件，也不会重新扫描任何东西）。配置里不需要任何新东西：未读邮件通知在你打开它之前是**关闭**的。
2. 新增：**未读邮件通知**（见"未读邮件通知"）。打开 `hooks.unread_notify` 之后，`serve` 会把你收件箱里在到达 10 分钟后仍然没读的邮件，通过你指定的 SMTP 服务器，列在一封发到另一个地址的邮件里。**这会让这些邮件的发件人、时间、主题和正文的开头离开这台电脑**，只发到那一个地址（见"隐私与安全"）；你不打开，这一切都不会发生。试用方法：在 `config\maillens.json` 里填好 `smtp` 和 `hooks.unread_notify`（示例文件里列出了每个键），运行 `maillens hook -test`（一封测试邮件，里面没有你的任何邮件）和 `maillens hook -dry-run`（检查一次，只有数量，什么也不发），然后把 `enabled` 设为 `true` 并重启 `serve`。
3. 新命令 `maillens hook`，以及一个需要主动开启的新测试 `TestOutlookInboxAndReadStateOfTheRunningMailbox`（见"开发"），它查看你正在运行的 Outlook 的收件箱和其中最新邮件的已读状态（只读，只报告数量），值得运行一次。

## 从 0.1.9 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 再启动。没有迁移，配置里也不需要任何新东西。
2. 搜索页现在会说明搜索找到了多少封邮件，在结果上方和下方有翻页按钮（**首页**、**上一页**、**下一页**、**末页**），以及一个显示当前页和总页数的输入框，可以在里面输入页码（见"搜索"）。`GET /api/search` 多返回两个字段，`total` 和 `pages`；你自己读取它的脚本仍然可用。地址里的页码现在最大可以到 20,000（原来是 1,000），地址里的页码超出末尾时，会显示最后一页，而不是空页。0.1.8 的一个小错误也修好了：在没有任何一条结果带身份标记的页面上，发件人和正文曾被挤出它们的列。

## 从 0.1.8 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 并启动它。没有迁移，配置也不需要新增任何东西：`sync.skip_duplicates` 默认开启。
2. **你发给一个你也在其中的群组的邮件，在索引里有两份**：一份在"已发送邮件"里，一份在它被投递到的文件夹里（见"同一封邮件出现两次"）。`maillens dedupe` 现在也能找到这些，以及同一个存储的两个文件夹里放着的同一封邮件。**这会从索引里删除行，所以请先看：** `maillens dedupe` 只显示数字（"属于保留这封邮件的那条记录所在的存储"那一行就是新的这一类）；备份数据库（例如 `pg_dump -h <host> -U <user> -n <schema> -Fc -f maillens.dump <database>`）；然后运行 `maillens dedupe -apply`（正在运行的同步会拦住它：稍后再试），再运行 `maillens gc`（或者等 `serve` 去做）来清理只有这些副本用过的附件文件。
3. 从现在起，同步也不再索引一封邮件的第二份，无论在邮箱里还是在数据文件里：对 Message-ID 和主题上有对应项目的少数新项目，它会读出正文，把正文相同、而对应项目先到达的那些漏掉（留下来的是"已发送邮件"里的那份）。代价：被投递的那份在 Outlook 里所在的文件夹，对这封邮件来说不在索引里（限定在那个文件夹里的搜索找不到它），未读的投递副本也不会算进网页的未读邮件里。`sync.skip_duplicates` 关闭而又不运行 `dedupe` 时，索引两份都保留。

## 从 0.1.7 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 并启动它。没有迁移，配置也不需要新增任何东西。
2. **你自己发出的邮件会得到发件人地址**（见"你自己发出的邮件"）：从现在起扫描会给出它，已经存储的邮件在同步完整扫描文件夹时补上（`sync.full_scan_hours`，或现在就用 `maillens sync -full`），`maillens check` 多了一行 `own address`。
3. 对 Outlook 已经无法再询问的邮件（已经从 Outlook 里摘掉的 `.pst`），以及想一次全部做完时，运行 `maillens fixsenders`。**它会改动索引，所以请先看：** 它只显示数字；先备份数据库（例如 `pg_dump -h <主机> -U <用户> -n <schema> -Fc -f maillens.dump <数据库>`）；然后运行 `maillens fixsenders -apply`。报告会说明有多少封邮件的发件人没有地址、分布在哪些存储里、其中有多少封的姓名是你的地址在索引里已经使用过的，并列出其他姓名；只有当这些也是你的时才加 `-all`。它会重新生成每封被改动邮件的搜索列，所以几万封要花几分钟。
4. 结果里每封邮件多了一个圆形标记，说明你在这封邮件里的身份（发出、收件人、抄送、密送），并且打开邮件时搜索框和列表会向左移动（见"网页以及谁能看什么"）。这两项都不需要你做什么；标记需要你账号里有邮箱地址。

## 从 0.1.6 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 并启动它。没有迁移，配置也不需要新增任何东西：`sync.skip_duplicates` 默认开启。
2. 备份到 `.pst` 的邮件在索引里有两份：一份属于邮箱，一份属于数据文件。从现在起，当索引里已经有来自另一个存储的同一封邮件（Message-ID、送达时间和主题都相同；邮箱自己的项目一律会被索引）时，同步不会再索引数据文件里的这个项目。已经在索引里的副本由 `maillens dedupe` 删除。**它会从索引里删除记录，所以请先看：** `maillens dedupe` 只显示数字；先备份数据库（例如 `pg_dump -h <主机> -U <用户> -n <schema> -Fc -f maillens.dump <数据库>`）；然后运行 `maillens dedupe -apply`（正在运行的同步会拦住它：稍后再试），再运行 `maillens gc`（或者等 `serve` 去做），清理只有这些副本用过的附件文件。
3. 代价：邮箱保留它的邮件，数据文件里的副本被删除。如果这封邮件以后从邮箱里被删除（或者按服务器的规则离开了邮箱），索引会跟着删除（`sync.mirror_deletions`），而本来可以保住它的那份副本已经不在了。数据文件如果还挂在 Outlook 里，会在它的文件夹下一次完整扫描时把这封邮件重新索引；已经从 Outlook 里摘掉的数据文件则不行。这就是只留一份的代价。`sync.skip_duplicates` 关闭并且不运行 `dedupe` 时，索引会把两份都留着。

## 从 0.1.5 升级

1. 停止 `maillens serve`，替换 `maillens.exe` 并启动它。没有迁移，配置也不需要新增任何东西：`web.office_open` 有默认值（见下面的配置表）。
2. **在 Outlook 中打开**不再使用 `outlook:` 地址（这台电脑没有注册它，所以按钮什么也不做）。现在程序会请它所在电脑上运行的 Outlook 打开这封邮件。这个按钮只给邮箱主人，并且只在运行 MailLens 的那台电脑上、Outlook 正在运行、邮件还在 Outlook 里时才出现；其他情况下不显示。不需要注册任何东西。
3. **Excel、Word、PowerPoint 附件**会通过地址方案 `ms-excel:`、`ms-word:`、`ms-powerpoint:` 在读邮件的人自己电脑上的相应程序里打开（和 Dash 应用的做法一样，文件类型也相同，但是只读：`web.office_open.mode`）。文件是由 Office 自己去取的，它没有浏览器的 Cookie，所以页面会先要一个只对一个附件、十分钟内有效的链接：`https://<主机>/maillens/office/<令牌>/<文件名>`。只要反向代理把 `/maillens/` 之下的一切都转给程序（0.1.5 的 `location /maillens/`），就不需要改动。PDF 会在浏览器的新标签页里打开。细节和安全规则：[docs/web.md](docs/web.md) 的 6.2。
4. **深色主题下的邮件**会用调整过的颜色显示；邮件上方的按钮可以换成原始颜色（6.1）。

## 从 0.1.4 升级

1. 停止 `maillens serve`，替换 `maillens.exe`（`.\scripts\release.ps1` 做出的包），再启动它。第一次启动会应用迁移 4（它只添加列和一张表；0.1.4 预计仍能在上面工作，这一点没有试过，但它写入的邮件没有排版，所以请同时升级各台机器），第一次运行会完整扫描每个文件夹，以便得知哪些邮件未读。
2. 已经索引的邮件会在后台补上排版和图片（"邮件在 Outlook 中的样子"）；在此之前只显示文字。这需要 `attachments.dir`。
3. 人员的头像由 Dash 应用在人们使用的那个主机名之下提供，所以页面必须通过反向代理、用那个主机名打开，而不是用程序自己的地址（`web.listen`）：在那里找不到头像，只会显示首字母。给代理加一个转发给程序的 `location /maillens/`（示例在 [docs/web.md](docs/web.md) 的 2.2），重新加载它，并在 `maillens.json` 里把 `web.base_path` 设为 `/maillens`。这样页面就在 `https://<主机>/maillens/`，用程序自己的地址时则在 `/maillens/` 之下。

## 命令

| 命令 | 作用 |
|---|---|
| `check [-v] [-update]` | 测试配置、PostgreSQL、登录（账号表和主人的账号、Dash API、Windows 单点登录服务、Redis；`auth.enabled` 时）、附件文件夹、schema 所属的邮箱以及与 Outlook 的连接（读取几行、一封邮件，以及其中几封的收件人和排版来计时；`layout` 行会说明 HTML 引用的图片有多少被找到，它不保存任何东西）；`check -update` 不检查 Outlook：这是新程序接管之前必须通过的检查（见自动更新） |
| `migrate` | 创建或更新表（`sync`、`serve`、`gc` 也会执行） |
| `sync` | 把邮件从 Outlook 复制到 PostgreSQL 一次，先邮箱，再 `.pst` 文件，保存附件，并读取邮件的排版和图片；参数：`-limit N`（整次运行最多读 N 封，并为同样多的邮件保存附件，最新的在前）、`-store 文字`、`-folder 文字`、`-full`（完整扫描每个文件夹）、`-retry-failed`、`-dry-run`、`-allow-mass-delete` |
| `serve` | 提供搜索页（`auth.enabled` 时在登录之后），并在后台让索引与 Outlook 保持一致，直到按 Ctrl+C；Outlook 连不上时页面仍然可用，同步会稍后重试；`serve -no-sync` 只提供页面（不需要 Outlook）；开启 `update.enabled` 时，这个进程留下来做页面的 launcher，在不关闭端口的情况下换到每个发布的版本（[docs/auto_update.md](docs/auto_update.md)） |
| `run` | `serve` 的旧名字 |
| `gc` | 删除没有任何邮件引用的附件文件（`serve` 每隔 `attachments.gc_interval_hours` 自己会做）；参数：`-dry-run`、`-min-age 48h`、`-allow-mass-delete` |
| `dedupe` | 显示索引里是另一条记录所持有邮件的副本的那些记录（备份到 `.pst` 的邮件、被投递给发件人自己的邮件），不改动任何东西；`dedupe -apply` 删除它们，每封邮件只留一条记录（见"同一封邮件出现两次"）；参数：`-allow-mass-delete`；正在运行的同步会拦住它 |
| `fixsenders` | 显示发件人有姓名而没有地址的邮件（你自己发出的邮件，Outlook 记录它们时没有地址），不改动任何东西；`fixsenders -apply` 把邮箱主人的地址给它们（见"你自己发出的邮件"）；参数：`-as <地址>`（默认 `auth.owner_email`）、`-all`（也包括姓名不同的邮件）；正在运行的同步会拦住它 |
| `hook` | 试用未读邮件通知（见"未读邮件通知"）：`hook -test` 通过 `smtp` 的邮件服务器发一封测试邮件（里面没有你的任何邮件）；`hook -dry-run` 像通知那样检查一次未读邮件，说明一封通知会涉及多少封邮件，只有数量，不发送也不记录任何东西（Outlook 必须在运行；数据库还没有迁移 5 时，会先应用它，`serve` 也会这样做）；两者必须选一个。通知本身在 `serve` 里运行 |
| `copyindex -from <文件>` | 把设置文件 `-from` 的数据库和 schema 里的整个索引复制到 `-config` 的数据库和 schema（见"把索引搬到另一个数据库或 schema"）：不带 `-apply` 只出报告（源的版本和邮箱、每张表的行数、目标、拒绝复制的原因），什么也不改；`-apply` 才复制，只往新的或空的 schema 里复制，在一个事务里完成；附件文件留在原处 |
| `search <查询>` | 在命令行搜索全部邮件（它在邮箱主人的电脑上运行，不需要登录）；参数：`-from`、`-since`、`-until`、`-folder`、`-attach`、`-sort relevance\|date`、`-n`、`-page`（最后一行会说明当前页、总页数和找到的邮件数） |
| `status` | 索引里有什么（邮件、邮箱、附件），以及上次同步的情况 |
| `version` | 打印版本 |
| `client` | 客户端：一个窗口，登录网页并通过它让这台电脑 Outlook 的邮箱保持同步，不需要配置文件和数据库密码（[docs/client.md](docs/client.md)）；不带参数、旁边没有 `config\maillens.json` 时启动的 `maillens.exe` 就是客户端；参数：`-hidden`（在通知区域）、`-ui-only`（不显示窗口：打印它页面的地址） |

每个命令都接受 `-config <文件>`（默认：程序旁边或上一级文件夹里的 `config\maillens.json`）。

## 搜索

多个词按 AND 组合；支持 `"精确短语"`、`a OR b` 和 `-排除词`。搜索是英文的：词会还原为词干（attached、attaching、attach），"the"、"after" 这类很常见的词会被忽略，所以只由它们组成的查询什么也找不到。型号、批号、错误代码都是普通的词；尖括号里的文字（`<ABC123>`）也能搜到。搜索范围包括发件人、主题、收件人、附件名和正文；主题的权重最大。过滤（在结果左侧的一栏里）：发件人、收到日期的起止、仅含附件的邮件，以及（只给邮箱主人）仅未读的邮件；**清除全部**会清除搜索词和所有过滤条件，并重新显示最新的邮件。页面没有文件夹过滤，也不显示文件夹（`maillens search -folder` 和 API 的 `folder` 参数仍然有）。排序：按相关度（对最新的 `search.max_candidates` 个匹配排序）或最新的在前。附件里面的文字不会被搜索。

结果每页 `web.page_size` 封。结果上方的一行说明搜索找到了多少封邮件，列表上方和下方有翻页按钮（**首页**、**上一页**、**下一页**、**末页**），以及一个显示当前页和总页数的输入框：输入页码后按回车（或点**跳转**）就会到那一页；太大的数字会显示最后一页。按相关度搜索只对最新的 `search.max_candidates` 个匹配结果排序，所以它的数量后面带一个加号（`5,000+`），它的页数是排序结果的页数；按最新优先排序则包含所有匹配。`maillens search` 的最后一行也会这样说（`page 2 of 25, 1,234 found`）。任何数字都不会数到这个人不能看的邮件：数量是在他的范围里算出来的，和结果一样。

## 索引哪些内容

- 主 Exchange 邮箱，以及挂载到 Outlook 的 `.pst` 文件。共享邮箱、联机存档、公共文件夹和 IMAP 缓存不索引。没有挂载到 Outlook 的 `.pst` 读不了：请在 Outlook 里挂载（文件 > 打开和导出 > 打开 Outlook 数据文件）。别的 Outlook 正打开着的共享上的 `.pst`，第二个 Outlook 打不开：它会（带警告）被跳过，直到另一个放手。
- 所有邮件文件夹，除了已删除邮件、垃圾邮件、草稿、发件箱、系统文件夹（同步问题、RSS 源、对话历史之类）、隐藏文件夹以及 `outlook.exclude_folders` 里的文件夹。日历、联系人和任务不是邮件，会被跳过。
- 每封邮件：文件夹、发件人、收件人（按 Outlook 显示的，以及他们的 SMTP 地址，有登录的页面靠它决定谁能看这封邮件）、日期、大小、重要性、附件**名称**，以及纯文本正文（超过 `sync.body_max_chars` 的部分会被截断）。设置了 `attachments.dir` 时，附件本身会保存为文件（见下一节）；附件内容不索引。邮件的 HTML、它的图片和它发给了谁也会保存，用来显示邮件在 Outlook 中的样子（见再下一节）；它们不会被搜索，邮件是否未读也会保存。

## 附件

设置 `attachments.dir` 后，每封邮件的附件都会保存，排在邮件文本之后，最新的在前：

- 相同内容只存一个文件：文件名是 `<md5>.<类型>`（内容的 MD5 加扩展名，小写），放在以 MD5 前两个字符命名的子文件夹里。带有同一个文件的邮件共用它；数据库把每封邮件链接到该文件，并保留邮件给它起的名字。数据库里存的是文件名而不是路径，所以每台机器可以设置自己的 `attachments.dir`。
- 不保存，但会连同名字和原因一起记录：`attachments.skip_types` 里的文件类型（默认是程序和脚本：`exe dll com scr pif msi msp bat cmd ps1 vbs vbe js jse wsf wsh hta jar lnk reg cpl`；`[]` 表示全部保存）、大于 `attachments.max_size_mb` 的文件（0：不限）和链接。根本不列出的：带编号的签名图片（`image001.png`）和邮件正文里显示的图片。附加在邮件里的邮件保存为 `.msg` 文件。
- 搜索页会列出一封邮件的附件。点击 Excel、Word 或 PowerPoint 类型的文件，会在你电脑上的相应程序里打开（只读；`web.office_open`），点击 PDF 会在浏览器的新标签页里打开，点击其他文件就是下载；点击会打开的文件名旁边的小箭头则是保存文件。文件只会交给能看到所属邮件的人；其他类型的文件浏览器绝不会显示（作为下载发送）。
- 在附件保存功能出现之前（0.1.1）就已索引的邮件，会在第一次设置了 `attachments.dir` 的运行里补上附件；这可能要一个小时或更久。可以停下再继续；在 `serve` 里它按 `attachments.slice_minutes` 一片一片地做，所以中间仍会收新邮件。
- **删除邮件不会删除它的文件。** `maillens gc` 删除没有任何邮件引用的文件（并且文件至少已存在 `attachments.gc_min_age_hours`）；`serve` 每隔 `attachments.gc_interval_hours` 运行一次。多封邮件共有的文件，要等最后一封都没了才会删。`gc` 一次要删除超过 100 个文件并且超过 25 % 时会拒绝（`-allow-mass-delete`）。
- 磁盘剩余空间低于 `attachments.min_free_mb` 时，保存会停止。
- 这个文件夹里是随邮件来的文件：要像保护邮箱一样保护它（只有你能读，磁盘加密）。MailLens 自己绝不打开或运行附件；它只把文件交给提出请求的那个人用的程序（浏览器，或者通过十分钟有效的链接交给 Office）。

## 邮件在 Outlook 中的样子

搜索页按 Outlook 显示邮件的方式来显示它：排版、颜色、表格、链接和图片，而不只是被搜索的纯文本。为此同步会在附件之后保存这些内容，最新的在前，使用同样的 `attachments.slice_minutes` 时间片：

- 邮件的 HTML（平均 15 KB，PostgreSQL 压缩之前；它不会被搜索，搜索仍然用纯文本）以及它发给了谁，带姓名和地址（用来显示：谁能看一封邮件仍然由这些人的地址决定，绝不由它决定）；
- 属于邮件的图片（它的 HTML 里的 `cid:`：标志、签名、粘贴到正文里的图片），像附件一样保存为附件文件夹里的文件：同一张图片无论多少封邮件带着它都只保存一份，规则也相同（`attachments.skip_types`、`attachments.max_size_mb`、剩余空间）。这需要 `attachments.dir`：没有它，这个阶段不会运行，邮件只显示文字，邮件里的人只按姓名显示（没有地址，没有头像）。HTML 超过 `sync.body_max_chars` 的邮件也只显示文字。

页面把邮件显示在一个不能运行脚本、不能发出请求、也够不到页面的框架里，文档有它自己的策略，而且 HTML 在这之前已经被清理：脚本、框架、表单、事件属性和不安全的地址都会被去掉。邮件想从其他网站加载的图片**绝不**加载；邮件上方的一个框会说明这一点。细节：[docs/web.md](docs/web.md) 第 6.1 节。

在页面的深色主题下，邮件显示在深色的页面上，邮件设置的颜色会按用途逐个调整：浅色背景变深，深色文字变浅，边框仍然看得见，已经适合深色页面的颜色（海军蓝标题栏上的白字）保持不变；色相保持不变。图片不会被改动（透明底上的黑色标志仍然是黑的）。邮件上方的按钮**原始颜色**按邮件原本的样子显示，**深色配色**则换回转换后的样子；这个选择只对当前这封邮件有效。

0.1.5 之前索引的邮件，在更新之后会在后台补上排版（最新的在前；在此之前只显示文字）。`maillens sync` 也会做这件事：`-limit N` 会限制它，`-retry-failed` 会重试失败的图片。在缓存的邮箱存储（2,222 封邮件）上的实测：2,072 封邮件的排版和图片用了 3 分 19 秒（约每秒 10 封；新增 565 个图片文件共 93.5 MB，另有 1,234 张图片已经在文件夹里）；按这个速度，48,800 封邮件约需 80 分钟（没有在大的 `.pst` 上测量过）。

## 只读变化的部分

一次运行不会把整个邮箱再读一遍。每个文件夹有一个**水位线**，即其中见过的最新修改时间，保存在数据库里；运行时只向 Outlook 要修改时间晚于水位线（减去 `sync.watermark_overlap_minutes`）的项目。只看变化的扫描看不到删除、移动和 Outlook 迟下载的邮件，所以当文件夹的条目数（`sync.check_folder_counts`）出现新邮件解释不了的变化、上次完整扫描早于 `sync.full_scan_hours`、或使用 `sync -full` 时，会完整扫描该文件夹。什么都没发现的运行只需要大约一秒，而不是大 `.pst` 要花的几分钟。`sync.incremental: false` 恢复为每次运行都完整扫描。细节以及水位线不移动的情形：`docs/design.md` 第 5 节。

## 一个 schema，一个邮箱

一个 schema 放一个邮箱的邮件。第一次同步把 schema 绑定到它所读取的 Outlook 的主邮箱，之后用另一个邮箱运行会带着一条建议 schema 名（`mb_<名字>`）的错误停止，这样两个人的邮件绝不会在搜索页上混在一起，一方的同步也绝不会删掉另一方的邮件。另一个邮箱请使用另一个 `postgres.schema`；各 schema 可以放在同一个数据库里。`maillens check` 和 `maillens status` 会显示邮箱。

## 把索引搬到另一个数据库或 schema

`maillens copyindex` 把一个邮箱的索引里的全部内容，从一个设置文件的数据库和 schema 复制到另一个设置文件的数据库和 schema：邮件及其正文和 HTML、收件人、附件和图片的记录、各文件夹的水位线、schema 所属的邮箱、通知的记录、同步运行的日志，以及序列的位置。之后的同步会从旧的停下的地方接着做，不会再从 Outlook 重读邮件。用它把索引搬出一个会从生产库刷新的测试库（刷新会覆盖它），或者给它换一个 schema 名。

1. 停掉写这个索引的 `maillens serve`。
2. 把 `config\maillens.json` 复制成另一个文件，例如 `config\maillens.old.json`：它就是源。在 `config\maillens.json` 里把 `postgres` 部分改成新的数据库和 schema（`host`、`database`、`user`、`password`、`schema`）。
3. `maillens copyindex -from config\maillens.old.json` 显示它找到的情况，什么也不改：源的 schema 版本和邮箱、最新的邮件和最后一次同步、每张表的行数，以及目标。以下情况它会拒绝（`REFUSED:`）：
   - 源不是本程序的 schema 版本（先运行 `maillens migrate -config config\maillens.old.json`；更新版本的源用那个版本来复制），或者源里有 maillens 不认识的表；
   - 目标 schema 里已经有东西（它只往新的或空的 schema 里复制，从不覆盖），或者目标用户没有权限创建 schema 或其中的表；
   - 目标数据库的另一个 schema 里已经有同一个邮箱的索引：这时源多半是它的副本（从生产库刷新过来的测试库），或者以前已经复制过；
   - 源和目标是同一个 schema。

   以下情况它会警告（`WARNING:`）：有正在运行的 maillens 连着源数据库，`attachments.dir` 不一样，目标数据库里有某个 schema 看不了。
4. `maillens copyindex -from config\maillens.old.json -apply` 执行复制。目标 schema 在一个事务里创建并填好：出错或按了 Ctrl+C 之后，目标保持原样。源在持有它的同步锁和未读邮件通知锁的情况下用一个快照读取（正在运行的同步会让复制停下），并且不会被改动。它会输出每张表的行数；复制大表时，每 15 秒报告一次已经复制了多少。
5. 用新的设置启动 `maillens serve`，以后不要再用旧的设置启动（否则两个程序会读同一个 Outlook，发出同样的通知）。`maillens status` 会显示复制后的索引。

附件文件不复制：记录里指向的是 `attachments.dir` 里的文件，所以要保持同一个文件夹（或者先把它复制过去）。搜索列由目标服务器重新计算。创建出来的东西属于目标设置里的用户。设置了 `MAILLENS_PG_PASSWORD` 时，它是两个文件共用的密码。

## 让索引与邮箱保持一致

在 Outlook 中消失的邮件会从索引中删除（`sync.mirror_deletions`，默认开启）。因为"存储不见了"与"邮件被删除"看起来完全一样，所以设置了保护措施：扫描不完整的存储不会删除任何东西；一次运行如果要删除超过 `sync.mass_delete_min` 封并且超过该存储 `sync.mass_delete_percent` 的邮件，会被拒绝（`maillens sync -allow-mass-delete` 可强制执行）。把邮件移到另一个文件夹会被识别出来（按 Message-ID 和送达时间），不会重新读取；阅读或标记邮件也不会触发重新读取。关闭 `mirror_deletions` 后同步永远不会删除任何东西，索引就成了存档。详见 `docs/design.md`。

## 同一封邮件出现两次

一封邮件可能在索引里出现不止一次，成为各有自己 entry id 的几条记录。见过两种情形。备份到 `.pst` 的邮件在 Outlook 里有两份，在两个存储里。还有，你发给一个你也在其中的群组的邮件，在"已发送邮件"里有一份，投递到你这里之后，在它被投递到的文件夹里又有一份（在第一个查看的邮箱里，2,228 封邮件中有 10 封是这样：投递的那份比发送的那份晚 0 到 81 秒到达，大小总是不同，正文总是相同）。Message-ID 相同、主题相同（比较前 255 个字符：扫描就在那里截断）、正文也相同时，它们是同一封邮件。正文使 Message-ID 可以放心地信任：把同一个 Message-ID 用在不同邮件上的发件人，不会让这些邮件被合并。大小和送达时间不参与比较，因为副本不会保持原来的大小，被移动过的项目也一样，而投递的那份总是更晚到达。没有 Message-ID 或没有送达时间的邮件，以及正文读不出来的邮件，无法匹配；`maillens dedupe` 会把这些数出来，也数出看起来像另一个存储里的副本的那些（发件人、时间和主题都相同，但没有 Message-ID），并且不去动它们。

保留这封邮件的是一条记录：邮箱里的那条；没有的话，是最先到达的那条（在"已发送邮件"里，那就是你发出的那份，它有密送名单）；再没有区别的话，是最先进入索引的那条。由此得到两点：

- **同步不会索引第二份。** 当索引里已经有保留这封邮件、并且读取完整的那条记录时，新项目会被漏掉（`sync.skip_duplicates`，默认开启；运行结果会说出漏掉了多少："copies not indexed"）。对于 `.pst` 里的项目，如果另一个存储里有 Message-ID、送达时间（到秒）和主题都相同的同一封邮件，就像 0.1.7 那样不读取这个项目直接决定。对于其他在 Message-ID 和主题上有对应项目的新项目（在索引里，或者在同一次运行的新项目里），会读出这个项目的正文，并与对应项目的正文比较，代价就是读取这个项目的代价。已经存储的邮件同步绝不会去动，而当保留这封邮件的那条记录离开了索引之后，这个项目会在它的文件夹下一次完整扫描时被索引。"漏掉"的意思是网页只显示这封邮件一次：Outlook 里两份仍然都在，在那里未读的投递副本仍然未读。
- **`maillens dedupe` 删除已经在索引里的副本**，在显示给你看之后。只有保留这封邮件的那条记录有了它的文字和收件人，并且（在数据文件里时）有了它的排版和附件，副本才会被删除：数据文件随时可能离开 Outlook，那时就没有人能读到缺的东西了。其余的算作暂缓，留到以后的运行。副本的相关人（谁能看到这封邮件）会并入留下的那条记录的相关人，这样没有人会看不到这封邮件："已发送邮件"里的副本有密送名单，投递的副本没有。删除是一个事务，受同步所用的保护措施约束（`sync.mass_delete_percent`、`sync.mass_delete_min`、`-allow-mass-delete`），并且会取得同步的锁。邮件连同它们的附件记录一起删除；文件由 `maillens gc` 删除。

与 0.1.7 相比改变了什么：当时同一个存储里的两封邮件绝不会互相匹配（一封邮件可能有意放在两个文件夹里），而且送达时间也是"同一封邮件"的条件之一。现在同一个存储的两个文件夹里、Message-ID、主题和正文都相同的邮件也算同一封，留下来的是最先到达的那条记录。

## 你自己发出的邮件

Outlook 在账号自己发出的大部分邮件（"已发送邮件"里的那些副本）上不记录发件人的 SMTP 地址，只记录账号的 Exchange 地址（`/o=.../cn=Recipients/cn=...`）和姓名。所以索引里这样的邮件只有发件人的姓名而没有地址：页面上没有头像，分不出它和别人的邮件，结果里也没有标记。在第一个检查过的邮箱里，"已发送邮件"的 138 项中有 126 项是这样，其他任何文件夹里一项也没有。有三件事把地址补上：

- **扫描。** 发件人没有 SMTP 地址、而它的 Exchange 地址正是账号自己的项目，会得到账号的地址。账号每次运行从 Outlook 读一次（`Session.CurrentUser`）；项目自己带的地址永远优先，别人的 Exchange 地址什么也得不到。`maillens check` 会说 Outlook 有没有告诉这个地址（`own address` 一行）。
- **同步。** 已经存储但没有发件人地址的邮件，会得到扫描现在给出的地址，不需要重新读取邮件；索引里已知的发件人绝不会被替换，之后一次没有地址的重新读取也不会。这发生在文件夹被完整扫描的时候（`sync.full_scan_hours`，或者用 `maillens sync -full` 立刻进行）；运行结果会说出补了多少（"sender addresses filled in"）。
- **`maillens fixsenders`** 处理其余的：Outlook 里不再打开的数据文件，其中的邮件无法再次扫描，而它一次全部做完。它把邮箱主人的地址（`auth.owner_email`，或 `-as <地址>`）给发件人没有地址的邮件。它不会全部都改：没有发件人地址的邮件不一定都是主人的（很久以前投递的邮件、系统邮件）。默认只改发件人姓名是"主人的地址在索引里已经使用过的姓名"的那些邮件，报告会列出其他姓名及其数量；如果它们也都是主人的，`-all` 把它们也包括进来。和 `dedupe` 一样，它先显示，只有加 `-apply` 才改动，会取得同步的锁，作为一个事务运行，并检查改动的数量等于数出来的数量。被补上地址的邮件，主人成为它的相关人之一（谁能看到这封邮件），搜索列会重新生成，因为地址是它的一部分。

## 网页以及谁能看什么

没有 `auth` 设置时，页面只给你一个人用：它监听回环地址，只应答回环名称，显示全部邮件。

设置 `auth.enabled` 后，页面可以提供给其他人，放在终结 TLS 的反向代理后面（`web.base_path`、`web.trusted_proxies`、`web.allowed_hosts`）。登录之前什么也不显示：账号加口令（由 Dash 应用检查），或 Windows 单点登录。这个人会按工号在表 `T_USER_ALL` 里找到，然后：

- 邮箱地址等于 `auth.owner_email` 的**已启用**账号（邮箱的主人）是**管理员**：看到全部邮件、密送（Bcc）名单、哪些邮件未读（**未读**按钮）、索引的状态和"在 Outlook 中打开"（在运行 MailLens 的那台电脑上）；
- 其他已启用账号只看到邮箱地址是发件人，或 To、Cc、Bcc 收件人的邮件（按地址匹配，绝不按显示名）；除了自己的地址，看不到密送名单，文件夹和数量也只涉及这些邮件；
- 没有邮箱地址的账号、已停用的账号，以及读不出来的账号表，什么也不显示。

从 0.2.9 起，开启登录的页面把自己数据库登记表里的每个邮箱显示在同一个结果列表里（同一个数据库里的多个 schema，例如由不同电脑同步的公共邮箱和某个人的个人邮箱）：每个邮箱的所有者（它自己的 `auth.owner_email`）看到它的全部；所有者设为**私有**的邮箱，别人什么也看不到；同一封邮件在两个邮箱里只显示一次。从 0.3.0 起，所有者还可以把单封邮件分享给指定的人或所有登录的人（**分享…**、**我的分享**）；分享来的邮件标着"共享自 ……"。从 0.3.1 起，所有者可以在**我的分享**页把整个邮箱（包括以后收到的邮件）分享给指定的人；这一页还列出并收回所有分享，并让每个人看到别人分享给自己的内容。细节、状态对话框里的模式、分享和 `mailbox` 各键：[docs/mailboxes.md](docs/mailboxes.md)。

收件人的 SMTP 地址是从 Outlook 读出来的：新邮件随邮件一起读，0.1.4 之前索引的邮件由后台的一个阶段补读（最新的在前，按 `attachments.slice_minutes` 的时间片），所以在这个阶段完成之前，人们能看到的比最终的少。通讯组列表是一个收件人：只有发给列表本身的邮件才匹配列表的地址。

页面把搜索和它的过滤条件放在左侧的一栏，结果在旁边。过滤条件有发件人、日期和附件，一个**清除全部**按钮（清除搜索词和所有过滤条件，并重新显示最新的邮件，每页 `web.page_size` 封），以及只给邮箱主人的**未读**按钮（只显示在 Outlook 中还没读的邮件；已读状态是主人的，所以不会告诉其他人）。人在所有地方都用同样的方式显示：头像在左，姓名在右上，地址在姓名下面。邮件在右侧的面板中打开，面板始终位于页头和页脚之间；面板上方有给邮箱主人（在运行 MailLens 的那台电脑上）的**在 Outlook 中打开**按钮，在深色页面上还有**原始颜色**按钮。安装、nginx 示例、每个配置键、详细规则以及未验证的内容：[docs/web.md](docs/web.md)。

每条结果左边有一个圆形标记，说明登录的这个人在这封邮件里是什么身份：蓝色向外的箭头是他发出的邮件，绿色向内的箭头是发给他的邮件，**抄送**（青色）或**密送**（紫色）表示他在这两个名单里。没有点他名字的邮件（发给通讯组列表的）没有标记。标记按账号的邮箱地址判断（主人也一样），所以没有登录的页面没有标记；打开的邮件的详情上方也有同样的标记。窗口宽度至少 1,600 像素时，打开邮件期间搜索框和列表会向左移动，给面板让出位置，关闭后再移回来；窗口更窄时面板会盖住页面的右侧，和以前一样。

## 未读邮件通知

用于你不在电脑前的时候。打开 `hooks.unread_notify` 之后，`serve` 每分钟查看你邮箱**收件箱**里在到达几分钟后**仍然没读**的邮件，并就它们发出**一封通知**：一封发到另一个地址（你的手机、一个私人邮箱）的纯文本邮件。邮件本身留在原处。默认关闭。

- **通知里有什么。** 每封邮件：时间、发件人、主题和正文的前 `body_chars` 个字符（300；`0` 表示不显示正文），一封通知最多 20 封邮件（其余的在下一封里）。没有别的了：没有 HTML，没有图片，没有附件，连附件的名字也没有。通知的主题行是一个数字（`MailLens: 3 unread · 3 封未读邮件`），没有邮件里写的任何东西。
- **哪些邮件。** 主邮箱收件箱里的邮件（它的子文件夹和 `.pst` 文件不看），未读，至少在 `after_minutes`（10）分钟之前、且在 `max_age_minutes`（60）分钟之内收到，并且还没有通知过。在一封通知发出之前，会对每封邮件向 Outlook 问一次它**现在**是否未读：索引只和上一次同步一样新，而你在电脑前已经读过的邮件不会被发出去。早于 `max_age_minutes` 的邮件永远不会被通知，所以打开通知，或者周末之后开机，都不会把积压的邮件发出去。有未读就通知，不管是谁发的：邮件、会议请求和其他每一种项目（到 0.3.3 为止只有邮件，而且不包括来自 `smtp.from`、通知发往的地址、`auth.owner_email` 和账号自己的邮件）。只有通知自己回到这里时才排除，按主题识别，转发回来的和没能送达的也算：它不能变成关于通知的通知。
- **只通知一次。** 对一封邮件作出的决定（已通知、期间已读、期间被移动或删除、被排除、被放弃）保存在数据库里（表 `hook_notice`，迁移 5），所以重启不会重复通知。每小时最多发出 30 次通知。邮件服务器不能用时（它不应答、连接不能加密、登录或某个地址被拒绝，或者它说现在不能收信），只要邮件还比 `max_age_minutes` 新，就每分钟再试一次：不消耗任何一次尝试，也不放弃任何邮件，服务器重新收通知时再通知（更旧的邮件永远不会被通知）。服务器永久拒绝的登录（用户名或口令错误）只每 30 分钟再试一次，因为每分钟一次可能把账号锁住；改好设置并重新启动 `maillens` 会立刻再试。服务器自己拒收一封邮件的通知 3 次（永久拒绝正文）时，这封邮件才会被放弃（日志说明有几封，绝不说是哪几封）。日志对不变的故障只警告一次，故障变了才再警告。
- **怎么发。** 通过 `smtp` 部分的 SMTP 服务器，用标准库：`starttls`（通常是 587 端口；不提供它的服务器不会被明文使用）、`tls`（通常是 465 端口）或 `none`（你自己网络里没有加密的邮件服务器），以及用 PLAIN 或 LOGIN 登录。`starttls` 和 `tls` 时口令走加密的连接；`none` 时口令以明文发送，而且程序只把它发给本机或私有网络的地址（10.x、172.16 到 172.31、192.168.x、100.64.0.0/10、链路本地、回环），判断依据是它实际连上的地址：指向互联网的名字拿不到口令，错误信息会这样说。不支持 NTLM 和 Kerberos。不用 Outlook 发信，所以"已发送邮件"里什么也不会出现。
- **怎么设置。**
  1. 在 `config\maillens.json` 里填好 `smtp`（`host`、`port`、`security`、`user`、`password`、`from`）和 `hooks.unread_notify`（`to`：另一个邮箱；`enabled`：`true`）。许多服务器要求 `smtp.from` 是登录账号自己的地址。
  2. `maillens hook -test` 通过这个服务器发一封测试邮件（里面没有你的任何邮件；到另一个邮箱和它的垃圾邮件文件夹里看看）。`enabled` 为 `false` 时也能用。
  3. `maillens hook -dry-run` 像通知那样检查一次，说明它会通知多少封邮件（只有数量；不发送也不记录；Outlook 必须在运行）。
  4. 重启 `maillens serve`。通知在它里面运行，而且只在它做同步时才运行（`-no-sync` 时不运行）。
- **什么时候到。** 一封邮件要等同步把它放进索引之后才会被发现，而同步大约每隔 `sync.interval_minutes`（默认 10）找一次新邮件（很长的一次运行，例如第一次完整扫描，或者附件和排版阶段，会让它更晚），所以用默认值时，通知通常在邮件收到之后 10 到 12 分钟到来。`after_minutes` 很小时，把这个间隔调小（2 或 3），通知就能更贴近它。Outlook 没在运行时什么也不发（日志只说一次），邮件会一直等到超过 `max_age_minutes`。通知连接的是人启动的那个 Outlook，方式和 `maillens check` 一样，而且绝不会去启动 Outlook：由 `outlook.start_if_needed` 启动的、没有窗口的 Outlook 用这种方式连不上（AGENTS.md，10.1），所以这时通知也要等人来启动 Outlook。
- **它对你的要求。** 这是邮件文本离开你的电脑的唯一途径：另一个邮箱，以及去往它的路上的 SMTP 服务器，都看得到。请选你信任的服务器和地址，把 `body_chars` 设得尽量小（`0` 表示完全不带正文），并像保护文件里的其他机密一样保护 `smtp.password`。`smtp.security` 为 `none` 并且有登录时，口令还会在你自己的网络里以明文传送：只对你信任的网络上的服务器这样用。

**用客户端时（0.3.3）。** 用客户端同步的人（[docs/client.md](docs/client.md)）在窗口的设置里有同样的提醒，不需要配置文件：客户端问自己的 Outlook，网页记录决定，提醒通过本人填写的邮件服务器发出，或者通过网页的 `smtp`（`clients.notices`）发出，这时由网页自己从这个邮箱的索引写出提醒。

## 自动更新

开启 `update.enabled` 时，`maillens serve` 会把自己换成发布在 `update.release_dir` 里的版本，页面不停：被启动的进程留下来做 launcher，页面作为它的子进程运行，新程序从正在运行的程序那里接管端口（切换时大约有一毫秒没有程序监听）。新程序先接受检查（它的版本，以及用正在运行的程序的配置运行 `check -update`），然后必须以自己的版本号应答健康检查并持续运行一分钟，否则就被退回。它被接受之后才开始同步和未读邮件通知，所以这两件事绝不会同时运行两份。发布用 `update.hmac_key` 签名，由 `scripts\release.ps1` 生成。其余内容见 [docs/auto_update.md](docs/auto_update.md)。

## 隐私与安全

- 邮件文本绝不离开你的电脑，**除非你打开未读邮件通知**（`hooks.unread_notify`，默认关闭；见"未读邮件通知"）：那时你收件箱里未读邮件的发件人、时间、主题和正文的开头，会通过你设置的 SMTP 服务器发到你设置的那一个地址，别的什么都不会发（没有附件，没有 HTML，没有其他文件夹或 `.pst` 里的任何东西）。除此之外，maillens 的网络连接是连到你的 PostgreSQL，以及（`auth.enabled` 时）登录用的那些：Dash 应用（人输入的账号和口令，别无他物）、Windows 单点登录服务、Redis（会话）和账号表（只读，从不读它的口令列）。
- 没有 `auth.enabled` 时，搜索页只监听回环地址（`web.listen` 的其他取值会被拒绝），只应答发往回环名称的请求，只读，并且不设置 CORS 头。有 `auth.enabled` 时，它可以在终结 TLS 的反向代理后面监听其他地址；这时每个页面和每次调用都需要已登录的人，而一个人只能看到自己参与的邮件。附件只发给能看到所属邮件的人：作为下载，作为给浏览器查看器的 PDF，或者（Excel、Word、PowerPoint 文件）通过一个带随机令牌的链接，这个链接十分钟内有效、只对一个附件有效，并且会再对照提出请求的人的账号检查一次。
- 邮件的 HTML 是别人写的标记，所以它在服务器清理之后，显示在一个不能运行脚本、不能发出请求、不能提交表单、也够不到页面的框架里（`sandbox`，文档还有自己的策略）；邮件想从其他网站加载的图片绝不加载。邮件是否未读只给邮箱主人看。
- 日志和错误信息里只有数量、文件夹路径、错误码、提问者的工号和邮件的 id，绝不包含主题、正文、地址、附件名或搜索的内容。
- **数据库里是你全部邮件的明文，附件文件夹里是你全部附件的明文。** 要像保护邮箱一样保护两者（磁盘加密、访问权限；附件文件夹不要让能读你其他文件夹的组也能读）。如果你的备份脚本覆盖了这些文件夹，请决定它们是否应该被备份。

## 配置（`config\maillens.json`）

省略的键保持默认值。本版本不认识的键会被忽略，不会被拒绝（从 0.2.5 起），这样回退之后，较新版本的配置文件仍能让旧版本启动：`maillens check` 用一行 `WARN` 列出这些键，每个会写日志的命令也在一条警告里列出它们（`settings not known to this version, ignored`），所以拼错的键仍然看得到。认识的键如果值不对，仍然是错误。0.2.4 及更早的版本把未知的键视为错误，所以回退到这些版本时，仍要从文件中删掉这样的键。相对路径的文件夹相对于 `config` 的上一级。

| 键 | 默认值 | 含义 |
|---|---|---|
| `postgres.host` / `port` | `127.0.0.1` / `5432` | 服务器 |
| `postgres.database` / `user` | `maillens` / `maillens` | |
| `postgres.password` | 空 | 或使用环境变量 `MAILLENS_PG_PASSWORD` |
| `postgres.sslmode` | `disable` | `disable`、`allow`、`prefer`、`require`、`verify-ca`、`verify-full` |
| `postgres.schema` | `maillens` | 所有表都在这个 schema 里；一个邮箱一个 schema |
| `outlook.stores` | `["mailbox", "pst"]` | 索引什么（没有 `"mailbox"` 时 schema 不绑定邮箱） |
| `outlook.exclude_folders` | `[]` | 文件夹名，或存储之下的路径（`Inbox\Newsletters`），连同其下所有内容一起排除 |
| `outlook.start_if_needed` | `false` | Outlook 没在运行时启动它（没有窗口） |
| `sync.background` | `true` | `serve` 在一个线程里让索引保持最新 |
| `sync.interval_minutes` | `10` | `serve` 里一次同步结束与下一次开始之间的间隔 |
| `sync.pause_ms` | `0` | 每读一封邮件后暂停多久 |
| `sync.body_max_chars` | `2000000` | 更长的正文会被截断；HTML 比它更长的邮件不保存 HTML 和图片，只显示文字 |
| `sync.batch_size` | `50` | 每次写数据库的邮件数 |
| `sync.mirror_deletions` | `true` | 把在 Outlook 中消失的邮件从索引中删除 |
| `sync.mass_delete_percent` / `mass_delete_min` | `10` / `1000` | 删除保护 |
| `sync.skip_duplicates` | `true` | 当索引里已经有同一封邮件时，不索引这个项目：`.pst` 里的副本（邮箱优先），或者一封邮件的第二次投递（最先到达的那份留下） |
| `sync.incremental` | `true` | 只读文件夹水位线之后变化的部分 |
| `sync.watermark_overlap_minutes` | `30` | 只看变化的扫描从水位线之前这么久开始 |
| `sync.full_scan_hours` | `24` | 一个文件夹最长多久不做完整扫描；`0`：每次运行都做 |
| `sync.check_folder_counts` | `true` | 文件夹的条目数出现无法解释的变化时完整扫描它 |
| `attachments.dir` | 空 | 附件文件夹；空：不保存附件 |
| `attachments.skip_types` | 程序和脚本 | 不保存的文件类型（不带点）；`[]`：全部保存 |
| `attachments.max_size_mb` | `0` | 更大的附件不保存；`0`：不限 |
| `attachments.min_free_mb` | `2048` | 磁盘剩余空间低于此值时停止保存 |
| `attachments.slice_minutes` | `10` | `serve` 的一次运行最多花这么久保存附件，然后去找新邮件，再接着做；`0`：不限（`maillens sync` 不受限） |
| `attachments.gc_interval_hours` | `24` | `serve` 每隔这么久删除没人引用的文件；`0`：只用 `maillens gc` |
| `attachments.gc_min_age_hours` | `24` | 清理时不动更新的文件 |
| `web.listen` | `127.0.0.1:8765` | 除非 `auth.enabled`，必须是回环地址 |
| `web.page_size` | `50` | 每页结果数（页面按它计算总页数） |
| `web.base_path` | 空 | 反向代理把页面放在某个路径之下时的前缀，例如 `/maillens`；代理要保留它 |
| `web.trusted_proxies` | `["127.0.0.1", "::1"]` | 其 `X-Forwarded-For` 会被相信的代理（地址或 `10.0.0.0/8` 这样的网段） |
| `web.allowed_hosts` | `[]` | `auth.enabled` 时：页面应答的主机名；空：任意 |
| `web.photo_url_template` | `/api/static/hr/{ee_code}.webp` | 人的头像，同一主机之下的地址；空：只显示首字母 |
| `web.office_open.enabled` | `true` | 点击 Excel、Word 或 PowerPoint 附件时用相应程序打开（需要 `attachments.dir`） |
| `web.office_open.mode` | `ofv` | `ofv`：Office 打开只读副本；`ofe`：用于编辑（是副本：不会存回邮件） |
| `web.office_open.excel` / `word` / `powerpoint` | Dash 应用的列表 | 用各个程序打开的文件类型（不带点），例如 `["xlsx", "csv"]`；不在任何一个列表里的类型就是下载 |
| `auth.enabled` | `false` | 打开登录 |
| `auth.owner_email` | 空 | 邮箱主人的邮箱地址：地址等于它的已启用账号是管理员 |
| `auth.session_hours` | `24` | 空闲的登录保持有效多久（1 到 168） |
| `auth.password_login` | `true` | 登录页要求输入账号和口令 |
| `auth.dash_api_url` / `dash_api_key` | 空 | Dash 应用的 API（含 `/api`）及 MailLens 在其中的程序密钥（自 0.3.6 起）：用来检查口令，以及找出 Windows 登录对应的人 |
| `auth.dash_api_salt` | 空 | Dash 应用的 `api.salt_3`，没有 `dash_api_key` 时用它签名 |
| `auth.sso_server` | 空 | Windows 单点登录服务的主机；空：没有 Windows 登录 |
| `auth.sso_key` | 空 | MailLens 在该服务中的 key（自 0.2.7 起，在那里用 `scripts/new_key.py maillens` 生成）；设置了 `auth.sso_server` 时必须有 |
| `auth.sso_require_same_ip` | `true` | Windows 登录只对发起它的那个地址有效 |
| `auth.users.host` / `port` / `database` / `user` / `password` / `sslmode` / `schema` / `table` | 空 / `5432` / `Auth` / 空 / 空 / `disable` / 空 / `T_USER_ALL` | 账号表，只读；schema 为空时使用连接的 search path |
| `auth.redis.host` / `port` / `db` / `password` | 空 / `6379` / `0` / 空 | 会话保存在哪里；host 为空时保存在内存里 |
| `search.max_candidates` | `5000` | 按相关度排序的匹配数 |
| `smtp.host` / `port` | 空 / `587` | 未读邮件通知通过它发出的邮件服务器：本程序里唯一带着邮件文本的连接 |
| `smtp.security` | `starttls` | `starttls`（发送任何东西之前先升级成加密）、`tls`（从第一个字节起加密）或 `none`（你自己网络里没有加密的邮件服务器；有登录时口令以明文发送，且只发给私有网络的地址） |
| `smtp.user` / `password` | 空 | 登录（PLAIN 或 LOGIN）；两个都填或都不填；口令走加密的连接，`none` 时以明文发给本机或私有网络的地址（程序拒绝其他地址） |
| `smtp.from` | 空 | 通知的发件地址（通常必须是登录账号自己的地址） |
| `hooks.unread_notify.enabled` | `false` | 打开未读邮件通知（见"未读邮件通知"）；关闭的部分不检查 |
| `hooks.unread_notify.to` | 空 | 另一个邮箱的地址 |
| `hooks.unread_notify.after_minutes` | `10` | 邮件要这么久一直未读（1 到 720） |
| `hooks.unread_notify.max_age_minutes` | `60` | 更早的邮件永远不通知（必须大于 `after_minutes`，最大 4320） |
| `hooks.unread_notify.body_chars` | `300` | 通知里显示邮件正文的多少个字符；`0`：不显示（最大 2000） |
| `log.dir` / `log.level` | `logs` / `info` | 每天一个文件；`debug`、`info`、`warn`、`error` |
| `update.enabled` | `false` | `serve` 的自动更新（[docs/auto_update.md](docs/auto_update.md)）；关闭时这一部分除了间隔都不检查 |
| `update.release_dir` | 空 | 发布文件夹（程序 `maillens.exe` 和它的清单 `maillens.json`），本机磁盘或共享文件夹；相对于 `config` 的上一级 |
| `update.hmac_key` | 空 | 发布的清单必须用它签名的 key（与 `scripts\release.ps1` 用的相同）；机密 |
| `update.interval_minutes` | `5` | 两次查找发布之间的分钟数（1 到 1440） |
| `mailbox.name` | 空 | 登记表的页面上这个邮箱的名字（[docs/mailboxes.md](docs/mailboxes.md)）；空：Outlook 里的名字 |
| `mailbox.mode` | `shared` | 邮箱第一次登记时，所有者以外谁能看到邮件：`shared`（每个登录的人看到与自己相关的邮件）或 `private`（谁也看不到）；之后由所有者在页面上修改 |
| `mailbox.attachments_path` | 空 | 其他电脑访问附件文件夹的路径（共享文件夹），供其他电脑上登记表的页面使用；空：`attachments.dir` |
| `clients.enabled` | `false` | 网页接受 maillens 的客户端（[docs/client.md](docs/client.md)）；需要 `auth.enabled` |
| `clients.allowed` | `[]` | 可以用客户端同步邮箱的工号 |
| `clients.attachments_dir` | 空 | 客户端上传的附件放在哪个文件夹（下面每个 schema 一个文件夹）；相对于 `config` 的上一级；空：客户端不能把附件存到网页 |
| `clients.max_upload_mb` / `clients.token_days` / `clients.schema_prefix` | `100` / `90` / `ml_` | 上传和请求的上限；客户端的登录不用时能保持的天数；个人 schema 的开头（后接工号） |
| `clients.notices` | `true` | （0.3.3）客户端要求时，网页通过 `smtp`（必须完整）替它发送未读邮件提醒；`false`：客户端自己发送 |

## 故障排除

| 现象 | 原因与处理 |
|---|---|
| `cannot connect to Outlook (HRESULT 0x800401E3)` | Outlook 没在运行，或运行在另一个权限级别。先启动 Outlook，再从普通（非管理员）终端启动 maillens，方式与启动 Outlook 一样；或者设置 `outlook.start_if_needed`。`serve` 会等待，并每两分钟重试。 |
| `the schema belongs to another mailbox` | 之前有别的邮箱同步进了这个 schema。给这个邮箱一个自己的 `postgres.schema`（提示里会建议一个名字）。 |
| `a store could not be opened ... archive.pst cannot be opened` | 别的 Outlook（另一台机器？）正打开着这个 `.pst`。这个存储会被跳过，直到它空闲；不会从中删除任何东西。 |
| `the disk of the attachment folder has ... free` | 腾出一些空间，或调低 `attachments.min_free_mb`；下一次运行会继续保存。 |
| `check` 卡在 "reading a message" | Outlook 弹出了安全提示（编程访问）。请回答它，或查看 文件 > 选项 > 信任中心 > 信任中心设置 > 编程访问。 |
| `web server: listen tcp ... bind: ...` | 端口被别的程序占用（例如百度拼音输入法监听 8765）。把 `web.listen` 改成空闲端口，如 `127.0.0.1:8766`。 |
| `the password is wrong or missing` | 设置 `postgres.password` 或 `MAILLENS_PG_PASSWORD`。 |
| `serve` 启动时出现 `sign-in: ...` | 账号表、Redis 或某个 `auth.*` 设置用不了；`maillens check` 会显示是哪一部分。 |
| 登录页提示 "此账号未启用" | 该账号在 `T_USER_ALL` 里最新的一行没有启用。请联系 Dash 应用的管理员。 |
| 某人什么也看不到，并提示账号没有邮箱地址 | 它在 `T_USER_ALL` 里的 `Email` 是空的。只有邮箱地址才能让一个人看到邮件。 |
| 某人看不到自己在收件人里的邮件 | 收件人阶段还没处理到它（`maillens status`，日志里的 "recipients progress"）；收件人是一个从未解析成 SMTP 地址的名字；或者邮件发给了他所在的通讯组列表（只有列表自己的地址会匹配）。 |
| `check`：`accounts FAILED ... no active account has the address in auth.owner_email` | 这样就没有人是管理员。把 `auth.owner_email` 设成主人在账号表里的地址。 |
| `the database does not exist` | 创建它（安装与使用，第 1 步）。 |
| `another sync is already running` | `maillens serve` 或另一个 `maillens sync` 正在处理同一个数据库。 |
| `refusing to remove this many messages` | 可能是 Outlook 里缺了某个存储或文件夹（`.pst` 被卸载了？）。用 `maillens check -v` 检查；如果确实要删除：`maillens sync -allow-mass-delete`。 |
| 附件无法下载："not in the attachment folder of this machine" | 文件是别的机器保存的：把 `attachments.dir` 设为它的文件夹（共享），或者在这里运行 `maillens sync`。 |
| **在 Outlook 中打开**按钮没有出现，或者提示无法打开 | 它只给邮箱主人，并且只在运行 MailLens 的那台电脑上（通过 nginx 时也一样：nginx 在 `X-Forwarded-For` 里传来的地址必须是那台电脑的地址）。Outlook 必须在与 maillens 相同的权限级别上运行，邮件还必须在里面：已从 Outlook 中移除的 `.pst` 里的邮件不在其中。主人看不到按钮时，日志会对每个地址说一次（`Open in Outlook is not offered ... client=<地址>`）。 |
| 点击 Excel、Word 或 PowerPoint 附件没有反应，或者 Office 报告找不到文件 | 浏览器问是否打开该程序时被回答了"否"，或者没有安装 Office（文件名旁边的箭头可以保存文件）。链接十分钟后失效（再点一次），而且 Office 必须能用与浏览器相同的主机名访问到 `/maillens/office/` 之下的页面（在那里要求登录的代理会挡住它）。 |
| 某个词没有结果 | "the"、"after" 这类词会被忽略；换一个词，或者在页面提示排序被截断时改为按最新排序。 |
| 没有人员头像，只有首字母 | 页面是用程序自己的地址打开的，而不是通过反向代理、用 Dash 应用的主机名打开的（头像在那个主机名之下），`web.photo_url_template` 为空，或者这个人没有头像。 |
| 邮件显示为文字，而不是它在 Outlook 中的样子 | 它的排版尚未读取（主人的状态里会说明还有多少封在等待）、它是纯文本邮件、它的 HTML 超过 `sync.body_max_chars`，或者没有设置 `attachments.dir`。 |
| `N folder(s) could not be scanned` | 查看日志（`logs\maillens-YYYYMMDD.log`）；该次运行没有从那个存储删除任何东西。 |
| `serve` 被杀掉后留下一个无窗口的 Outlook | Windows 会在几分钟后（测试中是 8 分钟）放开它。要立刻结束它：`$env:MAILLENS_TEST_OUTLOOK_QUIT = "1"; go test -run TestOutlookQuitHeadless ./internal/source/outlook`。共享上的 `.pst` 打开着时，绝不要杀 Outlook。 |
| 我发出的邮件只显示我的姓名，没有头像也没有标记 | 索引里这封邮件的发件人没有地址：Outlook 在账号自己发出的大部分邮件上不记录它。同步在完整扫描文件夹时会补上；其余的请先备份数据库，再运行 `maillens fixsenders -apply`（先看报告）。Outlook 告诉了账号的地址时，`maillens check` 显示 `own address: ok`。 |
| 同一封邮件在结果里出现两次 | 它在索引里有两份：在两个存储里（备份到 `.pst`），或者在一个存储里出现两次（你发给一个你也在其中的群组的邮件，在"已发送邮件"里有一份，在它被投递到的文件夹里还有一份）。`maillens dedupe` 会显示有多少份副本，`maillens dedupe -apply` 删除它们；同步不会把它们再带回来（`sync.skip_duplicates`）。没有 Message-ID 的邮件无法匹配；报告里会数出这些。 |
| `maillens hook -test`：`smtp connect failed`、`smtp tls failed`、`smtp auth failed: the server answered 535` …… | 阶段说明对话停在了哪里，代码说明服务器回答了什么（不显示应答的文字：它通常会重复一个地址）。`connect`：`smtp.host`、`smtp.port` 或防火墙。`tls`：`smtp.security` 与端口不符（587 是 `starttls`，465 是 `tls`），这台电脑不信任服务器的证书，或者服务器根本没有加密（信息里说它没有提供 STARTTLS：有些内网中继只说明文 SMTP）。对这样的服务器把 `smtp.security` 设为 `none`；它要求登录时，用户名和口令可以照填（口令会以明文发送，而且只发给本机或私有网络的地址：公网地址的服务器会被拒绝，错误信息说明口令没有发出）。`auth`：用户或口令不对，或者服务器没有提供 PLAIN 或 LOGIN。`from` 和 `to`：服务器拒绝了一个地址（`smtp.from` 通常必须是登录账号自己的地址）。 |
| 未读邮件通知没有来 | `maillens hook -dry-run` 会说它看到了什么：还没有足够旧的邮件（索引只和上一次同步一样新，见 `sync.interval_minutes`）、Outlook 说已经读过的邮件、连不上 Outlook，或者最近一小时已经有 30 次通知。邮件必须在收件箱本身里（不在子文件夹里），并且最多在 `max_age_minutes` 分钟之前收到。`serve -no-sync` 不运行通知。日志里出现 `the notice of unread mail failed` 时，说明邮件服务器没能用上（文字里写着阶段，connect、tls、hello、auth、from、to 或 data，以及它应答的代码）：邮件会等着，服务器一恢复就通知，只要它们还比 `max_age_minutes` 新；永久被拒绝的登录只每 30 分钟再试一次，重新启动 `maillens` 会立刻再试。 |

## 限制

只支持经典版 Outlook；只支持主邮箱和已挂载的 `.pst` 文件；缓存模式下只有 Outlook 已下载的邮件；英文全文检索（其他语言会保存，但不做词干化，中日文也不会切分成词）；不索引附件内容；哪些文件夹不读，见 [docs/adr/0001](docs/adr/0001-which-items-and-folders-are-read.md)；一个 schema 只放一个邮箱；没有 Message-ID 的邮件无法被识别为另一个存储里邮件的副本；"在 Outlook 中打开"只在运行 MailLens 的那台电脑上对邮箱主人有效，要求 Outlook 正在运行、邮件还在里面；有登录的页面只按邮箱地址把人与邮件对应起来，所以发给他所在的通讯组列表的邮件不算他的，而且在收件人阶段完成之前（升级到 0.1.4 之后），人们能看到的邮件比最终的少。邮件的排版只有在设置了 `attachments.dir` 时才会显示（否则邮件只显示文字），其他网站的图片绝不加载，邮件是否未读只给邮箱主人看。结果里的标记按账号的邮箱地址判断，所以发给通讯组列表的邮件没有标记，没有登录的页面也没有；`maillens fixsenders` 无法知道一封没有发件人地址的邮件是谁的，它只看姓名（以及 `-all`）。未读邮件通知只认主邮箱的收件箱（不含它的子文件夹），和发现邮件的那次同步一样晚，Outlook 没在运行时（或者只有一个由 `outlook.start_if_needed` 启动的、没有窗口的 Outlook 时）什么也不发，也不能用 NTLM 或 Kerberos 登录。完整列表见 `docs/design.md` 和 `docs/web.md`。

## 开发

```powershell
.\scripts\build.ps1                       # go vet、go test、go build
go test ./...                             # 没有下面的变量时，跳过 PostgreSQL 和 Outlook 测试
$env:MAILLENS_TEST_PG = 'postgres://postgres@127.0.0.1:55439/postgres?sslmode=disable'
go test ./internal/store/pg/              # 需要一个临时的 PostgreSQL：它会创建并删除 schema maillens_it
go test -p 1 ./...                        # 设置了 MAILLENS_TEST_PG 时：一次一个包（它们共用数据库的登记表）
go test -fuzz FuzzRender -fuzztime 60s ./internal/mailhtml/   # 对邮件 HTML 渲染器的模糊测试
.\scripts\release.ps1                     # 给另一台机器用的包，放在 release\ 里
```

针对**真实 Outlook** 的测试（`internal/source/outlook`，`TestOutlook...`）需要 `MAILLENS_TEST_OUTLOOK=1`、Outlook 处于关闭状态（测试会自己启动一个无窗口的，权限级别与测试相同）、期间没有人启动 Outlook；`TestOutlookEndToEnd` 还需要 `MAILLENS_TEST_PG`。它们会把一个装着虚构邮件的临时 `maillens-test-*.pst` 挂到你的配置文件上，只对它操作，结束时移除；崩溃的运行留下的存储会由下一次运行移除。它们绝不会写入真实邮箱（修改之前请先读 `AGENTS.md` 10.9）。

有三个测试查看你**正在运行**的 Outlook，不需要临时存储，都用同一个变量：`TestOutlookKindsOfItemsInTheRunningMailbox` 读取每一个不是邮件的项目，并比较行数和项目数；`TestOutlookKindsOfItemsFromFiles` 从临时文件夹里的 `.msg` 文件打开二十种虚构的项目（`-run TestOutlookKinds`；两者都不在 Outlook 里保存任何东西）；还有 `TestOutlookInboxAndReadStateOfTheRunningMailbox`（`$env:MAILLENS_TEST_OUTLOOK_READONLY = "1"; go test -count=1 -v -run TestOutlookInboxAndReadState ./internal/source/outlook`，要在启动 Outlook 的那个终端里运行）。它找到主邮箱的收件箱，检查它的路径就是扫描给它的路径（未读邮件通知向索引要的就是这个路径），并用扫描和通知读取已读状态的两种方式，比较其中最新邮件的已读状态。它只读（不开窗口，不把任何邮件标为已读，不启动 Outlook），只报告数量；请先把收件箱里的一封邮件标为未读，否则它只会看到已读的邮件。

目录结构：`cmd/maillens`（命令和后台线程）、`internal/source`（与 Outlook 的接口）和 `internal/source/outlook`（COM）、`internal/engine`（同步）、`internal/hook`（未读邮件通知）、`internal/mailer`（通过 SMTP 发邮件）、`internal/attach`（附件文件夹）、`internal/mailhtml`（邮件的 HTML）、`internal/store` 和 `internal/store/pg`（PostgreSQL）、`internal/web`（页面和 API）、`internal/auth`（会话、登录、守卫）、`internal/access`（谁能看哪些邮件）、`internal/accounts`（账号表）、`internal/dashapi`（Dash 应用和 Windows 单点登录服务）、`internal/i18n`（中英文文字）、`internal/config`、`internal/logx`、`internal/model`、`internal/version`、`scripts`（构建、发布和图标生成）。修改规则见 `AGENTS.md`。文档见 `docs/README.md`。
