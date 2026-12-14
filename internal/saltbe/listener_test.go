package saltbe

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func authorizeOnly(t *testing.T, f *fakeAuth, link string) *url.URL {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	cb, err := url.Parse(r.Header.Get("Location"))
	if err != nil || cb.Hostname() != "127.0.0.1" {
		t.Fatalf("callback %q", r.Header.Get("Location"))
	}
	return cb
}

func noFollow() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestCallbackAcceptsOneValidRedirect(t *testing.T) {
	f := newFakeAuth(t)
	f.set(func(f *fakeAuth) { f.slow["/token"] = 300 * time.Millisecond })
	a := f.account(newMem())
	var mu sync.Mutex
	var calls int
	link, err := a.Begin(ctx, back, func(Profile, error) { mu.Lock(); calls++; mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	cb := authorizeOnly(t, f, link)
	// Two loads of the same valid callback at once.
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := noFollow().Get(cb.String())
			if err == nil {
				codes[i] = r.StatusCode
				r.Body.Close()
			}
		}()
	}
	wg.Wait()
	// One gets the redirect back to Brine. The other is turned away: a 400, or
	// (when it lands after the first one has begun shutting the listener down)
	// its connection is closed with no answer, shown here as 0.
	turnedAway := func(c int) bool { return c == 400 || c == 0 }
	if !(codes[0] == 303 && turnedAway(codes[1])) && !(turnedAway(codes[0]) && codes[1] == 303) {
		t.Fatalf("answers: %v", codes)
	}
	if calls != 1 {
		t.Fatalf("done called %d times", calls)
	}
	f.mu.Lock()
	tokenCalls := 0
	for _, u := range f.urls {
		if strings.HasPrefix(u, "/token") {
			tokenCalls++
		}
	}
	f.mu.Unlock()
	if tokenCalls != 1 {
		t.Fatalf("%d code exchanges", tokenCalls)
	}
}

func TestCallbackChecksHostAndPath(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	link, _ := a.Begin(ctx, back, nil)
	cb := authorizeOnly(t, f, link)
	for _, u := range []string{
		strings.Replace(cb.String(), CallbackPath, "/other", 1),
		strings.Replace(cb.String(), "127.0.0.1", "localhost", 1), // another Host header
	} {
		r, err := noFollow().Get(u)
		if err != nil {
			continue // localhost may resolve to ::1 only
		}
		r.Body.Close()
		if r.StatusCode != 404 {
			t.Fatalf("%s: %d", u, r.StatusCode)
		}
	}
	// POST is refused too.
	r, err := noFollow().Post(cb.String(), "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("POST: %d", r.StatusCode)
	}
	// None of that used up the sign-in.
	if r, _ := noFollow().Get(cb.String()); r == nil || r.Header.Get("Location") != back+"?saltbe=ok" {
		t.Fatal("the real callback failed after the bad ones")
	}
}

func TestCallbackListenerTimesOut(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	a.stateTTL = 150 * time.Millisecond
	called := false
	link, err := a.Begin(ctx, back, func(Profile, error) { called = true })
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(strings.SplitN(link, "?", 2)[1])
	deadline := time.Now().Add(3 * time.Second)
	for {
		r, err := http.Get(q.Get("redirect_uri"))
		if err != nil {
			break // closed
		}
		r.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("the listener outlived its timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := a.Finish(ctx, q.Get("state"), "code-1"); err != ErrBadState || called {
		t.Fatalf("after the timeout: %v (done called: %v)", err, called)
	}
	a.mu.Lock()
	n := len(a.pending)
	a.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sign-ins still pending", n)
	}
}
