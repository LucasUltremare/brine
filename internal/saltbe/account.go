// Package saltbe is the optional Saltbe account. Brine never needs it on your
// own computer: it is only for Brine Cloud and Team (Phase 6, decision R19).
// Accounts live in Saltbe Core's auth service (Better Auth with its OAuth 2 /
// OIDC provider); Brine is a public client that signs in with the browser,
// PKCE (S256) and a redirect back to its own loopback address.
//
// The service is reached only when the owner turns this on and signs in.
// Nothing about sessions, projects or devices is ever sent.
package saltbe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Endpoint paths of Better Auth's OIDC provider plugin.
const (
	AuthorizePath = "/api/auth/oauth2/authorize"
	TokenPath     = "/api/auth/oauth2/token"
	UserinfoPath  = "/api/auth/oauth2/userinfo"
)

// ClientID is Brine's public client id at Saltbe (no secret: PKCE instead).
const ClientID = "brine"

// Profile is what Brine keeps about the signed-in account.
type Profile struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	// Plan is "free", "cloud", "cloud_pro" or "team" (as Saltbe reports it).
	Plan     string    `json:"plan"`
	SignedIn time.Time `json:"signed_in"`
}

// Secrets stores the tokens (the vault).
type Secrets interface {
	Put(ctx context.Context, name string, plaintext []byte) error
	Delete(ctx context.Context, name string) error
}

// Settings stores the profile (plain settings; no secrets).
type Settings interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

const (
	secretTokens = "saltbe.tokens"
	settingKey   = "saltbe.profile"
	stateTTL     = 10 * time.Minute
)

// Errors.
var (
	ErrOff      = errors.New("the Saltbe account is turned off on this Brine")
	ErrBadState = errors.New("this sign-in link expired or was already used; start again")
)

// Account signs in and out. Safe for concurrent use.
type Account struct {
	// Issuer is Saltbe's auth service (BRINE_SALTBE_URL). Empty or "off": no
	// account; this is the default until Saltbe Core's auth service ships.
	Issuer   string
	Secrets  Secrets
	Settings Settings
	HTTP     *http.Client

	mu      sync.Mutex
	pending map[string]pending
}

type pending struct {
	verifier, redirect string
	exp                time.Time
}

// Enabled reports whether an account service is configured.
func (a *Account) Enabled() bool {
	return a != nil && a.Issuer != "" && a.Issuer != "off" && ValidIssuer(a.Issuer) == nil
}

// ValidIssuer accepts https URLs, and http only on a loopback host (tests and
// local development of Saltbe Core).
func ValidIssuer(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("saltbe: %q is not an issuer URL", s)
	}
	if u.Scheme == "https" {
		return nil
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme == "http" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil
	}
	return fmt.Errorf("saltbe: the issuer must use https")
}

func (a *Account) base() string { return strings.TrimRight(a.Issuer, "/") }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Begin starts a sign-in and returns the URL to open in the browser.
// redirect must be Brine's own loopback callback.
func (a *Account) Begin(redirect string) (string, error) {
	if !a.Enabled() {
		return "", ErrOff
	}
	ru, err := url.Parse(redirect)
	if err != nil || ru.Scheme != "http" || net.ParseIP(ru.Hostname()) == nil || !net.ParseIP(ru.Hostname()).IsLoopback() {
		return "", fmt.Errorf("saltbe: the redirect must be a loopback address")
	}
	state, verifier := random(24), random(48)
	sum := sha256.Sum256([]byte(verifier))
	a.mu.Lock()
	if a.pending == nil {
		a.pending = map[string]pending{}
	}
	now := time.Now()
	for k, p := range a.pending {
		if now.After(p.exp) {
			delete(a.pending, k)
		}
	}
	if len(a.pending) >= 20 {
		a.mu.Unlock()
		return "", errors.New("saltbe: too many sign-ins in progress")
	}
	a.pending[state] = pending{verifier: verifier, redirect: redirect, exp: now.Add(stateTTL)}
	a.mu.Unlock()
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {ClientID},
		"redirect_uri":          {redirect},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	return a.base() + AuthorizePath + "?" + q.Encode(), nil
}

type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func (a *Account) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func readJSON(resp *http.Response, v any) error {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
			Desc  string `json:"error_description"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error != "" {
			return fmt.Errorf("saltbe: %s %s", e.Error, e.Desc)
		}
		return fmt.Errorf("saltbe answered %s", resp.Status)
	}
	return json.Unmarshal(b, v)
}

// Finish completes a sign-in with the code from the redirect, stores the
// tokens in the vault and returns the profile.
func (a *Account) Finish(ctx context.Context, state, code string) (Profile, error) {
	if !a.Enabled() {
		return Profile{}, ErrOff
	}
	a.mu.Lock()
	p, ok := a.pending[state]
	delete(a.pending, state) // single use, even when it fails
	a.mu.Unlock()
	if !ok || time.Now().After(p.exp) || code == "" {
		return Profile{}, ErrBadState
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.redirect},
		"client_id":     {ClientID},
		"code_verifier": {p.verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base()+TokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client().Do(req)
	if err != nil {
		return Profile{}, err
	}
	var t tokens
	if err := readJSON(resp, &t); err != nil {
		return Profile{}, err
	}
	if t.AccessToken == "" || !strings.EqualFold(t.TokenType, "bearer") {
		return Profile{}, errors.New("saltbe: no access token in the answer")
	}
	prof, err := a.userinfo(ctx, t.AccessToken)
	if err != nil {
		return Profile{}, err
	}
	raw, _ := json.Marshal(t)
	if err := a.Secrets.Put(ctx, secretTokens, raw); err != nil {
		return Profile{}, err
	}
	prof.SignedIn = time.Now().UTC()
	pj, _ := json.Marshal(prof)
	if err := a.Settings.SetSetting(ctx, settingKey, string(pj)); err != nil {
		return Profile{}, err
	}
	return prof, nil
}

func (a *Account) userinfo(ctx context.Context, access string) (Profile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base()+UserinfoPath, nil)
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	resp, err := a.client().Do(req)
	if err != nil {
		return Profile{}, err
	}
	var u struct {
		Email string `json:"email"`
		Name  string `json:"name"`
		Plan  string `json:"saltbe_plan"`
	}
	if err := readJSON(resp, &u); err != nil {
		return Profile{}, err
	}
	if u.Email == "" {
		return Profile{}, errors.New("saltbe: the account has no email")
	}
	if u.Plan == "" {
		u.Plan = "free"
	}
	return Profile{Email: u.Email, Name: u.Name, Plan: u.Plan}, nil
}

// Profile returns the signed-in account, if any.
func (a *Account) Profile(ctx context.Context) (Profile, bool) {
	if a == nil || a.Settings == nil {
		return Profile{}, false
	}
	v, ok, err := a.Settings.Setting(ctx, settingKey)
	if err != nil || !ok || v == "" {
		return Profile{}, false
	}
	var p Profile
	if json.Unmarshal([]byte(v), &p) != nil || p.Email == "" {
		return Profile{}, false
	}
	return p, true
}

// SignOut forgets the account on this Brine (tokens and profile).
func (a *Account) SignOut(ctx context.Context) error {
	if a == nil || a.Settings == nil {
		return nil
	}
	if a.Secrets != nil {
		_ = a.Secrets.Delete(ctx, secretTokens)
	}
	return a.Settings.SetSetting(ctx, settingKey, "")
}
