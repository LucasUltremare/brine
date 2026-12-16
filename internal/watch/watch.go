// Package watch follows each project's remote and says when it has news: new
// commits on the default branch and on the branches that matter to the
// project (the ones its sessions work on, plus the patterns the user lists).
//
// It only reads. Each check is one `git ls-remote origin` in the project's
// folder on this computer (or, for a GitHub repository that its git cannot
// read, the same with the GitHub sign-in: ReadRemote): nothing is fetched, no ref is written, and session
// clones are never opened (gitx: host-side git never runs inside a session
// clone). A session's work cannot be changed by the watcher.
//
// It is off unless watch.enabled is on; off, it runs no git at all.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/store"
)

// Setting keys.
const (
	SettingEnabled  = "watch.enabled"
	SettingInterval = "watch.interval_minutes"
	SettingBranches = "watch.branches"
	// settingSeen holds the last branch heads seen, so a restart does not
	// forget what was already reported.
	settingSeen = "watch.seen"
)

// Interval limits, in minutes.
const (
	DefaultInterval = 15
	MinInterval     = 5
	MaxInterval     = 24 * 60
	maxPatterns     = 20
)

// Event is the event hub type of an Update.
const Event = "repo.updated"

// Update kinds.
const (
	KindMoved   = "moved"   // the branch has new commits (or was rewritten)
	KindNew     = "new"     // a relevant branch appeared on the remote
	KindDeleted = "deleted" // a branch that was being followed is gone
)

// ErrBusy: a check is already running.
var ErrBusy = errors.New("a check is already running")

// ErrInput: a bad setting.
var ErrInput = errors.New("bad watch setting")

// Store is what the watcher needs from Brine's database.
type Store interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
	Projects(ctx context.Context) ([]store.Project, error)
	Sessions(ctx context.Context, includeDeleted bool) ([]store.Session, error)
}

// Config is Settings → Projects → Watch the remote.
type Config struct {
	Enabled bool `json:"enabled"`
	// Interval is minutes between checks (MinInterval to MaxInterval).
	Interval int `json:"interval_minutes"`
	// Branches are extra branch patterns to follow (path.Match globs such
	// as "release/*"). The default branch and the sessions' branches are
	// always followed.
	Branches []string `json:"branches"`
}

// Update is one piece of news on a remote.
type Update struct {
	ProjectID string    `json:"project_id"`
	Project   string    `json:"project"`
	Branch    string    `json:"branch"`
	Default   bool      `json:"default"`
	Kind      string    `json:"kind"`
	Old       string    `json:"old,omitempty"`
	New       string    `json:"new,omitempty"`
	At        time.Time `json:"at"`
}

