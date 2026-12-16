package redact

import (
	"strings"
	"testing"

	fs "github.com/LucasUltremare/brine/internal/redact/fakesecret"
)

func TestTokenShapes(t *testing.T) {
	cases := []struct {
		name, secret string
	}{
		{"github token", fs.GitHubToken()},
		{"github fine-grained", fs.GitHubPAT()},
		{"stripe live", fs.StripeLive()},
		{"stripe restricted", fs.StripeRestricted()},
		{"aws key id", fs.AWSKeyID()},
		{"slack", fs.Slack()},
		{"openai", fs.OpenAI()},
		{"anthropic", fs.Anthropic()},
		{"google api key", fs.GoogleKey()},
		{"jwt", fs.JWT()},
		{"brine token", fs.BrineToken()},
		{"brine mcp access", fs.BrineOAuth("a")},
		{"brine mcp refresh", fs.BrineOAuth("r")},
		{"brine mcp code", fs.BrineOAuth("c")},
	}
	r := New()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := "We used " + c.secret + " for the deploy."
			out, n := r.Redact(in)
			if strings.Contains(out, c.secret) || n == 0 {
				t.Fatalf("not redacted: %q (n=%d)", out, n)
			}
			if !strings.HasPrefix(out, "We used [redacted") || !strings.HasSuffix(out, " for the deploy.") {
				t.Fatalf("surrounding text changed: %q", out)
			}
		})
	}
}

func TestPrivateKeyBlock(t *testing.T) {
	key := fs.PrivateKey()
	out, n := New().Redact("The deploy key:\n" + key + "\nkeep it safe")
	if n != 1 || out != "The deploy key:\n[redacted:key]\nkeep it safe" {
		t.Fatalf("got %q (n=%d)", out, n)
	}
	// A block cut short (pasted without its end line) still goes.
	cut := key[:len(key)/2]
	if out, _ := New().Redact(cut); strings.Contains(out, fs.Body(16, 64)) {
		t.Fatalf("cut block kept: %q", out)
	}
}

func TestAuthorizationAndCurl(t *testing.T) {
	tok := fs.Body(20, 40)
	for _, in := range []string{fs.Bearer(tok), fs.Curl(tok), "basic " + fs.Body(21, 28) + "=="} {
		out, n := New().Redact(in)
		if strings.Contains(out, tok) || strings.Contains(out, fs.Body(21, 28)) || n == 0 {
			t.Fatalf("not redacted: %q", out)
		}
	}
	out, _ := New().Redact(fs.Curl(tok))
	if !strings.Contains(out, "https://api.example.com/v1/items") {
		t.Fatalf("url lost: %q", out)
	}
}

func TestURLPassword(t *testing.T) {
	pass := fs.Body(22, 14)
	out, n := New().Redact("connect to " + fs.URLWithPassword(pass))
	if strings.Contains(out, pass) || n != 1 {
		t.Fatalf("got %q", out)
	}
	if !strings.Contains(out, "://app:[redacted]@db.internal:5432/app") {
		t.Fatalf("user or host lost: %q", out)
	}
}

func TestSensitiveAssignments(t *testing.T) {
	v := fs.Body(23, 18)
	cases := []struct{ in, want string }{
		{fs.Cat("export DB_PASS", "WORD=", v), "export DB_PASSWORD=[redacted]"},
		{fs.Cat("DB_PASS", "WORD=", v, " was wrong"), "DB_PASSWORD=[redacted] was wrong"},
		{fs.Cat(`{"api`, `_key": "`, v, `"}`), `{"api_key": "[redacted]"}`},
		{fs.Cat("pass", "word: ", v), "password: [redacted]"},
		{fs.Cat("client_sec", "ret: '", v, "'"), "client_secret: '[redacted]'"},
		{fs.Cat("Cookie=", v), "Cookie=[redacted]"},
		{fs.Cat("GITHUB_TO", "KEN=$GITHUB_TO", "KEN"), fs.Cat("GITHUB_TO", "KEN=$GITHUB_TO", "KEN")}, // a reference, kept
	}
	for _, c := range cases {
		if out, _ := New().Redact(c.in); out != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, out, c.want)
		}
	}
}

