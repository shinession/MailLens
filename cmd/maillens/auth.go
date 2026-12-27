package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"maillens/internal/access"
	"maillens/internal/accounts"
	"maillens/internal/auth"
	"maillens/internal/config"
	"maillens/internal/dashapi"
)

// accountCacheTTL is how long an account is remembered: a person who was deactivated, or whose address changed, is seen
// after at most this long.
const accountCacheTTL = 60 * time.Second

// authStack is the sign-in of the page and what it holds open: the account database and the connection to Redis.
type authStack struct {
	Service *auth.Service
	// People tells who is behind an e-mail address (for the photos of the people of a message, and the names of the people a
	// mail is shared with) and finds people to share a mail with, from the same table.
	People *accounts.Directory
	// Resolver says who an employee code is and what they may see (the clients of maillens ask it for every request).
	Resolver *access.Resolver
	closers  []func()
}

// Close releases the connections.
func (a *authStack) Close() {
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
}

// openAuth builds the sign-in from the settings of the auth section: the table of accounts (read only), the Dash
// application that checks the passwords, the Windows sign-on service when one is set, and the place the sessions are kept
// (Redis, or the memory of this program). It connects to the account database and to Redis, so a wrong address or
// password is reported at the start and not at the first sign-in; the Dash application is only asked when somebody signs
// in (maillens check asks it ahead of time).
// boxes, when not nil, is the register of the database that the page shows: the owner of each mailbox and what the others
// see of it come from there (access.Resolver).
func openAuth(ctx context.Context, cfg *config.Config, log *slog.Logger, boxes access.Mailboxes) (_ *authStack, err error) {
	a := cfg.Auth
	proxies, err := cfg.Web.ProxyPrefixes()
	if err != nil {
		return nil, err
	}
	stack := &authStack{}
	defer func() {
		if err != nil {
			stack.Close()
		}
	}()

	reader, err := accounts.Open(ctx, a.Users, log)
	if err != nil {
		return nil, fmt.Errorf("the account database (auth.users): %w", err)
	}
	stack.closers = append(stack.closers, reader.Close)
	users := accounts.NewDirectory(reader, accountCacheTTL)

	stores, err := auth.OpenStores(ctx, a.Redis, log)
	if err != nil {
		return nil, fmt.Errorf("the session store (auth.redis): %w", err)
	}
	stack.closers = append(stack.closers, stores.Close)

	resolver := &access.Resolver{Users: users, OwnerEmail: a.OwnerEmail, Mailboxes: boxes}
	set := auth.Settings{
		BasePath:         cfg.Web.BasePath,
		SessionTTL:       time.Duration(a.SessionHours) * time.Hour,
		Log:              log,
		Authorizer:       resolver,
		Directory:        auth.NewDashDirectory(newDashAPI(a)),
		PasswordLogin:    a.PasswordLogin,
		SSORequireSameIP: a.SSORequireSameIP,
		TrustedProxies:   proxies,
		Sessions:         stores.Sessions,
		SSOFlows:         stores.SSOFlows,
		Throttles:        stores.Throttles,
	}
	if a.SSOServer != "" {
		sso, err := newSSO(a)
		if err != nil {
			return nil, fmt.Errorf("the Windows sign-in (auth.sso_server): %w", err)
		}
		set.SSO = auth.NewDashSSO(sso)
	}
	stack.Service = auth.NewService(set)
	stack.People = users
	stack.Resolver = resolver
	log.Info("the sign-in is on", "password", a.PasswordLogin, "windows_sso", a.SSOServer != "", "dash_api_key", a.DashAPIKey != "", "sessions_in_redis", stores.Shared,
		"session_hours", a.SessionHours, "base_path", cfg.Web.BasePath)
	return stack, nil
}

// newDashAPI is the client of the Dash application, which signs with the program key of MailLens when it has one.
func newDashAPI(a config.Auth) *dashapi.Client {
	return dashapi.New(a.DashAPIURL, a.DashAPISalt, 5*time.Second).WithKey(a.DashAPIKey)
}

// newSSO is the client of the Windows sign-on service, with the key of MailLens there.
func newSSO(a config.Auth) (*dashapi.SSOClient, error) {
	return dashapi.NewSSOWithKey(a.SSOServer, a.SSOKey, 10*time.Second)
}
