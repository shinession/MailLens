package dashapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Errors of the single sign-on side.
var (
	// ErrSSOPending means the sign-on service has not recorded anything for the token (yet).
	ErrSSOPending = errors.New("single sign-on has not answered yet")
	// ErrSSOUnreadable means the answer is not the result of the sign-on service.
	ErrSSOUnreadable = errors.New("the single sign-on result cannot be read")
	// ErrSSOUnavailable means the sign-on side could not be asked.
	ErrSSOUnavailable = errors.New("the single sign-on service cannot be reached")
)

// SSOResult is what the Windows single sign-on service recorded for one login token, after the browser that opened
// its page was identified by its Windows account.
type SSOResult struct {
	// Status is "ok" when the Windows user was identified, "no_user" when the browser sent none.
	Status string
	// ECode is the employee code, the part of the Windows account name after the domain.
	ECode string
	// WindowsUser is the account as Windows names it (DOMAIN\user). It is for the log only.
	WindowsUser string
	// IP is the address of the browser as the sign-on service saw it.
	IP string
	// At is when the service recorded the result; zero when it did not say.
	At time.Time
}

var ssoToken = regexp.MustCompile(`^[a-z0-9]{16,40}$`) // the shape the Python function accepts

const maxSSOText = 254 // runes of a text the sign-on service stored

// SSOClient reads sign-on results from the sign-on service (route /sso/api/result, version 0.1.3 or later) with the key of
// MailLens there. Reading a result deletes it there: a result can be used once. The way through the Dash application
// (/api/sso_result, signed with api.salt_2) has ended in version 0.5.2 of its API.
type SSOClient struct {
	origin string // http://host[:port]
	key    string // the key of MailLens at the sign-on service
	hc     *http.Client
}

var keyText = regexp.MustCompile(`^[!-~]{16,200}$`) // printable ASCII without spaces, so it fits a header

// NewSSOWithKey returns a client that reads the results from the sign-on service with a key of this program.
func NewSSOWithKey(host, key string, timeout time.Duration) (*SSOClient, error) {
	origin, err := SSOOrigin(host)
	if err != nil {
		return nil, err
	}
	if key = strings.TrimSpace(key); !keyText.MatchString(key) {
		return nil, errors.New("auth.sso_key is empty or has characters that no key has")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &SSOClient{origin: origin, key: key, hc: &http.Client{Timeout: timeout, CheckRedirect: noRedirect}}, nil
}

// SSOOrigin turns the sso_server setting into scheme://host[:port]. The scheme defaults to http.
func SSOOrigin(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errors.New("the sign-on server is empty")
	}
	if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the sign-on server %q is not a host name, host:port or http(s)://host[:port]", host)
	}
	return u.Scheme + "://" + u.Host, nil
}

// LoginURL is the page of the sign-on service the browser opens for a token.
func (c *SSOClient) LoginURL(token string) string {
	return c.origin + "/sso/api/login?token=" + url.QueryEscape(token)
}

// Result asks for the result of a token. It returns ErrSSOPending while there is none, ErrSSOUnreadable when the
// answer is not a result, and ErrSSOUnavailable when the service cannot be asked.
func (c *SSOClient) Result(ctx context.Context, token string) (SSOResult, error) {
	if !ssoToken.MatchString(token) {
		return SSOResult{}, fmt.Errorf("%w: the token has the wrong shape", ErrSSOUnreadable)
	}
	var out SSOResult
	err := withRetry(ctx, func() (bool, error) {
		res, retry, err := c.resultOnce(ctx, token)
		out = res
		return retry, err
	})
	return out, err
}

// request is the question for the result of a token.
func (c *SSOClient) request(ctx context.Context, token string) (*http.Request, error) {
	body, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/sso/api/result", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	return req, nil
}

func (c *SSOClient) resultOnce(ctx context.Context, token string) (SSOResult, bool, error) {
	req, err := c.request(ctx, token)
	if err != nil {
		return SSOResult{}, false, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return SSOResult{}, true, fmt.Errorf("%w: %v", ErrSSOUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	if err != nil {
		return SSOResult{}, true, fmt.Errorf("%w: %v", ErrSSOUnavailable, err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized: // a key does not get right by asking again
		return SSOResult{}, false, fmt.Errorf("%w: the sign-on service does not know the key of this program (auth.sso_key)", ErrSSOUnavailable)
	case http.StatusForbidden:
		return SSOResult{}, true, fmt.Errorf("%w: the sign-on endpoint is rate limiting this host", ErrSSOUnavailable)
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return SSOResult{}, false, fmt.Errorf("%w: the sign-on endpoint answered with a redirect (status %d), which is not followed: set auth.sso_server to the address it points to", ErrSSOUnavailable, resp.StatusCode)
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return SSOResult{}, false, fmt.Errorf("%w: the sign-on service gives out no results (it needs version 0.1.3 or later), status %d", ErrSSOUnavailable, resp.StatusCode)
	default:
		return SSOResult{}, resp.StatusCode >= 500, fmt.Errorf("%w: the sign-on endpoint answered status %d", ErrSSOUnavailable, resp.StatusCode)
	}
	if len(raw) > 64<<10 {
		return SSOResult{}, false, fmt.Errorf("%w: the answer is too large", ErrSSOUnreadable)
	}
	res, err := parseSSOResult(raw)
	return res, false, err
}

// parseSSOResult reads an answer of the sign-on service, which is JSON.
func parseSSOResult(raw []byte) (SSOResult, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return SSOResult{}, fmt.Errorf("%w: %v", ErrSSOUnreadable, err)
	}
	d, ok := v.(map[string]any)
	if !ok {
		return SSOResult{}, fmt.Errorf("%w: the result is not a dict", ErrSSOUnreadable)
	}
	var res SSOResult
	for key, dst := range map[string]*string{"status": &res.Status, "ee_code": &res.ECode, "windows_user": &res.WindowsUser, "ip": &res.IP} {
		val, present := d[key]
		if !present || val == nil {
			continue
		}
		text, ok := val.(string)
		if !ok || !plainText(text) {
			return SSOResult{}, fmt.Errorf("%w: %s is not a plain text", ErrSSOUnreadable, key)
		}
		*dst = strings.TrimSpace(text)
	}
	if res.Status == "" {
		return SSOResult{}, fmt.Errorf("%w: the result has no status", ErrSSOUnreadable)
	}
	if ts, present := d["ts"]; present && ts != nil {
		sec, ok := ts.(float64)
		if !ok || sec < 0 || sec > 253402300799 {
			return SSOResult{}, fmt.Errorf("%w: ts is not a time", ErrSSOUnreadable)
		}
		whole, frac := math.Modf(sec)
		res.At = time.Unix(int64(whole), int64(frac*1e9)).UTC()
	}
	if res.Status == "pending" {
		return SSOResult{}, ErrSSOPending
	}
	return res, nil
}

// plainText reports whether a text is short, valid UTF-8 and free of control characters.
func plainText(s string) bool {
	if len(s) > 4*maxSSOText || utf8.RuneCountInString(s) > maxSSOText || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