func TestEnvBlock(t *testing.T) {
	in := fs.Cat("Copied from .env:\n", "DATABASE_URL=", fs.Body(24, 12), "\n", "REGION=eu-west-1\n", "FEATURE_X=on\n", "done")
	out, _ := New().Redact(in)
	want := "Copied from .env:\nDATABASE_URL=[redacted]\nREGION=[redacted]\nFEATURE_X=[redacted]\ndone"
	if out != want {
		t.Fatalf("got %q", out)
	}
	// One line alone, with an ordinary name, is not a .env file.
	if out, n := New().Redact("Set REGION=eu-west-1 in .env"); n != 0 || out != "Set REGION=eu-west-1 in .env" {
		t.Fatalf("single line changed: %q", out)
	}
}

func TestHighEntropy(t *testing.T) {
	s := fs.Body(25, 32)
	out, n := New().Redact("the build printed " + s + " at the end")
	if strings.Contains(out, s) || n != 1 {
		t.Fatalf("got %q", out)
	}
}

func TestKnownValues(t *testing.T) {
	long := fs.Body(26, 20)
	short := fs.Body(27, 6)
	r := New(long, short)
	out, n := r.Redact("it is" + long + "embedded and " + short + " alone, but not x" + short + "y")
	if strings.Contains(out, long) || n != 2 {
		t.Fatalf("got %q (n=%d)", out, n)
	}
	if !strings.Contains(out, "x"+short+"y") {
		t.Fatalf("short value inside a word was replaced: %q", out)
	}
	r.SetKnown(nil)
	if _, n := r.Redact(long[:10]); n != 0 {
		t.Fatal("cleared values still used")
	}
}

func TestKeepsNonSecrets(t *testing.T) {
	for _, in := range []string{
		"Fixed in commit 3f2a9c1b7d4e5f60718293a4b5c6d7e8f9012345 on main.",
		"Session 123e4567-e89b-12d3-a456-426614174000 failed.",
		"See internal/memory/memory_test.go and /home/dev/projects/brine/cmd/brine/main.go:42.",
		"Pinned go1.27.5 and modernc.org/sqlite v1.64.0; node 22.11.0.",
		"The DB_PASSWORD was wrong, so reset the password in the dashboard and rotate the token.",
		"Auth: sessions in cookies, not JWT, because we need revocation.",
		"author: user",
		"Basic authentication is off; Bearer tokens are used.",
		"TestRedactKeepsOrdinaryTextAroundIt passed.",
	} {
		if out, n := New().Redact(in); n != 0 || out != in {
			t.Errorf("Redact(%q) = %q (n=%d)", in, out, n)
		}
	}
}

func TestScanRemoved(t *testing.T) {
	s := fs.Body(28, 40)
	res := New(s).Scan("a " + s)
	if res.Removed != 40 || res.Text != "a [redacted]" {
		t.Fatalf("got %+v", res)
	}
}

func FuzzRedact(f *testing.F) {
	for _, s := range []string{
		"", "plain text", fs.GitHubToken(), fs.PrivateKey(), fs.Curl(fs.Body(30, 40)), fs.JWT(),
		fs.Cat("A=1\nB=", fs.Body(31, 10)), fs.URLWithPassword(fs.Body(32, 10)), fs.Cat(`{"to`, `ken": "x"}`),
		fs.Cat("pass", "word: [redacted]"), fs.Body(33, 30),
	} {
		f.Add(s)
	}
	r := New(fs.Body(34, 12), "abcd")
	f.Fuzz(func(t *testing.T, in string) {
		once, _ := r.Redact(in)
		twice, _ := r.Redact(once)
		if once != twice {
			t.Fatalf("not idempotent:\n%q\n%q\n%q", in, once, twice)
		}
	})
}
