// Package dashapi is the client of the Dash application: it checks an account and its password, and finds the person
// behind an account or an employee code. The passwords and the accounts stay where they are, maillens keeps no copy and
// never reads the password column of the account table.
package dashapi

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- the Python API defines this request signature (md5 of salt and hour); it is not a password hash
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Errors returned by the client.
var (
	ErrUnauthorized   = errors.New("dash api rejected the request signature")
	ErrNotAllowed     = errors.New("user is unknown or deactivated")
	ErrBadCredentials = errors.New("account or password is wrong, or the account is deactivated")
	// ErrFunctionUnknown means the backend answered 204, which is what /user answers to a function it does not have:
	// it is older than maillens, or it is not the backend that was meant.
	ErrFunctionUnknown = errors.New("dash api does not know this function")
)

// Profile is the answer of the hc_user_processes function: who the account belongs to.
type Profile struct {
	Name   string `json:"name"`
	EECode string `json:"ee_code"`
}

// Client calls the Python API.
type Client struct {
	base string
	root string // base without credentials, for logs and messages
	salt string
	key  string // the program key of MailLens (auth.dash_api_key); empty signs with the salt
	hc   *http.Client
	now  func() time.Time
}

// New returns a client. baseURL is the API root including /api, for example http://localhost/api.
func New(baseURL, salt string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	base := strings.TrimRight(baseURL, "/")
	return &Client{base: base, root: withoutCredentials(base), salt: salt, hc: &http.Client{Timeout: timeout, CheckRedirect: noRedirect}, now: time.Now}
}

// WithKey has the requests signed with a program key (auth.dash_api_key) in place of the salt: a key of a permission group
// whose grant allows the route user, which the API takes since its version 0.5.0. An empty key changes nothing. It returns the
// client.
func (c *Client) WithKey(key string) *Client {
	c.key = strings.TrimSpace(key)
	return c
}

// noRedirect makes a client hand back a redirect as the answer it is. The default follows up to ten of them, and after a
// 307 or 308 it repeats the POST with its body: the account and the password a person typed would be sent on to
// wherever the answer points. They belong to the Dash application and to nobody else, so a redirect is an error that
// says where to point the setting instead.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Root is the API root this client asks, as it may be written to a log. It tells which backend answered: a development
// machine whose settings point at production reaches a backend that is older than the code that asks it.
func (c *Client) Root() string { return c.root }

func withoutCredentials(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(address that cannot be read)"
	}
	u.User = nil
	return u.String()
}

// Signature returns the Authorization value the Python endpoint expects: md5("<salt>_<yymmddHH>") with the
// local time of the server (the Python code uses the naive local time as well).
func Signature(salt string, t time.Time) string {
	sum := md5.Sum([]byte(salt + "_" + t.Format("06010215"))) // #nosec G401
	return hex.EncodeToString(sum[:])
}

// HCProfile returns the display name and the employee code of an active account. The user is an employee code, a
// name or an e-mail address; the backend answers 202 for an unknown or deactivated one.
func (c *Client) HCProfile(ctx context.Context, user string) (Profile, error) {
	var p Profile
	err := withRetry(ctx, func() (bool, error) {
		status, raw, retry, err := c.post(ctx, map[string]string{"func": "hc_user_processes", "user": user})
		if err != nil {
			return retry, err
		}
		switch status {
		case http.StatusOK:
			if err := json.Unmarshal(raw, &p); err != nil {
				return false, fmt.Errorf("dash api answer is not valid JSON: %w", err)
			}
			return false, nil
		case http.StatusAccepted:
			return false, ErrNotAllowed
		default:
			return c.refusal(status, raw)
		}
	})
	return p, err
}

// VerifyUser checks an account and its password with the backend (func verify_user): nil when they are right and
// the account is active. The backend answers 202 for an unknown account, a wrong password and a deactivated
// account alike, so ErrBadCredentials does not tell which one it was. The user is an employee code, a name or an
// e-mail address. Neither the user nor the password is logged here or kept.
func (c *Client) VerifyUser(ctx context.Context, user, password string) error {
	return withRetry(ctx, func() (bool, error) {
		status, raw, retry, err := c.post(ctx, map[string]string{"func": "verify_user", "user": user, "password": password})
		if err != nil {
			return retry, err
		}
		switch status {
		case http.StatusOK:
			return false, nil
		case http.StatusAccepted:
			return false, ErrBadCredentials
		default:
			return c.refusal(status, raw)
		}
	})
}

