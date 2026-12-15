package localai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Facts are what Brine knows about a model before it is downloaded, read
// from its registry: the manifest (sizes), the config (family, parameters,
// quantization), the template (tool calling) and the first part of the GGUF
// file (layers and attention heads, for the context's memory).
type Facts struct {
	SizeBytes  int64  `json:"size_bytes"`
	Family     string `json:"family,omitempty"`
	Params     string `json:"params,omitempty"` // as the registry says it: "14.8B"
	Quant      string `json:"quant,omitempty"`
	Tools      bool   `json:"tools"`
	Layers     int    `json:"layers,omitempty"`
	ContextMax int    `json:"context_max,omitempty"`
	// KVBytesPerToken is the f16 key/value cache per token of context.
	KVBytesPerToken int64 `json:"kv_bytes_per_token,omitempty"`
	// Experts and ExpertsUsed are set for mixture-of-experts models, which
	// read only part of their weights for each token.
	Experts     int `json:"experts,omitempty"`
	ExpertsUsed int `json:"experts_used,omitempty"`
}

// Registries Brine reads model facts from; a name on any other host gets no
// estimate (Brine does not fetch arbitrary addresses).
var registries = map[string]string{
	"":                   "https://registry.ollama.ai",
	"registry.ollama.ai": "https://registry.ollama.ai",
	"ollama.com":         "https://registry.ollama.ai",
	"hf.co":              "https://hf.co",
	"huggingface.co":     "https://hf.co",
}

// ErrNoRegistry: the model's host is not one Brine reads facts from.
var ErrNoRegistry = errors.New("Brine can estimate models from the Ollama library and Hugging Face only")

// Registry reads model facts. Set nothing for the real registries.
type Registry struct {
	HTTP *http.Client
	// Base overrides every registry's address (tests).
	Base string
}

// ref splits a normalized name into registry, repository and tag.
func (g *Registry) ref(name string) (base, repo, tag string, err error) {
	i := strings.LastIndex(name, ":")
	repo, tag = name[:i], name[i+1:]
	host := ""
	if parts := strings.SplitN(repo, "/", 2); len(parts) == 2 && strings.Contains(parts[0], ".") {
		host, repo = parts[0], parts[1]
	}
	base, ok := registries[host]
	if !ok {
		return "", "", "", fmt.Errorf("%w (not %s)", ErrNoRegistry, host)
	}
	if !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	if g.Base != "" {
		base = g.Base
	}
	return base, repo, tag, nil
}

func (g *Registry) get(ctx context.Context, url string, accept string, rangeEnd int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if rangeEnd > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", rangeEnd))
	}
	c := g.HTTP
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
			return nil, ErrModelMissing
		}
		return nil, fmt.Errorf("registry: %s", resp.Status)
	}
	return resp, nil
}

type manifest struct {
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"layers"`
}

// ggufRead is how much of a model file is read for its metadata at most.
const ggufRead = 32 << 20

// Lookup reads a model's facts from its registry. name must be normalized.
func (g *Registry) Lookup(ctx context.Context, name string) (Facts, error) {
	base, repo, tag, err := g.ref(name)
	if err != nil {
		return Facts{}, err
	}
	resp, err := g.get(ctx, base+"/v2/"+repo+"/manifests/"+tag, "application/vnd.docker.distribution.manifest.v2+json", 0)
	if err != nil {
		return Facts{}, err
	}
	var m manifest
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m)
	resp.Body.Close()
	if err != nil {
		return Facts{}, fmt.Errorf("registry: unreadable manifest: %w", err)
	}
	blob := func(d string) string { return base + "/v2/" + repo + "/blobs/" + d }

	var f Facts
	var model, template string
	for _, l := range m.Layers {
		switch l.MediaType {
		case "application/vnd.ollama.image.model":
			model = l.Digest
			f.SizeBytes += l.Size
		case "application/vnd.ollama.image.projector":
			f.SizeBytes += l.Size
		case "application/vnd.ollama.image.template":
			template = l.Digest
		}
	}
	if model == "" {
		return Facts{}, errors.New("registry: the manifest has no model file")
	}
	if m.Config.Digest != "" {
		if resp, err := g.get(ctx, blob(m.Config.Digest), "", 0); err == nil {
			var c struct {
				Family   string `json:"model_family"`
				Type     string `json:"model_type"`
				FileType string `json:"file_type"`
				// Parser: Ollama reads this model's tool calls with a
				// built-in parser instead of a template.
				Parser string `json:"parser"`
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&c)
			resp.Body.Close()
			f.Family, f.Params, f.Quant, f.Tools = c.Family, c.Type, c.FileType, c.Parser != ""
			if f.Quant == "unknown" {
				f.Quant = ""
			}
		}
	}
	// Ollama offers tools to a model whose template uses them.
	if template != "" {
		if resp, err := g.get(ctx, blob(template), "", 0); err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
			resp.Body.Close()
			f.Tools = f.Tools || strings.Contains(string(b), ".Tools")
		}
	}
	resp, err = g.get(ctx, blob(model), "", ggufRead-1)
	if err != nil {
		return Facts{}, err
	}
	gi, err := readGGUF(io.LimitReader(resp.Body, ggufRead))
	resp.Body.Close()
	if err != nil {
		return Facts{}, err
	}
	if f.Family == "" {
		f.Family = gi.Arch
	}
	f.Layers, f.ContextMax, f.KVBytesPerToken = gi.Layers, gi.ContextMax, gi.KVBytesPerToken()
	f.Experts, f.ExpertsUsed = gi.Experts, gi.ExpertsUsed
	return f, nil
}
