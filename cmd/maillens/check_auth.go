package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"maillens/internal/accounts"
	"maillens/internal/auth"
	"maillens/internal/config"
	"maillens/internal/dashapi"
)

// authCheckTimeout is how long one of the sign-in checks may take before it is reported as failed.
const authCheckTimeout = 15 * time.Second

// quiet is the logger of the checks: they report through their rows, and the libraries they call must not print
// next to them.
var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// rowFunc writes one line of the report of "maillens check".
type rowFunc = func(label, status, detail string)

// checkAuth tests what the sign-in of the web page needs, one row for each part: the table of accounts and the account
// of the owner, the Dash application that checks the passwords, the Windows sign-on service and Redis. It changes
// nothing and prints no address and no name. It returns false when the page could not be used as configured.
func checkAuth(ctx context.Context, cfg *config.Config, row rowFunc) bool {
	a := cfg.Auth
	if !a.Enabled {
		row("sign-in", "ok", "off (auth.enabled is false): the page answers this computer only and shows all mail")
		return true
	}
	how := "password"
	if !a.PasswordLogin {
		how = "no password"
	}
	if a.SSOServer != "" {
		how += " and Windows sign-in"
	}
	row("sign-in", "ok", fmt.Sprintf("on: %s; a session ends after %d hour(s) without a request; the page is served below %q",
		how, a.SessionHours, cfg.Web.BasePath+"/"))

	ok := checkAccounts(ctx, a, row)
	if !checkDashAPI(ctx, a, row) {
		ok = false
	}
	if !checkSSO(ctx, a, row) {
		ok = false
	}
	if !checkSessionStore(ctx, a, row) {
		ok = false
	}
	return ok
}

// ownerCounter says how many active accounts have an e-mail address; accounts.Reader is one.
type ownerCounter interface {
	ActiveWithEmail(ctx context.Context, email string) (int, error)
}

// checkAccounts connects to the table of accounts and looks for the owner of the mailbox in it. Without an active
// account that has the address of auth.owner_email nobody is the administrator, and everybody sees only the mail they are
// part of.
func checkAccounts(ctx context.Context, a config.Auth, row rowFunc) bool {
	ctx, cancel := context.WithTimeout(ctx, authCheckTimeout)
	defer cancel()
	reader, err := accounts.Open(ctx, a.Users, quiet)
	if err != nil {
		row("accounts", "FAILED", err.Error())
		return false
	}
	defer reader.Close()
	return checkOwner(ctx, reader, a, row)
}

func checkOwner(ctx context.Context, counter ownerCounter, a config.Auth, row rowFunc) bool {
	n, err := counter.ActiveWithEmail(ctx, a.OwnerEmail)
	where := fmt.Sprintf("%s:%d database %s, table %s", a.Users.Host, a.Users.Port, a.Users.Database, a.Users.Table)
	switch {
	case err != nil:
		row("accounts", "FAILED", where+": "+err.Error())
		return false
	case n == 0:
		row("accounts", "FAILED", where+": no active account has the address in auth.owner_email, so nobody would be the administrator: "+
			"everybody would see only the mail they are part of")
		return false
	case n == 1:
		row("accounts", "ok", where+"; the active account with the address in auth.owner_email is the administrator")
	default:
		row("accounts", "warn", fmt.Sprintf("%s; %d active accounts have the address in auth.owner_email: all of them are administrators", where, n))
	}
	return true
}

// checkDashAPI asks the Dash application a question that reads and changes nothing.
func checkDashAPI(ctx context.Context, a config.Auth, row rowFunc) bool {
	ctx, cancel := context.WithTimeout(ctx, authCheckTimeout)
	defer cancel()
	client := dashapi.New(a.DashAPIURL, a.DashAPISalt, 5*time.Second)
	err := client.Check(ctx)
	switch {
	case errors.Is(err, dashapi.ErrUnauthorized):
		row("Dash API", "FAILED", err.Error()+": auth.dash_api_salt is wrong, or the clocks of this computer and the Dash host differ by more than the hour of the signature")
	case err != nil:
		row("Dash API", "FAILED", err.Error())
	default:
		row("Dash API", "ok", client.Root()+" answers and accepts the signature")
		return true
	}
	return false
}

// checkSSO asks the Windows sign-on service for the result of a token that was never issued. A service that knows the
// key or the signature answers "pending" or "expired" to that; one that does not know it answers 401. Nobody is signed in
// by it.
func checkSSO(ctx context.Context, a config.Auth, row rowFunc) bool {
	if a.SSOServer == "" {
		row("Windows SSO", "ok", "off: auth.sso_server is not set, the login page asks for an account and a password")
		return true
	}
	client, err := newSSO(a)
	if err != nil {
		row("Windows SSO", "FAILED", err.Error())
		return false
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		row("Windows SSO", "FAILED", err.Error())
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, authCheckTimeout)
	defer cancel()
	res, err := client.Result(ctx, hex.EncodeToString(raw[:]))
	switch {
	case err == nil, errors.Is(err, dashapi.ErrSSOPending):
		// a status such as "expired" or "no_user" is an answer too: the service is there and accepts the signature
		how := ", asked with auth.sso_key"
		if a.SSOKey == "" {
			how = ", asked through the Dash application with auth.sso_salt, which every program shares: auth.sso_key is the key of MailLens alone"
		}
		row("Windows SSO", "ok", "the sign-on service answers"+statusNote(res.Status)+how)
		return true
	case errors.Is(err, dashapi.ErrSSOUnavailable):
		secret := "auth.sso_key"
		if a.SSOKey == "" {
			secret = "auth.sso_salt"
		}
		row("Windows SSO", "FAILED", err.Error()+" (check auth.sso_server and "+secret+")")
	default:
		row("Windows SSO", "FAILED", err.Error()+": auth.sso_server may not be the sign-on service")
	}
	return false
}

func statusNote(status string) string {
	if status == "" {
		return ""
	}
	return " (status " + status + " for a token it never issued)"
}

// checkSessionStore connects to Redis, where the sessions are kept. Without a host they are kept in the memory of the
// program: that works, but a restart signs everybody out and only one program can serve the page.
func checkSessionStore(ctx context.Context, a config.Auth, row rowFunc) bool {
	ctx, cancel := context.WithTimeout(ctx, authCheckTimeout)
	defer cancel()
	stores, err := auth.OpenStores(ctx, a.Redis, quiet)
	if err != nil {
		row("Redis", "FAILED", err.Error())
		return false
	}
	defer stores.Close()
	if !stores.Shared {
		row("Redis", "warn", "auth.redis.host is not set: the sessions are kept in the memory of the program, so a restart signs everybody out and only one program can serve the page")
		return true
	}
	row("Redis", "ok", fmt.Sprintf("%s, database %d: the sessions are kept there", a.Redis.Addr(), a.Redis.DB))
	return true
}