// ProjectStatus is the last check of one project.
type ProjectStatus struct {
	ProjectID     string            `json:"project_id"`
	Project       string            `json:"project"`
	Remote        string            `json:"remote,omitempty"` // without credentials
	DefaultBranch string            `json:"default_branch,omitempty"`
	Branches      map[string]string `json:"branches,omitempty"` // followed branch → head
	CheckedAt     time.Time         `json:"checked_at"`
	// Behind: the remote has commits for the branch the project's folder is
	// on that the folder does not have.
	Behind bool   `json:"behind,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Status is what GET /api/v1/watch shows.
type Status struct {
	Config    Config          `json:"config"`
	Checking  bool            `json:"checking"`
	LastCheck time.Time       `json:"last_check,omitzero"`
	NextCheck time.Time       `json:"next_check,omitzero"`
	Projects  []ProjectStatus `json:"projects"`
	Recent    []Update        `json:"recent"`
}

const (
	maxRecent = 50
	maxOutput = 16 << 20 // ls-remote output kept
)

// Watcher checks the remotes. Set St; the rest has defaults.
type Watcher struct {
	St Store
	// Git runs git (nil: the real one); GitBin is its path (default "git").
	Git    execx.Runner
	GitBin string
	// ReadRemote lists the branches of a project's remote that git could not
	// read (err says why), or returns the error to show (nil: show err).
	ReadRemote func(ctx context.Context, project, remote string, err error) (string, error)
	// Publish sends an Update to the event hub (nil: nowhere).
	Publish func(typ string, d any)
	Log     *slog.Logger
	// Now is the clock (nil: time.Now).
	Now func() time.Time

	mu       sync.Mutex
	checking bool
	last     time.Time
	projects map[string]ProjectStatus
	recent   []Update
	seen     map[string]map[string]string // project id → branch → head
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Watcher) warn(msg string, args ...any) {
	if w.Log != nil {
		w.Log.Warn(msg, args...)
	}
}

// Config reads the settings with their defaults (off, every 15 minutes).
func (w *Watcher) Config(ctx context.Context) Config {
	c := Config{Interval: DefaultInterval, Branches: []string{}}
	if v, ok, _ := w.St.Setting(ctx, SettingEnabled); ok {
		c.Enabled = v == "true"
	}
	if v, ok, _ := w.St.Setting(ctx, SettingInterval); ok {
		if n, err := strconv.Atoi(v); err == nil && n >= MinInterval && n <= MaxInterval {
			c.Interval = n
		}
	}
	if v, ok, _ := w.St.Setting(ctx, SettingBranches); ok && v != "" {
		var b []string
		if json.Unmarshal([]byte(v), &b) == nil {
			c.Branches = b
		}
	}
	return c
}

// Patch is a partial change to Config.
type Patch struct {
	Enabled  *bool     `json:"enabled"`
	Interval *int      `json:"interval_minutes"`
	Branches *[]string `json:"branches"`
}

// SetConfig validates and saves p, all or nothing.
func (w *Watcher) SetConfig(ctx context.Context, p Patch) (Config, error) {
	var branches []string
	if p.Interval != nil && (*p.Interval < MinInterval || *p.Interval > MaxInterval) {
		return Config{}, fmt.Errorf("%w: the interval must be %d to %d minutes", ErrInput, MinInterval, MaxInterval)
	}
	if p.Branches != nil {
		var err error
		if branches, err = cleanPatterns(*p.Branches); err != nil {
			return Config{}, err
		}
	}
	if p.Interval != nil {
		if err := w.St.SetSetting(ctx, SettingInterval, strconv.Itoa(*p.Interval)); err != nil {
			return Config{}, err
		}
	}
	if p.Branches != nil {
		b, _ := json.Marshal(branches)
		if err := w.St.SetSetting(ctx, SettingBranches, string(b)); err != nil {
			return Config{}, err
		}
	}
	if p.Enabled != nil {
		if err := w.St.SetSetting(ctx, SettingEnabled, strconv.FormatBool(*p.Enabled)); err != nil {
			return Config{}, err
		}
	}
	return w.Config(ctx), nil
}

var patternRe = regexp.MustCompile(`^[A-Za-z0-9._/*?\[\]-]{1,100}$`)

func cleanPatterns(in []string) ([]string, error) {
	out := []string{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || slices.Contains(out, p) {
			continue
		}
		if !patternRe.MatchString(p) {
			return nil, fmt.Errorf("%w: %q is not a branch pattern", ErrInput, p)
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("%w: %q is not a branch pattern", ErrInput, p)
		}
		out = append(out, p)
	}
	if len(out) > maxPatterns {
		return nil, fmt.Errorf("%w: at most %d branch patterns", ErrInput, maxPatterns)
	}
	return out, nil
}

// Status is the watcher as the UI shows it.
func (w *Watcher) Status(ctx context.Context) Status {
	c := w.Config(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	s := Status{Config: c, Checking: w.checking, LastCheck: w.last, Projects: []ProjectStatus{}, Recent: slices.Clone(w.recent)}
	if s.Recent == nil {
		s.Recent = []Update{}
	}
	if c.Enabled {
		s.NextCheck = w.last.Add(time.Duration(c.Interval) * time.Minute)
		if w.last.IsZero() {
			s.NextCheck = time.Time{}
		}
	}
	for _, p := range w.projects {
		s.Projects = append(s.Projects, p)
	}
	slices.SortFunc(s.Projects, func(a, b ProjectStatus) int { return strings.Compare(a.Project, b.Project) })
	return s
}

// Run checks every configured interval while the watcher is on. It looks at
// the settings every tick, so turning it on, off or changing the interval
// needs no restart. Off, it does nothing.
func (w *Watcher) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if c := w.Config(ctx); c.Enabled && w.due(c) {
			if _, err := w.Check(ctx); err != nil && !errors.Is(err, ErrBusy) && ctx.Err() == nil {
				w.warn("watching the remotes", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Watcher) due(c Config) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last.IsZero() || !w.now().Before(w.last.Add(time.Duration(c.Interval)*time.Minute))
}

// Check looks at every project's remote once and returns the news. The
// first look at a project only remembers where its branches are.
func (w *Watcher) Check(ctx context.Context) ([]Update, error) {
	w.mu.Lock()
	if w.checking {
		w.mu.Unlock()
		return nil, ErrBusy
	}
	w.checking = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.checking = false
		w.last = w.now()
		w.mu.Unlock()
	}()

	if err := w.loadSeen(ctx); err != nil {
		return nil, err
	}
	projects, err := w.St.Projects(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := w.St.Sessions(ctx, false)
	if err != nil {
		return nil, err
	}
	sessionBranches := map[string][]string{}
	for _, s := range sessions {
		if s.Branch != "" && s.Status != store.StatusTrashed && s.Status != store.StatusDeleted {
			sessionBranches[s.ProjectID] = append(sessionBranches[s.ProjectID], s.Branch)
		}
	}
	patterns := w.Config(ctx).Branches

	var news []Update
	statuses := map[string]ProjectStatus{}
	for _, p := range projects {
		if ctx.Err() != nil {
			return news, ctx.Err()
		}
		ps, up := w.checkProject(ctx, p, sessionBranches[p.ID], patterns)
		statuses[p.ID] = ps
		news = append(news, up...)
	}

	w.mu.Lock()
	// Projects that were removed are forgotten.
	for id := range w.seen {
		if _, ok := statuses[id]; !ok {
			delete(w.seen, id)
		}
	}
	w.projects = statuses
	w.recent = append(slices.Clone(news), w.recent...)
	if len(w.recent) > maxRecent {
		w.recent = w.recent[:maxRecent]
	}
	seen, _ := json.Marshal(w.seen)
	w.mu.Unlock()
	if err := w.St.SetSetting(ctx, settingSeen, string(seen)); err != nil {
		w.warn("saving what the watcher saw", "err", err)
	}
	for _, u := range news {
		if w.Publish != nil {
			w.Publish(Event, u)
		}
	}
	return news, nil
}

func (w *Watcher) loadSeen(ctx context.Context) error {
	w.mu.Lock()
	loaded := w.seen != nil
	w.mu.Unlock()
	if loaded {
		return nil
	}
	seen := map[string]map[string]string{}
	if v, ok, err := w.St.Setting(ctx, settingSeen); err != nil {
		return err
	} else if ok && v != "" {
		if json.Unmarshal([]byte(v), &seen) != nil {
			seen = map[string]map[string]string{}
		}
	}
	w.mu.Lock()
	if w.seen == nil {
		w.seen = seen
	}
	w.mu.Unlock()
	return nil
}

func (w *Watcher) checkProject(ctx context.Context, p store.Project, sessionBranches, patterns []string) (ProjectStatus, []Update) {
	ps := ProjectStatus{ProjectID: p.ID, Project: p.Name, CheckedAt: w.now()}
	url, err := w.git(ctx, 15*time.Second, "-C", p.HostPath, "remote", "get-url", "origin")
	if err != nil {
		ps.Error = "no origin remote"
		return ps, nil
	}
	ps.Remote = StripCredentials(strings.TrimSpace(url))
	out, err := w.git(ctx, 60*time.Second, "-C", p.HostPath, "ls-remote", "--symref", "origin", "HEAD", "refs/heads/*")
	if err != nil && w.ReadRemote != nil {
		out, err = w.ReadRemote(ctx, p.ID, strings.TrimSpace(url), err)
	}
	if err != nil {
		ps.Error = StripCredentials(err.Error())
		return ps, nil
	}
	def, heads := ParseLsRemote(out)
	ps.DefaultBranch = def
	ps.Behind = w.behind(ctx, p.HostPath, heads)

	follow := func(b string) bool {
		if b == def || slices.Contains(sessionBranches, b) {
			return true
		}
		for _, pat := range patterns {
			if ok, _ := path.Match(pat, b); ok {
				return true
			}
		}
		return false
	}
	now := map[string]string{}
	for b, sha := range heads {
		if follow(b) {
			now[b] = sha
		}
	}
	ps.Branches = now

	w.mu.Lock()
	before, known := w.seen[p.ID]
	w.seen[p.ID] = now
	w.mu.Unlock()
	if !known {
		return ps, nil // first look: remember only
	}
	var news []Update
	at := w.now()
	for b, sha := range now {
		old, had := before[b]
		switch {
		case !had:
			news = append(news, Update{ProjectID: p.ID, Project: p.Name, Branch: b, Default: b == def, Kind: KindNew, New: sha, At: at})
		case old != sha:
			news = append(news, Update{ProjectID: p.ID, Project: p.Name, Branch: b, Default: b == def, Kind: KindMoved, Old: old, New: sha, At: at})
		}
	}
	for b, old := range before {
		if _, still := heads[b]; !still {
			news = append(news, Update{ProjectID: p.ID, Project: p.Name, Branch: b, Kind: KindDeleted, Old: old, At: at})
		}
	}
	slices.SortFunc(news, func(a, b Update) int { return strings.Compare(a.Branch, b.Branch) })
	return ps, news
}

// Updated notes that a project's folder just caught up with its remote.
func (w *Watcher) Updated(projectID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ps, ok := w.projects[projectID]; ok {
		ps.Behind, ps.Error = false, ""
		w.projects[projectID] = ps
	}
}

// behind reports whether heads has something new for the branch checked out
// in dir. A commit the folder does not know makes merge-base fail: new too.
func (w *Watcher) behind(ctx context.Context, dir string, heads map[string]string) bool {
	if len(heads) == 0 {
		return false
	}
	branch, err := w.git(ctx, 15*time.Second, "-C", dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return false
	}
	head := heads[strings.TrimSpace(branch)]
	if head == "" {
		return false
	}
	_, err = w.git(ctx, 15*time.Second, "-C", dir, "merge-base", "--is-ancestor", head, "HEAD")
	return err != nil
}

// ParseLsRemote reads `git ls-remote --symref` output: the default branch
// (from "ref: refs/heads/X	HEAD") and every branch head.
func ParseLsRemote(out string) (def string, heads map[string]string) {
	heads = map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		left, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		if target, isSym := strings.CutPrefix(left, "ref: "); isSym {
			if ref == "HEAD" {
				def = strings.TrimPrefix(target, "refs/heads/")
			}
			continue
		}
		if b, isHead := strings.CutPrefix(ref, "refs/heads/"); isHead && b != "" {
			heads[b] = left
		}
	}
	return def, heads
}

var credRe = regexp.MustCompile(`://[^/@\s]+@`)

// StripCredentials removes user:password@ from URLs in s.
func StripCredentials(s string) string { return credRe.ReplaceAllString(s, "://") }

func (w *Watcher) git(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	run := w.Git
	if run == nil {
		run = execx.OS{}
	}
	bin := w.GitBin
	if bin == "" {
		bin = "git"
	}
	// Never ask: no terminal prompt, no credential manager window, no SSH
	// password prompt. The user's own credential helpers still work.
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_ASKPASS=", "SSH_ASKPASS=")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	r, err := run.Run(ctx, bin, args, execx.Opts{Timeout: timeout, Env: env, MaxBytes: maxOutput})
	if err != nil {
		return "", err
	}
	if r.Truncated {
		// A cut list would make branches look deleted.
		return "", errors.New("git " + args[2] + ": too many branches on the remote")
	}
	if r.Code != 0 {
		msg := strings.TrimSpace(string(r.Stderr))
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		if r.TimedOut {
			msg = "timed out"
		}
		if msg == "" {
			msg = "exit " + strconv.Itoa(r.Code)
		}
		return "", errors.New("git " + args[2] + ": " + msg)
	}
	return string(r.Stdout), nil
}
