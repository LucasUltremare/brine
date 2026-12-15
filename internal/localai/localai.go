// Package localai manages local AI models (beta) through Ollama running on
// this computer: is it there, which models are installed, download (with
// progress, one at a time, cancellable) and remove; and which models suit
// this computer (a curated list, and an estimate for any model).
//
// Ollama runs on the host, not in a container: that is where the GPU works
// (on macOS the containers' VM has no Metal at all). Brine only calls it
// when someone looks (Status) or asks for a change; nothing polls it in the
// background. Brine never sends a prompt to it: the models are for the CLIs.
package localai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultURL is where Ollama listens unless told otherwise.
const DefaultURL = "http://127.0.0.1:11434"

// SettingURL is the store key for the Ollama address.
const SettingURL = "localai.url"

// Event types on the event hub.
const (
	// EventPull carries a PullStatus whenever a download moves (at most about
	// once a second each) or changes state.
	EventPull = "localai.pull"
	// EventChanged says the installed models changed: refetch the status.
	EventChanged = "localai.changed"
)

// Pull states.
const (
	PullQueued   = "queued"
	PullRunning  = "pulling"
	PullDone     = "done"
	PullFailed   = "failed"
	PullCanceled = "canceled"
)

// Limits.
const (
	maxQueued   = 10 // waiting or running
	maxFinished = 20 // finished downloads kept for the UI
	maxNameLen  = 200
	publishGap  = time.Second
)

// Errors for API callers.
var (
	ErrInput       = errors.New("invalid input")
	ErrUnavailable = errors.New("ollama is not reachable")
	ErrNotFound    = errors.New("not found")
	ErrFull        = errors.New("too many downloads waiting; wait for some to finish")
)

// Store is what the service needs from Brine's database.
type Store interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Service is the local AI manager. Set St; the rest has defaults.
type Service struct {
	St Store
	// Publish sends events to the event hub (nil: nowhere).
	Publish func(typ string, d any)
	Log     *slog.Logger
	// HTTP is the client for Ollama (nil: one without overall timeout).
	HTTP *http.Client
	// Machine reports this computer's hardware for the fit estimates (nil:
	// not available, and every estimate is "unknown").
	Machine func(ctx context.Context) (Machine, error)
	// Registry reads facts of models outside the catalog (nil: the real ones).
	Registry *Registry

	mu      sync.Mutex
	pulls   []*pull // in arrival order
	working bool    // the download worker is running
	facts   map[string]cachedFacts
	tools   map[string]bool // name@digest -> can call tools (sessions.go)
}

// PullStatus is one download, as the API and events show it.
type PullStatus struct {
	Name string `json:"name"`
	// State is queued, pulling, done, failed or canceled.
	State string `json:"state"`
	// Status is Ollama's own words for the current step.
	Status    string    `json:"status,omitempty"`
	Completed int64     `json:"completed"`
	Total     int64     `json:"total"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type pull struct {
	PullStatus
	url    string
	layers map[string][2]int64 // digest -> completed, total
	cancel context.CancelFunc  // set while running
	sent   time.Time           // last progress event
	step   string              // the current step, see step()
}

func step(l PullLine) string {
	if l.Digest != "" {
		return "download"
	}
	return l.Status
}

// Status is GET /api/v1/local-ai.
type Status struct {
	Runtime    string `json:"runtime"` // "ollama"
	URL        string `json:"url"`
	DefaultURL string `json:"default_url"`
	Reachable  bool   `json:"reachable"`
	Version    string `json:"version,omitempty"`
	// Error says why Ollama could not be reached.
	Error  string       `json:"error,omitempty"`
	Models []Model      `json:"models"`
	Loaded []Loaded     `json:"loaded"`
	Pulls  []PullStatus `json:"pulls"`
}

// Settings is PATCH /api/v1/local-ai/settings.
type Settings struct {
	URL string `json:"url"`
}

// nameRE is an Ollama model name: optional registry and namespace parts,
// the model, and an optional tag ("qwen3:14b", "hf.co/user/repo:Q4_K_M").
var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*){0,3}(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?$`)

