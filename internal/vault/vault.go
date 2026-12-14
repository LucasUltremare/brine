// Package vault encrypts Brine's secrets (tunnel tokens now; CLI tokens in
// Phase 3.5) with AES-256-GCM. Each value is bound to its name as additional
// data, so a ciphertext cannot be moved to another slot. The master key lives
// in the OS keychain (macOS Keychain via `security`, Linux Secret Service via
// `secret-tool`); without one it falls back to a 0600 key file and says so.
package vault

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

const keyVersion = 1

// Service is the keychain service name.
const Service = "dev.saltbe.brine"

// Vault seals and opens named secrets.
type Vault struct {
	st   *store.Store
	aead cipher.AEAD
	// Where tells where the master key lives: "keychain", "secret-service" or "file".
	Where string
}

// KeySource picks where the master key is kept.
type KeySource struct {
	// Mode is "auto" (keychain if available, else file), "system" or "file".
	Mode string
	// Account names this Brine instance in the keychain (its instance id).
	Account string
	// File is the fallback key file.
	File string
}

// Open loads or creates the master key and returns the vault.
func Open(ctx context.Context, st *store.Store, ks KeySource) (*Vault, error) {
	key, where, err := loadKey(ctx, ks)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{st: st, aead: aead, Where: where}, nil
}

func aad(name string) []byte { return []byte("brine/v1/" + name) }

// Put encrypts and stores a secret.
func (v *Vault) Put(ctx context.Context, name string, plaintext []byte) error {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	ct := v.aead.Seal(nil, nonce, plaintext, aad(name))
	return v.st.PutSecret(ctx, store.SealedSecret{Name: name, KeyVersion: keyVersion, Nonce: nonce, Ciphertext: ct, UpdatedAt: time.Now()})
}

// Get decrypts a secret. It returns store.ErrNotFound when there is none.
func (v *Vault) Get(ctx context.Context, name string) ([]byte, error) {
	x, err := v.st.Secret(ctx, name)
	if err != nil {
		return nil, err
	}
	if x.KeyVersion != keyVersion {
		return nil, fmt.Errorf("secret %s: unknown key version %d", name, x.KeyVersion)
	}
	pt, err := v.aead.Open(nil, x.Nonce, x.Ciphertext, aad(name))
	if err != nil {
		return nil, fmt.Errorf("secret %s cannot be decrypted (was the master key replaced?)", name)
	}
	return pt, nil
}

// Has reports whether a secret is stored, without decrypting it.
func (v *Vault) Has(ctx context.Context, name string) bool {
	_, err := v.st.Secret(ctx, name)
	return err == nil
}

// Delete forgets a secret.
func (v *Vault) Delete(ctx context.Context, name string) error { return v.st.DeleteSecret(ctx, name) }

// Values returns the plaintext of every secret that opens, for the
// redactor (internal/redact), which keeps them in memory only.
func (v *Vault) Values(ctx context.Context) []string {
	names, err := v.st.SecretNames(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if b, err := v.Get(ctx, n); err == nil && len(b) > 0 {
			out = append(out, string(b))
		}
	}
	return out
}

// ---------- master key ----------

func newKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

func loadKey(ctx context.Context, ks KeySource) ([]byte, string, error) {
	mode := ks.Mode
	if mode == "" {
		mode = "auto"
	}
	if mode != "file" {
		if kc := systemKeychain(); kc != nil {
			key, err := kc.load(ctx, ks.Account)
			if err == nil {
				return key, kc.name, nil
			}
			if mode == "system" {
				return nil, "", fmt.Errorf("%s: %w", kc.name, err)
			}
		} else if mode == "system" {
			return nil, "", errors.New("no system keychain on this machine")
		}
	}
	key, err := loadKeyFile(ks.File)
	return key, "file", err
}

func loadKeyFile(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		k, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(k) == 32 {
			return k, nil
		}
		return nil, fmt.Errorf("vault key file %s is damaged", path)
	}
	k := newKey()
	// O_EXCL: never overwrite a key that appeared meanwhile.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.WriteString(hex.EncodeToString(k) + "\n"); err != nil {
		return nil, err
	}
	return k, f.Sync()
}

type keychain struct {
	name string
	get  func(ctx context.Context, account string) ([]byte, error)
	set  func(ctx context.Context, account string, hexKey string) error
}

// load reads the key, creating it on first use.
func (k *keychain) load(ctx context.Context, account string) ([]byte, error) {
	if b, err := k.get(ctx, account); err == nil {
		key, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(key) == 32 {
			return key, nil
		}
		return nil, errors.New("the stored Brine key is damaged")
	}
	key := newKey()
	if err := k.set(ctx, account, hex.EncodeToString(key)); err != nil {
		return nil, err
	}
	// Read back: a keychain that accepts writes but cannot return them is unusable.
	if b, err := k.get(ctx, account); err != nil || strings.TrimSpace(string(b)) != hex.EncodeToString(key) {
		return nil, errors.New("the keychain did not keep the key")
	}
	return key, nil
}

func systemKeychain() *keychain {
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("security"); err != nil {
			return nil
		}
		return &keychain{
			name: "keychain",
			get: func(ctx context.Context, account string) ([]byte, error) {
				return exec.CommandContext(ctx, "security", "find-generic-password", "-s", Service, "-a", account, "-w").Output()
			},
			set: func(ctx context.Context, account, hexKey string) error {
				// The key goes through stdin (security -i), never argv.
				cmd := exec.CommandContext(ctx, "security", "-i")
				cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -l Brine -w %s\n", Service, account, hexKey))
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				if err := cmd.Run(); err != nil {
					return fmt.Errorf("security: %v %s", err, strings.TrimSpace(stderr.String()))
				}
				return nil
			},
		}
	case "linux":
		if _, err := exec.LookPath("secret-tool"); err != nil {
			return nil
		}
		return &keychain{
			name: "secret-service",
			get: func(ctx context.Context, account string) ([]byte, error) {
				return exec.CommandContext(ctx, "secret-tool", "lookup", "service", Service, "account", account).Output()
			},
			set: func(ctx context.Context, account, hexKey string) error {
				cmd := exec.CommandContext(ctx, "secret-tool", "store", "--label=Brine", "service", Service, "account", account)
				cmd.Stdin = strings.NewReader(hexKey)
				return cmd.Run()
			},
		}
	}
	return nil
}
