package localai

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// gguf builds the start of a GGUF file. kvs are written in order; values
// are uint32, string, []uint32 or []string.
func gguf(kvs ...any) []byte {
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	str := func(s string) { w(uint64(len(s))); b.WriteString(s) }
	b.WriteString("GGUF")
	w(uint32(3))
	w(uint64(0))
	w(uint64(len(kvs) / 2))
	for i := 0; i < len(kvs); i += 2 {
		str(kvs[i].(string))
		switch v := kvs[i+1].(type) {
		case uint32:
			w(uint32(gU32))
			w(v)
		case string:
			w(uint32(gString))
			str(v)
		case []uint32:
			w(uint32(gArray))
			w(uint32(gU32))
			w(uint64(len(v)))
			for _, x := range v {
				w(x)
			}
		case []string:
			w(uint32(gArray))
			w(uint32(gString))
			w(uint64(len(v)))
			for _, x := range v {
				str(x)
			}
		}
	}
	return b.Bytes()
}

func TestReadGGUF(t *testing.T) {
	// Sorted keys: the architecture comes after the model's own keys.
	file := gguf(
		"gemma3.attention.head_count", uint32(16),
		"gemma3.attention.head_count_kv", uint32(8),
		"gemma3.attention.key_length", uint32(256),
		"gemma3.attention.value_length", uint32(256),
		"gemma3.block_count", uint32(48),
		"gemma3.context_length", uint32(131072),
		"general.architecture", "gemma3",
		"tokenizer.ggml.tokens", []string{"<pad>", "<eos>", "hello"},
	)
	g, err := readGGUF(bytes.NewReader(file))
	if err != nil || g.Layers != 48 || g.ContextMax != 131072 {
		t.Fatalf("%+v %v", g, err)
	}
	if kv := g.KVBytesPerToken(); kv != 48*8*512*2 {
		t.Fatalf("kv = %d", kv)
	}
	// Head counts per layer, and head size from the embedding.
	file = gguf(
		"general.architecture", "llama",
		"llama.block_count", uint32(3),
		"llama.embedding_length", uint32(4096),
		"llama.attention.head_count", uint32(32),
		"llama.attention.head_count_kv", []uint32{8, 0, 8},
		"tokenizer.ggml.tokens", []string{"a"},
		"never.read", uint32(1),
	)
	g, err = readGGUF(bytes.NewReader(file[:len(file)-10])) // cut short: the rest is not needed
	if err != nil || g.KVBytesPerToken() != (8+0+8)*256*2 {
		t.Fatalf("%+v %v kv=%d", g, err, g.KVBytesPerToken())
	}
	for _, bad := range [][]byte{nil, []byte("GGML...."), gguf("general.name", "x")} {
		if _, err := readGGUF(bytes.NewReader(bad)); !errors.Is(err, errGGUF) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// fakeRegistry serves one model, "library/demo:7b", like registry.ollama.ai.
func fakeRegistry(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	model := gguf("general.architecture", "qwen3", "qwen3.block_count", uint32(10),
		"qwen3.attention.head_count", uint32(8), "qwen3.attention.head_count_kv", uint32(2),
		"qwen3.attention.key_length", uint32(128), "qwen3.context_length", uint32(40960))
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/v2/library/demo/manifests/7b":
			fmt.Fprint(w, `{"config":{"digest":"sha256:cfg"},"layers":[
				{"mediaType":"application/vnd.ollama.image.model","digest":"sha256:model","size":4000000000},
				{"mediaType":"application/vnd.ollama.image.projector","digest":"sha256:proj","size":500000000},
				{"mediaType":"application/vnd.ollama.image.template","digest":"sha256:tpl","size":10}]}`)
		case "/v2/library/demo/blobs/sha256:cfg":
			fmt.Fprint(w, `{"model_family":"qwen3","model_type":"7.6B","file_type":"Q4_K_M"}`)
		case "/v2/library/demo/blobs/sha256:tpl":
			fmt.Fprint(w, `{{ if .Tools }}tools{{ end }}`)
		case "/v2/library/demo/blobs/sha256:model":
			if !strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
				t.Errorf("model read without a range")
			}
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(model)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestRegistryLookup(t *testing.T) {
	var hits atomic.Int32
	reg := &Registry{Base: fakeRegistry(t, &hits).URL}
	f, err := reg.Lookup(context.Background(), "demo:7b")
	want := Facts{SizeBytes: 4500000000, Family: "qwen3", Params: "7.6B", Quant: "Q4_K_M", Tools: true,
		Layers: 10, ContextMax: 40960, KVBytesPerToken: 10 * 2 * 256 * 2}
	if err != nil || f != want {
		t.Fatalf("got %+v %v\nwant %+v", f, err, want)
	}
	if _, err := reg.Lookup(context.Background(), "nope:1b"); !errors.Is(err, ErrModelMissing) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := (&Registry{}).Lookup(context.Background(), "evil.example/x/y:1"); !errors.Is(err, ErrNoRegistry) {
		t.Fatalf("other host: %v", err)
	}
	for name, want := range map[string]string{
		"qwen3:14b":                 "https://registry.ollama.ai library/qwen3 14b",
		"user/model:v1":             "https://registry.ollama.ai user/model v1",
		"hf.co/bartowski/Repo:Q4_0": "https://hf.co bartowski/Repo Q4_0",
	} {
		base, repo, tag, err := (&Registry{}).ref(name)
		if got := base + " " + repo + " " + tag; err != nil || got != want {
			t.Errorf("ref(%s) = %s %v", name, got, err)
		}
	}
}

const gb = int64(1_000_000_000)

func TestBudget(t *testing.T) {
	for _, c := range []struct {
		m    Machine
		want int64
	}{
		{Machine{Backend: BackendMetal, VRAMTotal: 32 * gib, RAMTotal: 32 * gib}, 32 * gib / 3 * 2},
		{Machine{Backend: BackendMetal, VRAMTotal: 64 * gib, RAMTotal: 64 * gib}, 48 * gib},
		{Machine{Backend: BackendCUDA, VRAMTotal: 24 * gib}, 24*gib - 24*gib/20},
		{Machine{Backend: BackendROCm, VRAMTotal: 4 * gib}, 4*gib - 512*mib},
		{Machine{Backend: BackendCPU, VRAMTotal: 8 * gib}, 0},
	} {
		if got := c.m.Budget().GPUBudget; got != c.want {
			t.Errorf("%s %d: budget %d, want %d", c.m.Backend, c.m.VRAMTotal, got, c.want)
		}
	}
}

func TestEstimate(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]Facts{}
	for _, e := range cat.Models {
		facts[e.Name] = e.Facts
	}
	mac := func(ram int64) *Machine {
		m := Machine{Backend: BackendMetal, RAMTotal: ram * gib, RAMAvailable: ram * gib * 6 / 10, VRAMTotal: ram * gib}.Budget()
		return &m
	}
	nvidia := func(vram, ram int64) *Machine {
		m := Machine{Backend: BackendCUDA, VRAMTotal: vram * gib, RAMTotal: ram * gib, RAMAvailable: ram * gib / 2}.Budget()
		return &m
	}
	cpu := func(ram int64) *Machine {
		m := Machine{Backend: BackendCPU, RAMTotal: ram * gib, RAMAvailable: ram * gib * 8 / 10}.Budget()
		return &m
	}
	for _, c := range []struct {
		model   string
		m       *Machine
		verdict string
		why     string
	}{
		{"qwen3:14b", nvidia(24, 32), FitGood, WhyGPU},
		{"qwen3:14b", nvidia(8, 32), FitTight, WhySplit},
		{"gpt-oss:120b", nvidia(8, 32), FitNo, WhyTooBig},
		{"qwen3:4b", mac(16), FitGood, WhyGPU},
		// With 32k of context it needs more than a 16 GB Mac has free.
		{"qwen3:8b", mac(16), FitTight, WhyMemory},
		{"qwen3:14b", mac(16), FitNo, WhyTooBig},
		{"qwen3-coder:30b", mac(64), FitGood, WhyGPU},
		{"gpt-oss:120b", mac(128), FitGood, WhyGPU},
		{"qwen3:4b", cpu(16), FitGood, WhyCPU},
		{"qwen3:14b", cpu(32), FitTight, WhyCPUSlow},
		// A mixture of experts reads few weights per token: fine on a processor.
		{"qwen3:30b", cpu(64), FitGood, WhyCPU},
		{"qwen3:32b", cpu(16), FitNo, WhyTooBig},
		{"qwen3:8b", nil, FitUnknown, WhyNoDetect},
	} {
		got := Estimate(facts[c.model], c.m, DefaultContext)
		if got.Verdict != c.verdict || got.Why != c.why {
			t.Errorf("%s on %+v: %+v, want %s/%s", c.model, c.m, got, c.verdict, c.why)
		}
	}
	// The context is capped by what the model takes.
	need, ctx := Need(Facts{SizeBytes: gb, KVBytesPerToken: 1000, ContextMax: 8192}, DefaultContext)
	if ctx != 8192 || need != gb+8192*1000+512*mib+gb/20 {
		t.Fatalf("need %d ctx %d", need, ctx)
	}
	if f := Estimate(Facts{}, cpu(16), DefaultContext); f.Verdict != FitUnknown || f.Why != WhyNoFacts {
		t.Fatalf("no facts: %+v", f)
	}
}

func TestCatalog(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil || len(c.Models) < 8 || c.Checked == "" {
		t.Fatalf("catalog: %d models, checked %q, %v", len(c.Models), c.Checked, err)
	}
	for _, e := range c.Models {
		f := e.Facts
		if f.SizeBytes <= 0 || f.KVBytesPerToken <= 0 || f.Layers <= 0 || !f.Tools {
			t.Errorf("%s: facts not filled by the script (or no tool calling): %+v", e.Name, f)
		}
	}
	for _, bad := range []string{
		`{"models":[{"name":"qwen3","title":"Q","kind":"general"}]}`,
		`{"models":[{"name":"a:1","title":"A","kind":"general"},{"name":"a:1","title":"A","kind":"general"}]}`,
		`{"models":[{"name":"a:1","title":"A","kind":"poetry"}]}`,
	} {
		if _, err := ParseCatalog([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestServiceCatalogAndFit(t *testing.T) {
	s, _, _ := setup(t) // Ollama has qwen3:14b
	var hits atomic.Int32
	s.Registry = &Registry{Base: fakeRegistry(t, &hits).URL}
	ctx := context.Background()

	v, err := s.Catalog(ctx)
	if err != nil || v.Machine != nil || v.MachineError == "" || v.Context != DefaultContext {
		t.Fatalf("without hardware: %+v %v", v.Machine, err)
	}
	s.Machine = func(context.Context) (Machine, error) {
		return Machine{Backend: BackendCUDA, VRAMTotal: 24 * gib, RAMTotal: 64 * gib, RAMAvailable: 40 * gib}, nil
	}
	v, _ = s.Catalog(ctx)
	if v.Machine == nil || v.Machine.GPUBudget == 0 {
		t.Fatalf("machine: %+v", v.Machine)
	}
	for _, m := range v.Models {
		if m.Installed != (m.Name == "qwen3:14b") || m.Fit.Verdict == FitUnknown {
			t.Errorf("%s: installed=%v fit=%+v", m.Name, m.Installed, m.Fit)
		}
	}

	f, err := s.FitFor(ctx, "qwen3:14b")
	if err != nil || f.Source != "catalog" || f.Fit.Verdict != FitGood {
		t.Fatalf("catalog fit: %+v %v", f, err)
	}
	for range 2 {
		f, err = s.FitFor(ctx, "demo:7b")
		if err != nil || f.Source != "registry" || f.Facts.Params != "7.6B" || f.Fit.Verdict != FitGood {
			t.Fatalf("registry fit: %+v %v", f, err)
		}
	}
	if n := hits.Load(); n != 4 { // manifest, config, template, model: once, then cached
		t.Fatalf("registry calls: %d", n)
	}
	if _, err := s.FitFor(ctx, "nope:1b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.FitFor(ctx, "bad name"); !errors.Is(err, ErrInput) {
		t.Fatalf("bad name: %v", err)
	}
}
