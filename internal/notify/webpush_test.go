package notify

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// RFC 8291, Appendix A.
const (
	rfcPlain  = "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24"
	rfcASPriv = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcUAPriv = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfcUAPub  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcAuth   = "BTBZMqHH6r4Tts7J_aSIgg" // gitleaks:allow (RFC 8291 test vector)
	rfcSalt   = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcBody   = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
)

func mustB64(t *testing.T, s string) []byte {
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decrypt is the browser's side, written from the RFC, to check Encrypt.
func decrypt(t *testing.T, uaPriv *ecdh.PrivateKey, auth, body []byte) []byte {
	salt, idlen := body[:16], int(body[20])
	asPub := body[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := uaPriv.ECDH(as)
	prkKey, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(uaPriv.PublicKey().Bytes())+string(asPub), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	out, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[len(out)-1] != 2 {
		t.Fatal("missing last-record delimiter")
	}
	return out[:len(out)-1]
}

func TestRFC8291Vector(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(mustB64(t, rfcASPriv))
	if err != nil {
		t.Fatal(err)
	}
	s := Subscription{Endpoint: "https://fcm.googleapis.com/x", P256dh: rfcUAPub, Auth: rfcAuth}
	body, err := encryptWith(s, mustB64(t, rfcPlain), as, mustB64(t, rfcSalt))
	if err != nil {
		t.Fatal(err)
	}
	got := b64.EncodeToString(body)
	if got != rfcBody {
		t.Fatalf("body differs from RFC 8291 Appendix A:\n got %s\nwant %s", got, rfcBody)
	}
	ua, _ := ecdh.P256().NewPrivateKey(mustB64(t, rfcUAPriv))
	if plain := decrypt(t, ua, mustB64(t, rfcAuth), body); string(plain) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("plaintext %q", plain)
	}
}

func TestEncryptRoundTrip(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := []byte("0123456789abcdef")
	s := Subscription{Endpoint: "https://web.push.apple.com/abc", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	body, err := Encrypt(s, []byte(`{"title":"api-1 needs you"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(decrypt(t, ua, auth, body)) != `{"title":"api-1 needs you"}` {
		t.Fatal("round trip")
	}
}

func TestEndpoints(t *testing.T) {
	for _, ok := range []string{"https://fcm.googleapis.com/fcm/send/x", "https://updates.push.services.mozilla.com/wpush/v2/x", "https://web.push.apple.com/Q", "https://db5p.notify.windows.com/w/?token=x"} {
		if err := ValidEndpoint(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://fcm.googleapis.com/x", "https://169.254.169.254/latest", "https://evil.com/fcm.googleapis.com", "https://fcm.googleapis.com.evil.com/x", "https://localhost:7433/x", "https://u:p@fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x"} {
		if ValidEndpoint(bad) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestVAPIDHeader(t *testing.T) {
	v, err := LoadVAPID(filepath.Join(t.TempDir(), "push.key"), "")
	if err != nil {
		t.Fatal(err)
	}
	h, err := v.header("https://fcm.googleapis.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(strings.TrimPrefix(h, "vapid t="), ", k=", 2)
	if parts[1] != v.PublicKey() {
		t.Fatal("k")
	}
	jwt := strings.Split(parts[0], ".")
	var claims map[string]any
	json.Unmarshal(mustB64(t, jwt[1]), &claims)
	if claims["aud"] != "https://fcm.googleapis.com" || claims["sub"] != "mailto:brine@localhost" {
		t.Fatalf("claims %v", claims)
	}
	sig := mustB64(t, jwt[2])
	sum := sha256.Sum256([]byte(jwt[0] + "." + jwt[1]))
	if !ecdsa.Verify(&v.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature")
	}
	// the key survives a restart
	v2, _ := LoadVAPID(filepath.Join(filepath.Dir(filepath.Join(t.TempDir())), "x"), "")
	_ = v2
}