// NormalizeName checks a model name and gives it the tag Ollama would
// ("qwen3" is "qwen3:latest"), so the same model is one download.
func NormalizeName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxNameLen || !nameRE.MatchString(s) || strings.Contains(s, "..") {
		return "", fmt.Errorf("%w: %q is not a model name; use the form name:tag, such as qwen3:14b", ErrInput, s)
	}
	if !strings.Contains(s[strings.LastIndex(s, "/")+1:], ":") {
		s += ":latest"
	}
	return s, nil
}

// NormalizeURL checks an Ollama address: http or https, a host, no
// credentials, query or path.
func NormalizeURL(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	bad := err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != ""
	if bad {
		return "", fmt.Errorf("%w: the address must look like %s", ErrInput, DefaultURL)
	}
	return u.Scheme + "://" + u.Host, nil
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.DiscardHandler)
}

func (s *Service) publish(typ string, d any) {
	if s.Publish != nil {
		s.Publish(typ, d)
	}
}

// URL is the Ollama address in use.
func (s *Service) URL(ctx context.Context) string {
	if s.St != nil {
		if v, ok, _ := s.St.Setting(ctx, SettingURL); ok && v != "" {
			return v
		}
	}
	return DefaultURL
}

// SetSettings changes the Ollama address ("" goes back to DefaultURL).
func (s *Service) SetSettings(ctx context.Context, in Settings) (Settings, error) {
	v := ""
	if strings.TrimSpace(in.URL) != "" {
		var err error
		if v, err = NormalizeURL(in.URL); err != nil {
			return Settings{}, err
		}
	}
	if v == DefaultURL {
		v = ""
	}
	if err := s.St.SetSetting(ctx, SettingURL, v); err != nil {
		return Settings{}, err
	}
	s.publish(EventChanged, nil)
	return Settings{URL: s.URL(ctx)}, nil
}

func (s *Service) client(base string) *Client {
	return &Client{BaseURL: base, HTTP: s.HTTP}
}

// Status asks Ollama what it has. Ollama missing is not an error: Reachable
// is false and Error says why.
func (s *Service) Status(ctx context.Context) Status {
	st := Status{Runtime: "ollama", URL: s.URL(ctx), DefaultURL: DefaultURL, Models: []Model{}, Loaded: []Loaded{}, Pulls: s.Pulls()}
	c := s.client(st.URL)
	v, err := c.Version(ctx)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Reachable, st.Version = true, v
	if st.Models, err = c.Models(ctx); err != nil {
		st.Models, st.Error = []Model{}, err.Error()
	}
	// The context copies for sessions are Brine's own (sessions.go).
	st.Models = slices.DeleteFunc(st.Models, func(m Model) bool { return IsContextModel(m.Name) })
	slices.SortFunc(st.Models, func(a, b Model) int { return strings.Compare(a.Name, b.Name) })
	if l, err := c.Loaded(ctx); err == nil {
		st.Loaded = l
	}
	return st
}

// Delete removes an installed model.
func (s *Service) Delete(ctx context.Context, name string) error {
	n, err := NormalizeName(name)
	if err != nil {
		return err
	}
	c := s.client(s.URL(ctx))
	if err := c.Delete(ctx, n); err != nil {
		if errors.Is(err, ErrModelMissing) {
			return fmt.Errorf("%w: %s is not installed", ErrNotFound, n)
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// Its context copy (sessions.go) shares the weights: without it they
	// would stay on disk. It may not exist.
	if !IsContextModel(n) {
		_ = c.Delete(ctx, ContextModel(n))
	}
	s.log().Info("local model removed", "model", n)
	s.publish(EventChanged, nil)
	return nil
}

// Pulls lists the downloads: waiting, running, and recently finished.
func (s *Service) Pulls() []PullStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PullStatus, 0, len(s.pulls))
	for _, p := range s.pulls {
		out = append(out, p.PullStatus)
	}
	return out
}

func active(state string) bool { return state == PullQueued || state == PullRunning }

