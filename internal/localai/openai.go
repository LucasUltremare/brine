package localai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Other runtimes (beta): a server with the OpenAI-compatible API, such as
// LM Studio or llama.cpp's llama-server. Brine only lists its models: it
// cannot install or remove them, and sessions and the chat still use Ollama
// (see the README for why).

// SettingOpenAIURL is the store key for that server ("" = none).
const SettingOpenAIURL = "localai.openai_url"

// OtherModel is one model the server offers.
type OtherModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by,omitempty"`
}

// OtherStatus is GET /api/v1/local-ai/other.
type OtherStatus struct {
	// URL is the server ("" = none set).
	URL       string       `json:"url"`
	Reachable bool         `json:"reachable"`
	Error     string       `json:"error,omitempty"`
	Models    []OtherModel `json:"models"`
}

// NormalizeOpenAIURL checks a server address: http or https, a host, no
// credentials or query, and no path but an optional /v1 (which is dropped:
// Brine adds it).
func NormalizeOpenAIURL(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	bad := err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/" && u.Path != "/v1")
	if bad {
		return "", fmt.Errorf("%w: the address must look like http://127.0.0.1:1234", ErrInput)
	}
	return u.Scheme + "://" + u.Host, nil
}

// OpenAIURL is the OpenAI-compatible server in use ("" = none).
func (s *Service) OpenAIURL(ctx context.Context) string {
	if s.St == nil {
		return ""
	}
	v, _, _ := s.St.Setting(ctx, SettingOpenAIURL)
	return v
}

// SetOpenAIURL sets the server ("" removes it).
func (s *Service) SetOpenAIURL(ctx context.Context, raw string) (string, error) {
	v := ""
	if strings.TrimSpace(raw) != "" {
		var err error
		if v, err = NormalizeOpenAIURL(raw); err != nil {
			return "", err
		}
	}
	if err := s.St.SetSetting(ctx, SettingOpenAIURL, v); err != nil {
		return "", err
	}
	s.publish(EventChanged, nil)
	return v, nil
}

// OtherRuntime lists the OpenAI-compatible server's models. Not reaching it
// is not an error: Reachable is false and Error says why.
func (s *Service) OtherRuntime(ctx context.Context) OtherStatus {
	st := OtherStatus{URL: s.OpenAIURL(ctx), Models: []OtherModel{}}
	if st.URL == "" {
		return st
	}
	ms, err := s.client(st.URL).OpenAIModels(ctx)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Reachable, st.Models = true, ms
	return st
}

// OpenAIModels lists an OpenAI-compatible server's models (GET /v1/models).
func (c *Client) OpenAIModels(ctx context.Context) ([]OtherModel, error) {
	ctx, cancel := context.WithTimeout(ctx, shortCall)
	defer cancel()
	resp, err := c.do(ctx, http.MethodGet, "/v1/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var v struct {
		Data []OtherModel `json:"data"`
	}
	if err := decodeLimited(resp, &v, 4<<20); err != nil {
		return nil, errors.New("the server at this address does not answer like the OpenAI API")
	}
	out := make([]OtherModel, 0, len(v.Data))
	for _, m := range v.Data {
		if m.ID != "" && len(m.ID) <= 512 {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b OtherModel) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
