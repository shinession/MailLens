package pg

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// searchExpr is the text search column. The subject weighs most, then the sender, then the recipients and attachment
// names, then the body. A tsvector cannot be larger than 1 MB, so only the first 400,000 characters of a body are
// indexed; the whole body is still stored and shown.
//
// Angle brackets are turned into spaces first: the parser of PostgreSQL reads <ABC123> as an HTML tag and drops it,
// and with it the part number, lot number or error code that mail often puts between brackets. Addresses and web
// addresses in brackets survive either way. The snippet in search.go does the same, so that the match is marked.
const searchExpr = `
	setweight(to_tsvector('english', translate(coalesce(subject, ''), '<>', '  ')), 'A') ||
	setweight(to_tsvector('english', translate(coalesce(sender_name, '') || ' ' || coalesce(sender_email, ''), '<>', '  ')), 'B') ||
	setweight(to_tsvector('english', translate(coalesce(to_names, '') || ' ' || coalesce(cc_names, '') || ' ' || coalesce(attachment_names, ''), '<>', '  ')), 'C') ||
	setweight(to_tsvector('english', translate(left(coalesce(body, ''), 400000), '<>', '  ')), 'D')`

// migrations are applied in order, once. Each entry is a list of statements (the driver runs one statement at a time).
var migrations = [][]string{
	{ // 1: the messages, their search index and the log of the runs
		`CREATE TABLE IF NOT EXISTS {s}.message (
			id                  bigserial   PRIMARY KEY,
			store_key           text        NOT NULL,
			entry_id            text        NOT NULL,
			folder_path         text        NOT NULL,
			internet_message_id text        NOT NULL DEFAULT '',
			subject             text        NOT NULL DEFAULT '',
			sender_name         text        NOT NULL DEFAULT '',
			sender_email        text        NOT NULL DEFAULT '',
			to_names            text        NOT NULL DEFAULT '',
			cc_names            text        NOT NULL DEFAULT '',
			received_at         timestamptz,
			modified_at         timestamptz,
			size_bytes          bigint      NOT NULL DEFAULT 0,
			importance          smallint    NOT NULL DEFAULT 1,
			has_attachments     boolean     NOT NULL DEFAULT false,
			attachment_names    text        NOT NULL DEFAULT '',
			body                text        NOT NULL DEFAULT '',
			body_truncated      boolean     NOT NULL DEFAULT false,
			fetch_error         text        NOT NULL DEFAULT '',
			indexed_at          timestamptz NOT NULL DEFAULT now(),
			search              tsvector GENERATED ALWAYS AS (` + searchExpr + `) STORED,
			CONSTRAINT message_store_entry_key UNIQUE (store_key, entry_id)
		)`,
		`CREATE INDEX IF NOT EXISTS message_search_idx   ON {s}.message USING gin (search)`,
		`CREATE INDEX IF NOT EXISTS message_received_idx ON {s}.message (received_at DESC NULLS LAST, id DESC)`,
		`CREATE INDEX IF NOT EXISTS message_folder_idx   ON {s}.message (folder_path)`,
		`CREATE INDEX IF NOT EXISTS message_msgid_idx    ON {s}.message (internet_message_id) WHERE internet_message_id <> ''`,
		`CREATE TABLE IF NOT EXISTS {s}.sync_run (
			id          bigserial   PRIMARY KEY,
			started_at  timestamptz NOT NULL,
			finished_at timestamptz NOT NULL,
			kind        text        NOT NULL,
			added       integer     NOT NULL DEFAULT 0,
			updated     integer     NOT NULL DEFAULT 0,
			moved       integer     NOT NULL DEFAULT 0,
			deleted     integer     NOT NULL DEFAULT 0,
			failed      integer     NOT NULL DEFAULT 0,
			note        text        NOT NULL DEFAULT ''
		)`,
	},
	{ // 2: attachment files, the watermark of every folder, the mailbox a schema belongs to
		// attachments_done_at is NULL until the attachments of the message were looked at; a re-read message resets it
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS attachments_done_at timestamptz`,
		// A message that has attachments and was not looked at yet is "pending". Messages without attachments never are.
		`CREATE INDEX IF NOT EXISTS message_att_pending_idx ON {s}.message (store_key, received_at DESC NULLS LAST, id DESC)
			WHERE has_attachments AND attachments_done_at IS NULL`,
		// one row per file in the attachment folder; uid is its name there: <md5>.<type>
		`CREATE TABLE IF NOT EXISTS {s}.attachment (
			uid        text        PRIMARY KEY,
			md5        text        NOT NULL,
			type       text        NOT NULL,
			size_bytes bigint      NOT NULL,
			added_at   timestamptz NOT NULL DEFAULT now()
		)`,
		// the attachments of a message; uid is NULL when the data was not saved (state says why). The file stays when the
		// message goes: maillens gc removes the files that no row refers to.
		`CREATE TABLE IF NOT EXISTS {s}.message_attachment (
			message_id bigint  NOT NULL REFERENCES {s}.message (id) ON DELETE CASCADE,
			position   integer NOT NULL,
			file_name  text    NOT NULL,
			size_bytes bigint  NOT NULL DEFAULT 0,
			uid        text    REFERENCES {s}.attachment (uid),
			state      text    NOT NULL,
			PRIMARY KEY (message_id, position)
		)`,
		`CREATE INDEX IF NOT EXISTS message_attachment_uid_idx ON {s}.message_attachment (uid) WHERE uid IS NOT NULL`,
		// what the last scans of a folder left behind: the watermark and the counts that tell whether the next run can
		// read only what changed
		`CREATE TABLE IF NOT EXISTS {s}.scan_state (
			store_key     text        NOT NULL,
			folder_path   text        NOT NULL,
			watermark     timestamptz,
			item_count    integer     NOT NULL DEFAULT -1,
			indexed_count integer     NOT NULL DEFAULT 0,
			last_full_at  timestamptz,
			PRIMARY KEY (store_key, folder_path)
		)`,
		// the mailbox this schema belongs to: at most one row
		`CREATE TABLE IF NOT EXISTS {s}.mailbox (
			singleton   boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
			mailbox_key text        NOT NULL,
			bound_at    timestamptz NOT NULL DEFAULT now()
		)`,
	},
	{ // 3: who a message is about, so that a person can be shown the mail they are part of
		// people: the lower case SMTP addresses of the sender and of everybody in To, Cc and Bcc, each once. It is the only
		// thing a person is matched against; display names are never used for that. bcc_names and bcc_addrs are the Bcc list,
		// which only the owner of the mailbox is shown. recipients_done_at is NULL until the recipients were read from
		// Outlook (the messages indexed before this version, and the ones that could not be read).
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS bcc_names text NOT NULL DEFAULT ''`,
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS bcc_addrs text[] NOT NULL DEFAULT '{}'`,
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS people text[] NOT NULL DEFAULT '{}'`,
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS recipients_done_at timestamptz`,
		// The sender is known for every message already, so the mail a person sent is theirs at once; the recipients follow
		// as the background pass reads them. Only a text that can be an address goes in (one @ with something on both
		// sides, no space, comma, semicolon, angle bracket, quote or backslash: model.ValidAddress), trimmed of spaces,
		// tabs and line breaks.
		`UPDATE {s}.message SET people = ARRAY[lower(btrim(sender_email, E' \t\r\n'))]
			WHERE people = '{}' AND lower(btrim(sender_email, E' \t\r\n')) ~ '^[^@[:space:],;<>"\\]+@[^@[:space:],;<>"\\]+$'`,
		`CREATE INDEX IF NOT EXISTS message_people_idx ON {s}.message USING gin (people)`,
		// the messages whose recipients still have to be read (the same shape as the index of the attachment pass)
		`CREATE INDEX IF NOT EXISTS message_rcpt_pending_idx ON {s}.message (store_key, received_at DESC NULLS LAST, id DESC)
			WHERE recipients_done_at IS NULL AND fetch_error = ''`,
	},
	{ // 4: unread mail, the HTML of a mail with its pictures, and who a mail went to (names and addresses, to show)
		// unread: the read state of the mail in Outlook, which is the state of the owner of the mailbox. A mail is known as
		// unread from the scan that reads its row, and the last statement of this migration makes the next run scan every
		// folder completely, so that the mail that is unread now is found.
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS unread boolean NOT NULL DEFAULT false`,
		`CREATE INDEX IF NOT EXISTS message_unread_idx ON {s}.message (received_at DESC NULLS LAST, id DESC) WHERE unread`,
		// body_html: the HTML of the mail as Outlook gives it, empty for a plain text mail (and for one whose HTML is too
		// large to keep). recipients: who the mail went to, as [{"k":1,"n":"name","a":"address"}], to show them with their
		// pictures; who may see the mail is decided by people and never by this. content_done_at is NULL until the content
		// pass has read the message: that is every message that was indexed before this version.
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS body_html text NOT NULL DEFAULT ''`,
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS recipients jsonb NOT NULL DEFAULT '[]'::jsonb`,
		`ALTER TABLE {s}.message ADD COLUMN IF NOT EXISTS content_done_at timestamptz`,
		`CREATE INDEX IF NOT EXISTS message_content_pending_idx ON {s}.message (store_key, received_at DESC NULLS LAST, id DESC)
			WHERE content_done_at IS NULL AND fetch_error = ''`,
		// the pictures that the HTML of a message shows inside its text, by the reference the HTML uses (a lower case
		// content id). Their files are in the attachment folder like every attachment; uid is NULL when one was not saved.
		`CREATE TABLE IF NOT EXISTS {s}.message_inline (
			message_id bigint  NOT NULL REFERENCES {s}.message (id) ON DELETE CASCADE,
			content_id text    NOT NULL,
			position   integer NOT NULL,
			file_name  text    NOT NULL,
			size_bytes bigint  NOT NULL DEFAULT 0,
			uid        text    REFERENCES {s}.attachment (uid),
			state      text    NOT NULL,
			PRIMARY KEY (message_id, content_id)
		)`,
		`CREATE INDEX IF NOT EXISTS message_inline_uid_idx ON {s}.message_inline (uid) WHERE uid IS NOT NULL`,
		`UPDATE {s}.scan_state SET watermark = NULL, last_full_at = NULL`,
	},
	{ // 5: what a hook (the notice of unread mail) decided about a message, so that no mail is told about twice
		// One row per hook and message: outcome is sent, read, gone, skipped or failed (model.Notice*). batch is the number
		// of the notice that carried the message (NULL unless it was sent), which is how the notices of the last hour are
		// counted. The row goes with the message. Nothing here changes a message and no scan is made again.
		`CREATE SEQUENCE IF NOT EXISTS {s}.hook_notice_batch_seq`,
		`CREATE TABLE IF NOT EXISTS {s}.hook_notice (
			hook       text        NOT NULL,
			message_id bigint      NOT NULL REFERENCES {s}.message (id) ON DELETE CASCADE,
			outcome    text        NOT NULL,
			batch      bigint,
			decided_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (hook, message_id)
		)`,
		`CREATE INDEX IF NOT EXISTS hook_notice_sent_idx ON {s}.hook_notice (hook, decided_at) WHERE outcome = 'sent'`,
	},
	{ // 6: single messages that the owner of the mailbox shared, on a page of the register of the database
		// One row per message and key: the key is the lower case address of the person it is shared with, or '*' for
		// everybody who signs in (model.ShareKey). shared_by is the employee code of the owner who shared it. The row goes
		// with the message. A page reads the shares of a mailbox only when its index is at this version (model.Mailbox.Shares).
		`CREATE TABLE IF NOT EXISTS {s}.share (
			message_id bigint      NOT NULL REFERENCES {s}.message (id) ON DELETE CASCADE,
			grantee    text        NOT NULL CHECK (grantee = '*' OR (grantee = lower(grantee) AND position('@' IN grantee) > 1)),
			shared_by  text        NOT NULL DEFAULT '',
			shared_at  timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (message_id, grantee)
		)`,
		`CREATE INDEX IF NOT EXISTS share_grantee_idx ON {s}.share (grantee, message_id)`,
	},
	{ // 7: which rule about the items of a folder its last complete scan followed (engine.ItemRule)
		// Every row starts at 0, the rule of the versions before 0.3.4, which read mail only. A program with another rule
		// scans the folder completely once and writes its own number. A client of an older version that is still at work on this
		// schema writes 0 again, so that the first run of the new client makes its complete scan whoever was there before it;
		// setting last_full_at to NULL here, as migration 4 does, would be used up by that older client.
		`ALTER TABLE {s}.scan_state ADD COLUMN IF NOT EXISTS item_rule integer NOT NULL DEFAULT 0`,
	},
}

