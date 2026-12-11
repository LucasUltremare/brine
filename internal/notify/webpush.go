// Package notify sends Web Push notifications (RFC 8030) to the phones and
// browsers the user turned them on for. Payloads are encrypted end to end
// (RFC 8291, aes128gcm) and signed with Brine's own VAPID key (RFC 8292),
// so the push service (Apple, Google, Mozilla) sees only ciphertext. The
// content is minimal: a session name and what it needs, never terminal output.
package notify

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

// VAPID is the server's signing key.
type VAPID struct {
	key *ecdsa.PrivateKey
	// Subject is the contact the push services see (mailto: or https:).
	Subject string
}

// LoadVAPID reads (or creates) the key file.
func LoadVAPID(path, subject string) (*VAPID, error) {
	if subject == "" {
		subject = "mailto:brine@localhost"
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return nil, err
		}
		return &VAPID{key: k, Subject: subject}, nil
	} else if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("%s: not PEM", path)
	}
	k, err := x509.ParseECPrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	return &VAPID{key: k, Subject: subject}, nil
}

func (v *VAPID) publicBytes() []byte {
	pk, _ := v.key.PublicKey.ECDH()
	return pk.Bytes()
}

// PublicKey is the applicationServerKey browsers subscribe with.
func (v *VAPID) PublicKey() string { return b64.EncodeToString(v.publicBytes()) }

// header returns the Authorization value for one push service origin.
func (v *VAPID) header(aud string, now time.Time) (string, error) {
	h := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": aud, "exp": now.Add(12 * time.Hour).Unix(), "sub": v.Subject})
	signing := h + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + v.PublicKey(), nil
}

// Subscription is what the browser's PushManager returns.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// pushHosts are the push services Brine will post to (anything else would
// let a paired device make the daemon call arbitrary URLs).
var pushHosts = []string{
	"fcm.googleapis.com", "android.googleapis.com",
	".push.services.mozilla.com",
	".push.apple.com",
	".notify.windows.com",
}

// ValidEndpoint checks a subscription's endpoint.
func ValidEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return errors.New("push endpoint must be an https URL of a known push service")
	}
	h := strings.ToLower(u.Hostname())
	for _, p := range pushHosts {
		if h == p || (strings.HasPrefix(p, ".") && strings.HasSuffix(h, p)) {
			return nil
		}
	}
	return fmt.Errorf("unknown push service %q", h)
}

func decodeKey(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if b, err := b64.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// Validate checks the subscription's keys.
func (s Subscription) Validate() error {
	if err := ValidEndpoint(s.Endpoint); err != nil {
		return err
	}
	p, err := decodeKey(s.P256dh)
	if err != nil {
		return errors.New("bad p256dh key")
	}
	if _, err := ecdh.P256().NewPublicKey(p); err != nil {
		return errors.New("bad p256dh key")
	}
	a, err := decodeKey(s.Auth)
	if err != nil || len(a) != 16 {
		return errors.New("bad auth secret")
	}
	return nil
}

func hmacExpand(prk []byte, info string, extra []byte, n int) []byte {
	out, _ := hkdf.Expand(sha256.New, prk, info+string(extra), n)
	return out
}

// Encrypt makes an aes128gcm body for one subscription (RFC 8291).
func Encrypt(s Subscription, plaintext []byte) ([]byte, error) {
	return encrypt(s, plaintext, rand.Reader)
}

func encrypt(s Subscription, plaintext []byte, rnd io.Reader) ([]byte, error) {
	as, err := ecdh.P256().GenerateKey(rnd)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rnd, salt); err != nil {
		return nil, err
	}
	return encryptWith(s, plaintext, as, salt)
}

func encryptWith(s Subscription, plaintext []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	uaPub, err := decodeKey(s.P256dh)
	if err != nil {
		return nil, err
	}
	authSecret, err := decodeKey(s.Auth)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	// IKM = HKDF(auth_secret, ecdh_secret, "WebPush: info" || 0 || ua_public || as_public, 32)
	prkKey, _ := hkdf.Extract(sha256.New, shared, authSecret)
	ikm := hmacExpand(prkKey, "WebPush: info\x00", append(append([]byte{}, uaPub...), asPub...), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek := hmacExpand(prk, "Content-Encoding: aes128gcm\x00", nil, 16)
	nonce := hmacExpand(prk, "Content-Encoding: nonce\x00", nil, 12)

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	padded := append(append([]byte{}, plaintext...), 0x02) // last (only) record
	var body bytes.Buffer
	body.Write(salt)
	_ = binary.Write(&body, binary.BigEndian, uint32(4096))
	body.WriteByte(byte(len(asPub)))
	body.Write(asPub)
	body.Write(gcm.Seal(nil, nonce, padded, nil))
	return body.Bytes(), nil
}

// ErrGone means the subscription no longer exists and should be forgotten.
var ErrGone = errors.New("push subscription expired")

// Sender posts notifications.
type Sender struct {
	VAPID  *VAPID
	Client *http.Client
}

// Send delivers one message. TTL is how long the push service keeps it.
func (p *Sender) Send(ctx context.Context, s Subscription, msg Message, ttl time.Duration) error {
	if err := s.Validate(); err != nil {
		return err
	}
	plain, _ := json.Marshal(msg)
	body, err := Encrypt(s, plain)
	if err != nil {
		return err
	}
	u, _ := url.Parse(s.Endpoint)
	auth, err := p.VAPID.header(u.Scheme+"://"+u.Host, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(int(ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	if msg.Tag != "" {
		req.Header.Set("Topic", topic(msg.Tag)) // a newer message replaces an undelivered one
	}
	req.Header.Set("Authorization", auth)
	c := p.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service answered %s", resp.Status)
	}
	return nil
}

// topic turns a tag into a Topic header value (≤32 URL-safe base64 chars).
func topic(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return b64.EncodeToString(sum[:])[:32]
}

// Message is the (encrypted) payload the service worker shows.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag,omitempty"`
}
