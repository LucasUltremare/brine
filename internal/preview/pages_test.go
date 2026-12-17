package preview

import (
	"net/http"
	"strings"
	"testing"
)

func TestLang(t *testing.T) {
	for header, want := range map[string]string{
		"":                            "en",
		"pt-BR,pt;q=0.9":              "pt",
		"fr-CA":                       "fr",
		"FR":                          "fr",
		"es-419,es;q=0.9,en;q=0.8":    "es",
		"de-DE,fr;q=0.8,en;q=0.5":     "fr",
		"en-US,fr;q=0.9":              "en",
		"de,es;q=0.3,fr;q=0.7":        "fr",
		"fry,ptx":                     "en",
		"fr;q=0,es;q=0.2":             "es",
		"fr;q=bad, pt":                "pt",
		"zh-Hant-TW, it;q=0.9, *;q=1": "en",
	} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Language", header)
		if got := lang(r); got != want {
			t.Errorf("lang(%q) = %q, want %q", header, got, want)
		}
	}
}

// Every language has every message, with the port where English has it.
func TestMessagesComplete(t *testing.T) {
	en := messages["en"]
	for l, m := range messages {
		if len(m) != len(en) {
			t.Errorf("%s: %d messages, English has %d", l, len(m), len(en))
		}
		for k, v := range en {
			if m[k] == "" {
				t.Errorf("%s: no %s", l, k)
			}
			if strings.Count(m[k], "%d") != strings.Count(v, "%d") {
				t.Errorf("%s: %s has not the %%d of English: %q", l, k, m[k])
			}
		}
	}
	if got := message(StateStarting, 3000, "fr"); !strings.Contains(got, "port 3000") {
		t.Errorf("fr starting: %q", got)
	}
	if got := message(StateNoPort, 8, "es"); !strings.Contains(got, "Los 8 puertos") {
		t.Errorf("es no port: %q", got)
	}
}