// Check finds out whether this host can use the backend, with a question that reads and changes nothing: the function
// hc_user_processes without a user. A backend that can be reached, accepts the signature of this host and has the
// function answers 202 ("user is unknown or deactivated"), which is the expected answer here and counts as success.
// The failures are the ones people would meet: ErrUnauthorized (auth.dash_api_key is refused, or auth.dash_api_salt or the clock of the two hosts differ),
// ErrFunctionUnknown (an older backend, or not the one that was meant) and an address that cannot be reached.
func (c *Client) Check(ctx context.Context) error {
	return withRetry(ctx, func() (bool, error) {
		status, raw, retry, err := c.post(ctx, map[string]string{"func": "hc_user_processes"})
		if err != nil {
			return retry, err
		}
		switch status {
		case http.StatusOK, http.StatusAccepted:
			return false, nil
		default:
			return c.refusal(status, raw)
		}
	})
}

// withRetry runs one request of the API. The second attempt covers a signature that expired at the hour change or
// a burst limit; a definite answer is never repeated.
func withRetry(ctx context.Context, attempt func() (retry bool, err error)) error {
	var lastErr error
	for i := 0; i < 2; i++ {
		retry, err := attempt()
		if err == nil {
			return nil
		}
		lastErr = err
		if !retry {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return lastErr
}

// post sends one JSON request to /user/hc_scan. retry is true for a failure that may be gone a moment later.
func (c *Client) post(ctx context.Context, payload map[string]string) (status int, raw []byte, retry bool, err error) {
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/user/hc_scan", bytes.NewReader(body))
	if err != nil {
		return 0, nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	} else {
		req.Header.Set("Authorization", Signature(c.salt, c.now()))
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, true, fmt.Errorf("dash api request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil { // the answer broke off: that may be gone a moment later, and it is not an answer
		return 0, nil, true, fmt.Errorf("dash api answer could not be read: %w", err)
	}
	return resp.StatusCode, raw, false, nil
}

// refusal maps a status that is neither success nor the definite "no" of the function to an error. raw is the answer. A refused
// key does not get right by asking again, as a signature does whose hour has changed.
func (c *Client) refusal(status int, raw []byte) (bool, error) {
	if c.key != "" {
		switch {
		case status == http.StatusUnauthorized:
			return false, fmt.Errorf("%w: %s does not know auth.dash_api_key: it is wrong or ended, or that API is older than 0.5.0 or reads no keys", ErrUnauthorized, c.root)
		case status == http.StatusForbidden && keyForbidden(raw):
			return false, fmt.Errorf("%w: %s: the permission group of auth.dash_api_key is not granted the route user", ErrUnauthorized, c.root)
		case status == http.StatusServiceUnavailable:
			return false, fmt.Errorf("dash api %s cannot read its program keys yet (status 503)", c.root)
		}
	}
	switch status {
	case http.StatusUnauthorized:
		return true, fmt.Errorf("%w: %s", ErrUnauthorized, c.root)
	case http.StatusForbidden: // "Too many requests": the endpoint refuses calls closer than 10 ms
		return true, fmt.Errorf("dash api %s is rate limiting this host (status 403)", c.root)
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return false, fmt.Errorf("dash api %s answered with a redirect (status %d). It is not followed, because the password would go with it: set auth.dash_api_url to the address it points to", c.root, status)
	case http.StatusNoContent:
		return false, fmt.Errorf("%w: %s answered status 204; it is older than maillens or is not the backend that was meant (check auth.dash_api_url)", ErrFunctionUnknown, c.root)
	default:
		return false, fmt.Errorf("dash api %s answered status %d", c.root, status)
	}
}

// keyForbidden reports whether a 403 is the refusal of a program key, {"Authorization": "Forbidden"}, and not the rate limit,
// {"Response": "Too many requests"}.
func keyForbidden(raw []byte) bool {
	var answer struct {
		Authorization string `json:"Authorization"`
	}
	return json.Unmarshal(raw, &answer) == nil && answer.Authorization == "Forbidden"
}
