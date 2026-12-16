// Package fakesecret builds secret-shaped values for tests, at run time,
// from pieces and generated bodies. The complete shapes never appear in the
// source, so secret scanners have nothing to find in the repository. The
// values are not real credentials.
package fakesecret

import (
	"math/rand"
	"strings"
)

const (
	// Alnum and UpNum are character sets for Gen.
	Alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	UpNum = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0234567"
)

// Gen returns n characters from set, the same ones for the same seed. The
// first characters are a lowercase letter, an uppercase letter and a digit,
// so every body has three character classes.
func Gen(seed int64, n int, set string) string {
	r := rand.New(rand.NewSource(seed))
	var b strings.Builder
	for i := 0; i < n; i++ {
		switch {
		case i == 0 && set == Alnum:
			b.WriteByte('k')
		case i == 1 && set == Alnum:
			b.WriteByte('Q')
		case i == 2 && set == Alnum:
			b.WriteByte('7')
		default:
			b.WriteByte(set[r.Intn(len(set))])
		}
	}
	return b.String()
}

// Body is Gen over letters and digits.
func Body(seed int64, n int) string { return Gen(seed, n, Alnum) }

// Cat joins pieces.
func Cat(parts ...string) string { return strings.Join(parts, "") }

func GitHubToken() string      { return Cat("gh", "p", "_", Body(1, 36)) }
func GitHubPAT() string        { return Cat("git", "hub_", "pat_", Body(2, 22), "_", Body(3, 59)) }
func StripeLive() string       { return Cat("s", "k_", "li", "ve_", Body(4, 24)) }
func StripeRestricted() string { return Cat("r", "k_", "li", "ve_", Body(5, 24)) }
func AWSKeyID() string         { return Cat("AK", "IA", Gen(6, 16, UpNum)) }
func Slack() string            { return Cat("xo", "xb", "-", Gen(7, 12, "0123456789"), "-", Body(8, 24)) }
func OpenAI() string           { return Cat("s", "k-", "proj-", Body(9, 48)) }
func Anthropic() string        { return Cat("s", "k-", "ant-", "api03-", Body(10, 80)) }
func GoogleKey() string        { return Cat("AI", "za", Body(11, 35)) }
func BrineToken() string       { return Cat("brine", "_mcp_", Body(12, 40)) }

// BrineOAuth is an OAuth token of a remote MCP connection: kind is a
// (access), r (refresh) or c (code).
func BrineOAuth(kind string) string { return Cat("brine", "_mcp", kind, "_", Body(16, 52)) }

func JWT() string {
	return Cat("ey", "J", Body(13, 20), ".", "ey", "J", Body(14, 40), ".", Body(15, 43))
}

func PrivateKey() string {
	return Cat("-----BEGIN ", "RSA ", "PRIV", "ATE KEY-----\n",
		Body(16, 64), "\n", Body(17, 64), "\n", Body(18, 40), "\n",
		"-----END ", "RSA ", "PRIV", "ATE KEY-----")
}

// Bearer is an HTTP authorization header line.
func Bearer(tok string) string { return Cat("Author", "ization: ", "Bea", "rer ", tok) }

// Curl is a curl command line that sends a credential.
func Curl(tok string) string {
	return Cat("curl ", "-H ", `"`, Bearer(tok), `" `, "https://api.example.com/v1/items")
}

func URLWithPassword(pass string) string {
	return Cat("postgres", "://", "app", ":", pass, "@", "db.internal:5432/app")
}

// Tokens returns one value of every token shape, by name.
func Tokens() map[string]string {
	return map[string]string{
		"github": GitHubToken(), "github_pat": GitHubPAT(), "stripe": StripeLive(), "stripe_restricted": StripeRestricted(),
		"aws": AWSKeyID(), "slack": Slack(), "openai": OpenAI(), "anthropic": Anthropic(), "google": GoogleKey(),
		"brine": BrineToken(), "jwt": JWT(),
	}
}
