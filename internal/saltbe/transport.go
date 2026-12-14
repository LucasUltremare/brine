package saltbe

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// defaultTimeout bounds each call to the service, from dial to the end
	// of the body.
	defaultTimeout = 20 * time.Second
	// maxResponse bounds every answer: discovery, JWKS, token, userinfo,
	// revocation and errors.
	maxResponse = 64 << 10
)

// Errors of the connection to the service.
var (
	ErrRedirect    = errors.New("saltbe: the service answered with a redirect; Brine does not follow redirects")
	ErrTooLarge    = errors.New("saltbe: the answer is too large")
	errNotOnIssuer = errors.New("saltbe: refusing to send a token to a host other than the issuer")
)

// client is the one HTTP client used for the service. TLS 1.2 at least,
// with the normal certificate and hostname checks (InsecureSkipVerify is
// never set, and nothing can turn the checks off), no redirects, and
// timeouts on the dial, the handshake, the headers and the whole call.
func (a *Account) client() *http.Client {
	a.httpOnce.Do(func() {
		timeout := a.timeout
		if timeout <= 0 {
			timeout = defaultTimeout
		}
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: a.roots},
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: timeout,
			ExpectContinueTimeout: time.Second,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          4,
			IdleConnTimeout:       90 * time.Second,
		}
		a.httpc = &http.Client{
			Transport: tr,
			Timeout:   timeout,
			// No redirect is followed, on any endpoint: a redirect could leave
			// https or the issuer's host, taking a code or a token with it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRedirect },
		}
	})
	return a.httpc
}

// do sends a request; a redirect answer is an error.
func (a *Account) do(req *http.Request) (*http.Response, error) {
	resp, err := a.client().Do(req)
	if errors.Is(err, ErrRedirect) {
		return nil, ErrRedirect
	}
	return resp, err
}

// readJSON reads at most maxResponse bytes of a JSON answer.
func readJSON(resp *http.Response, v any) error {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(b) > maxResponse {
		return ErrTooLarge
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return ErrRedirect
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
			Desc  string `json:"error_description"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error != "" {
			return &oauthError{Code: e.Error, Desc: e.Desc}
		}
		return fmt.Errorf("saltbe answered %s", resp.Status)
	}
	if v == nil {
		return nil
	}
	return json.Unmarshal(b, v)
}

// oauthError is an error answer of the token or revocation endpoint.
type oauthError struct{ Code, Desc string }

func (e *oauthError) Error() string { return strings.TrimSpace("saltbe: " + e.Code + " " + e.Desc) }
