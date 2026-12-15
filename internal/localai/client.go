package localai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client talks to an Ollama server's own API (/api/...). It only manages
// models (version, list, pull, delete); Brine never runs a prompt through it.
type Client struct {
	// BaseURL is the server, such as DefaultURL.
	BaseURL string
	// HTTP is used for every call (nil: http.DefaultClient). Pulls can run
	// for an hour, so give it no overall timeout: each call sets its own.
	HTTP *http.Client
}

// shortCall bounds every call except a pull.
const shortCall = 10 * time.Second

// Model is one installed model (Ollama's /api/tags).
type Model struct {
	Name       string       `json:"name"`
	Size       int64        `json:"size"`
	Digest     string       `json:"digest,omitempty"`
	ModifiedAt time.Time    `json:"modified_at,omitzero"`
	Details    ModelDetails `json:"details"`
}

// ModelDetails is what Ollama says about a model's weights.
type ModelDetails struct {
	Format            string `json:"format,omitempty"`
	Family            string `json:"family,omitempty"`
	ParameterSize     string `json:"parameter_size,omitempty"`
	QuantizationLevel string `json:"quantization_level,omitempty"`
}

// Loaded is a model held in memory right now (Ollama's /api/ps).
type Loaded struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SizeVRAM  int64     `json:"size_vram"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

// PullLine is one line of a pull's progress stream.
type PullLine struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ErrModelMissing: the server does not have that model.
var ErrModelMissing = errors.New("model not found")

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, apiError(resp)
	}
	return resp, nil
}

// apiError reads Ollama's {"error": "..."} answer.
func apiError(resp *http.Response) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	msg := strings.TrimSpace(e.Error)
	if msg == "" {
		msg = resp.Status
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s", ErrModelMissing, msg)
	}
	return fmt.Errorf("ollama: %s", msg)
}

func (c *Client) getJSON(ctx context.Context, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, shortCall)
	defer cancel()
	resp, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}

// decodeLimited reads a JSON answer of at most limit bytes.
func decodeLimited(resp *http.Response, v any, limit int64) error {
	return json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(v)
}

// Version is the server's version; an error means no Ollama answers there.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.getJSON(ctx, "/api/version", &v); err != nil {
		return "", err
	}
	if v.Version == "" {
		return "", errors.New("the server at this address does not look like Ollama")
	}
	return v.Version, nil
}

// Models lists the installed models.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var v struct {
		Models []Model `json:"models"`
	}
	if err := c.getJSON(ctx, "/api/tags", &v); err != nil {
		return nil, err
	}
	if v.Models == nil {
		v.Models = []Model{}
	}
	return v.Models, nil
}

// Loaded lists the models in memory now.
func (c *Client) Loaded(ctx context.Context) ([]Loaded, error) {
	var v struct {
		Models []Loaded `json:"models"`
	}
	if err := c.getJSON(ctx, "/api/ps", &v); err != nil {
		return nil, err
	}
	if v.Models == nil {
		v.Models = []Loaded{}
	}
	return v.Models, nil
}

// Delete removes an installed model.
func (c *Client) Delete(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, shortCall)
	defer cancel()
	resp, err := c.do(ctx, http.MethodDelete, "/api/delete", map[string]string{"model": name})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Pull downloads a model, calling fn for each progress line, until the
// server says "success", reports an error, or ctx ends (which stops the
// download; Ollama keeps what it got and resumes from there next time).
func (c *Client) Pull(ctx context.Context, name string, fn func(PullLine)) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/pull", map[string]any{"model": name, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var l PullLine
		if err := json.Unmarshal(line, &l); err != nil {
			return fmt.Errorf("ollama: unreadable progress: %w", err)
		}
		if l.Error != "" {
			return fmt.Errorf("ollama: %s", l.Error)
		}
		fn(l)
		if l.Status == "success" {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("ollama: the download ended without finishing")
}
