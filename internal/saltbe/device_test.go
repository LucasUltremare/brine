package saltbe

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type deviceResult struct {
	p   Profile
	err error
}

func startDevice(t *testing.T, a *Account) (DeviceCode, chan deviceResult) {
	t.Helper()
	a.pollEvery = 5 * time.Millisecond
	ch := make(chan deviceResult, 2)
	d, err := a.BeginDevice(ctx, func(p Profile, err error) { ch <- deviceResult{p, err} })
	if err != nil {
		t.Fatal(err)
	}
	return d, ch
}

func wait(t *testing.T, ch chan deviceResult) deviceResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the sign-in never ended")
		return deviceResult{}
	}
}

func TestDeviceSignIn(t *testing.T) {
	f, m := newFakeAuth(t), newMem()
	a := f.account(m)
	// Pending, too fast and a bad gateway on the way: none ends it.
	f.set(func(f *fakeAuth) {
		f.device = []string{"authorization_pending", "slow_down", "down", "authorization_pending", "ok"}
	})
	d, ch := startDevice(t, a)
	if d.UserCode != "BCDF-GHJK" || d.URL != f.srv.URL+"/go?code=BCDF-GHJK" || time.Until(d.ExpiresAt) < 9*time.Minute {
		t.Fatalf("code: %+v", d)
	}
	if got, ok := a.Device(); !ok || got != d {
		t.Fatalf("in progress: %+v %v", got, ok)
	}
	r := wait(t, ch)
	if r.err != nil || r.p.Email != "dev@example.test" || r.p.Plan != "cloud" {
		t.Fatalf("signed in: %+v", r)
	}
	if _, ok := a.Device(); ok {
		t.Error("still in progress")
	}
	if tok, err := a.AccessToken(ctx); err != nil || tok == "" {
		t.Fatalf("access token: %v", err)
	}
	if p, ok := a.Profile(ctx); !ok || p.Email != r.p.Email {
		t.Errorf("profile: %+v", p)
	}
	if strings.Contains(m.dump(), "dc-secret") {
		t.Error("the device code was stored")
	}
}

func TestDeviceSignInEnds(t *testing.T) {
	for answer, want := range map[string]error{"access_denied": ErrCancelled, "expired_token": ErrExpired} {
		f := newFakeAuth(t)
		a := f.account(newMem())
		f.set(func(f *fakeAuth) { f.device = []string{answer} })
		_, ch := startDevice(t, a)
		if r := wait(t, ch); !errors.Is(r.err, want) {
			t.Errorf("%s: %v", answer, r.err)
		}
		if _, ok := a.Profile(ctx); ok {
			t.Errorf("%s: signed in", answer)
		}
	}
	// A token that does not check out signs nobody in.
	f := newFakeAuth(t)
	a := f.account(newMem())
	f.set(func(f *fakeAuth) {
		f.device = []string{"ok"}
		f.tamper = func(_, c map[string]any) { c["aud"] = "another-app" }
	})
	_, ch := startDevice(t, a)
	if r := wait(t, ch); !errors.Is(r.err, ErrInvalidToken) {
		t.Errorf("bad token: %v", r.err)
	}
	if _, err := a.AccessToken(ctx); !errors.Is(err, ErrSignedOut) {
		t.Errorf("after a bad token: %v", err)
	}
}

func TestDeviceCancelAndReplace(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	_, first := startDevice(t, a)
	_, second := startDevice(t, a)
	a.CancelDevice()
	if r := wait(t, second); !errors.Is(r.err, ErrCancelled) {
		t.Errorf("cancelled: %v", r.err)
	}
	if _, ok := a.Device(); ok {
		t.Error("still in progress")
	}
	select {
	case r := <-first:
		t.Errorf("the replaced one reported: %+v", r)
	case <-time.After(50 * time.Millisecond):
	}
	a.CancelDevice() // nothing to cancel
	(*Account)(nil).CancelDevice()
}

func TestDeviceNeedsTheService(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	f.set(func(f *fakeAuth) { f.meta = func(m map[string]any) { delete(m, "device_authorization_endpoint") } })
	if _, err := a.BeginDevice(ctx, nil); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("an older service: %v", err)
	}
	// Once the service is updated it works, without waiting for the cache.
	f.set(func(f *fakeAuth) { f.meta = nil })
	if _, err := a.BeginDevice(ctx, nil); err != nil {
		t.Fatalf("after the update: %v", err)
	}
	a.CancelDevice()

	f2 := newFakeAuth(t)
	f2.set(func(f *fakeAuth) {
		f.meta = func(m map[string]any) { m["device_authorization_endpoint"] = "https://evil.example.test/device" }
	})
	if _, err := f2.account(newMem()).BeginDevice(ctx, nil); err == nil {
		t.Fatal("an endpoint on another host was accepted")
	}
	if _, err := (&Account{Issuer: "off"}).BeginDevice(ctx, nil); !errors.Is(err, ErrOff) {
		t.Fatalf("off: %v", err)
	}
}