// shareMinVersion is the schema version of an index that can hold shares (the table share).
const shareMinVersion = 6

// Migrate creates the schema and the tables, or brings them up to date. It is safe to run again and to run from
// two programs at once.
func (d *DB) Migrate(ctx context.Context) error {
	if err := d.checkServerVersion(ctx); err != nil {
		return err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := d.migrateTx(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// checkServerVersion refuses a server that cannot hold the tables (the search column is a generated column).
func (d *DB) checkServerVersion(ctx context.Context) error {
	var vnum string
	if err := d.pool.QueryRow(ctx, `SHOW server_version_num`).Scan(&vnum); err != nil {
		return fmt.Errorf("read the server version: %w", err)
	}
	if n, _ := strconv.Atoi(vnum); n < 120000 {
		return fmt.Errorf("PostgreSQL 12 or newer is required (generated columns), the server reports %s", vnum)
	}
	return nil
}

// migrateTx is Migrate inside a transaction of the caller, which commits it (copyindex creates the tables and fills them
// in one transaction). It takes the lock of the migration of the schema, which the transaction holds until its end.
func (d *DB) migrateTx(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, d.schema+"/migrate"); err != nil {
		return err
	}
	// CREATE SCHEMA IF NOT EXISTS checks the CREATE privilege on the database before it looks whether the schema exists,
	// so a schema that an administrator made for a user without that privilege must not be created again.
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, d.schema).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, d.q(`CREATE SCHEMA IF NOT EXISTS {s}`)); err != nil {
			return fmt.Errorf("create schema %s (the database user needs the CREATE privilege on the database, or the schema must exist): %w", d.schema, err)
		}
	}
	if _, err := tx.Exec(ctx, d.q(`CREATE TABLE IF NOT EXISTS {s}.schema_version (version integer NOT NULL)`)); err != nil {
		return err
	}
	var cur int
	if err := tx.QueryRow(ctx, d.q(`SELECT COALESCE(max(version), 0) FROM {s}.schema_version`)).Scan(&cur); err != nil {
		return err
	}
	for i, stmts := range migrations {
		v := i + 1
		if v <= cur {
			continue
		}
		for _, s := range stmts {
			if _, err := tx.Exec(ctx, d.q(s)); err != nil {
				return fmt.Errorf("migration %d: %w", v, err)
			}
		}
		if _, err := tx.Exec(ctx, d.q(`INSERT INTO {s}.schema_version (version) VALUES ($1)`), v); err != nil {
			return err
		}
		d.log.Info("database migrated", "schema", d.schema, "version", v)
	}
	return nil
}

// SchemaVersion returns the applied schema version, 0 when the schema has not been created yet.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var reg *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, `"`+d.schema+`".schema_version`).Scan(&reg); err != nil {
		return 0, err
	}
	if reg == nil {
		return 0, nil
	}
	var v int
	err := d.pool.QueryRow(ctx, d.q(`SELECT COALESCE(max(version), 0) FROM {s}.schema_version`)).Scan(&v)
	return v, err
}

// LatestSchemaVersion is the version a fully migrated database has.
func LatestSchemaVersion() int { return len(migrations) }