// StartPull queues a download. Asking again for one already waiting or
// running returns it unchanged. Ollama must answer first, so a typo in the
// address fails now rather than in the queue.
func (s *Service) StartPull(ctx context.Context, name string) (PullStatus, error) {
	n, err := NormalizeName(name)
	if err != nil {
		return PullStatus{}, err
	}
	base := s.URL(ctx)
	if _, err := s.client(base).Version(ctx); err != nil {
		return PullStatus{}, fmt.Errorf("%w at %s: %v", ErrUnavailable, base, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	waiting := 0
	for _, p := range s.pulls {
		if active(p.State) {
			if p.Name == n {
				return p.PullStatus, nil
			}
			waiting++
		}
	}
	if waiting >= maxQueued {
		return PullStatus{}, ErrFull
	}
	// A new try replaces the old finished one.
	s.pulls = slices.DeleteFunc(s.pulls, func(p *pull) bool { return p.Name == n })
	now := time.Now()
	p := &pull{PullStatus: PullStatus{Name: n, State: PullQueued, StartedAt: now, UpdatedAt: now}, url: base}
	s.pulls = append(s.pulls, p)
	s.trimLocked()
	if !s.working {
		s.working = true
		go s.work()
	}
	s.publish(EventPull, p.PullStatus)
	return p.PullStatus, nil
}

// CancelPull stops a waiting or running download, or forgets a finished one.
func (s *Service) CancelPull(name string) (PullStatus, error) {
	n, err := NormalizeName(name)
	if err != nil {
		return PullStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.pulls, func(p *pull) bool { return p.Name == n })
	if i < 0 {
		return PullStatus{}, fmt.Errorf("%w: no download of %s", ErrNotFound, n)
	}
	p := s.pulls[i]
	switch p.State {
	case PullQueued:
		p.State, p.UpdatedAt = PullCanceled, time.Now()
		s.publish(EventPull, p.PullStatus)
	case PullRunning:
		p.cancel() // the worker records the end
	default:
		s.pulls = slices.Delete(s.pulls, i, i+1)
	}
	return p.PullStatus, nil
}

// trimLocked keeps only the latest maxFinished finished downloads.
func (s *Service) trimLocked() {
	done := 0
	for i := len(s.pulls) - 1; i >= 0; i-- {
		if !active(s.pulls[i].State) {
			if done++; done > maxFinished {
				s.pulls = slices.Delete(s.pulls, i, i+1)
			}
		}
	}
}

// work runs the queued downloads, one at a time, until none is left.
func (s *Service) work() {
	for {
		s.mu.Lock()
		i := slices.IndexFunc(s.pulls, func(p *pull) bool { return p.State == PullQueued })
		if i < 0 {
			s.working = false
			s.mu.Unlock()
			return
		}
		p := s.pulls[i]
		ctx, cancel := context.WithCancel(context.Background())
		p.cancel, p.State, p.UpdatedAt, p.layers = cancel, PullRunning, time.Now(), map[string][2]int64{}
		s.publish(EventPull, p.PullStatus)
		s.mu.Unlock()

		err := s.client(p.url).Pull(ctx, p.Name, func(l PullLine) { s.progress(p, l) })

		s.mu.Lock()
		p.cancel, p.UpdatedAt = nil, time.Now()
		switch {
		case ctx.Err() != nil:
			p.State = PullCanceled
		case err != nil:
			p.State, p.Error = PullFailed, strings.TrimPrefix(err.Error(), "ollama: ")
			if errors.Is(err, ErrModelMissing) {
				p.Error = "Ollama has no model called " + p.Name + "; check the name on ollama.com/library"
			}
		default:
			p.State, p.Status = PullDone, "success"
			if p.Total > 0 {
				p.Completed = p.Total
			}
		}
		cancel()
		st := p.PullStatus
		s.trimLocked()
		s.mu.Unlock()
		s.log().Info("local model download ended", "model", st.Name, "state", st.State, "error", st.Error)
		s.publish(EventPull, st)
		if st.State == PullDone {
			s.publish(EventChanged, nil)
		}
	}
}

// progress folds one line into the download's totals. The model's layers
// appear one by one, so the total grows a little as they do.
func (s *Service) progress(p *pull, l PullLine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Each layer has its own status ("pulling 3f2a…"); downloading them is
	// one step, and only a new step or the time decide when to tell the UI.
	changed := step(l) != p.step
	p.Status, p.step = l.Status, step(l)
	if l.Digest != "" && l.Total > 0 {
		p.layers[l.Digest] = [2]int64{min(l.Completed, l.Total), l.Total}
		p.Completed, p.Total = 0, 0
		for _, v := range p.layers {
			p.Completed += v[0]
			p.Total += v[1]
		}
	}
	now := time.Now()
	p.UpdatedAt = now
	if changed || now.Sub(p.sent) >= publishGap {
		p.sent = now
		s.publish(EventPull, p.PullStatus)
	}
}

// CatalogModel is one recommended model with its estimate here.
type CatalogModel struct {
	CatalogEntry
	Fit       Fit  `json:"fit"`
	Installed bool `json:"installed"`
}

// CatalogView is GET /api/v1/local-ai/catalog.
type CatalogView struct {
	// Machine is this computer as the estimate sees it (nil: not known).
	Machine      *Machine       `json:"machine"`
	MachineError string         `json:"machine_error,omitempty"`
	Context      int            `json:"context"`
	Checked      string         `json:"checked"`
	Models       []CatalogModel `json:"models"`
}

// FitView is POST /api/v1/local-ai/fit.
type FitView struct {
	Name  string `json:"name"`
	Facts Facts  `json:"facts"`
	Fit   Fit    `json:"fit"`
	// Source is where the facts came from: "catalog" or "registry".
	Source string `json:"source"`
}

const (
	factsTTL   = time.Hour
	maxFacts   = 200
	lookupTime = 30 * time.Second
)

type cachedFacts struct {
	f  Facts
	at time.Time
}

// machine asks the hardware detection, with the GPU budget applied.
func (s *Service) machine(ctx context.Context) (*Machine, error) {
	if s.Machine == nil {
		return nil, errors.New("hardware detection is not available")
	}
	m, err := s.Machine(ctx)
	if err != nil {
		return nil, err
	}
	b := m.Budget()
	return &b, nil
}

// Catalog lists the recommended models with how each would run here.
func (s *Service) Catalog(ctx context.Context) (CatalogView, error) {
	c, err := LoadCatalog()
	if err != nil {
		return CatalogView{}, err
	}
	v := CatalogView{Context: DefaultContext, Checked: c.Checked, Models: make([]CatalogModel, 0, len(c.Models))}
	if v.Machine, err = s.machine(ctx); err != nil {
		v.MachineError = err.Error()
	}
	installed := map[string]bool{}
	if ms, err := s.client(s.URL(ctx)).Models(ctx); err == nil {
		for _, m := range ms {
			installed[m.Name] = true
		}
	}
	for _, e := range c.Models {
		v.Models = append(v.Models, CatalogModel{CatalogEntry: e, Fit: Estimate(e.Facts, v.Machine, DefaultContext), Installed: installed[e.Name]})
	}
	return v, nil
}

// FitFor estimates any model by name: from the catalog when it is there,
// else from its registry (only the Ollama library and Hugging Face).
func (s *Service) FitFor(ctx context.Context, name string) (FitView, error) {
	n, err := NormalizeName(name)
	if err != nil {
		return FitView{}, err
	}
	v := FitView{Name: n, Source: "catalog"}
	if c, err := LoadCatalog(); err == nil {
		if i := slices.IndexFunc(c.Models, func(e CatalogEntry) bool { return e.Name == n }); i >= 0 {
			v.Facts = c.Models[i].Facts
		}
	}
	if v.Facts.SizeBytes == 0 {
		v.Source = "registry"
		if v.Facts, err = s.lookup(ctx, n); err != nil {
			return FitView{}, err
		}
	}
	m, _ := s.machine(ctx)
	v.Fit = Estimate(v.Facts, m, DefaultContext)
	return v, nil
}

// lookup reads a model's facts from its registry, remembering them a while.
func (s *Service) lookup(ctx context.Context, name string) (Facts, error) {
	s.mu.Lock()
	if c, ok := s.facts[name]; ok && time.Since(c.at) < factsTTL {
		s.mu.Unlock()
		return c.f, nil
	}
	s.mu.Unlock()
	reg := s.Registry
	if reg == nil {
		reg = &Registry{}
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	f, err := reg.Lookup(ctx, name)
	switch {
	case errors.Is(err, ErrModelMissing):
		return Facts{}, fmt.Errorf("%w: the registry has no model called %s", ErrNotFound, name)
	case errors.Is(err, ErrNoRegistry):
		return Facts{}, fmt.Errorf("%w: %v", ErrInput, err)
	case err != nil:
		return Facts{}, fmt.Errorf("%w: could not read %s from its registry: %v", ErrUnavailable, name, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.facts == nil || len(s.facts) >= maxFacts {
		s.facts = map[string]cachedFacts{}
	}
	s.facts[name] = cachedFacts{f, time.Now()}
	return f, nil
}
