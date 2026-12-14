package orch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// prURLRe matches the link gh prints for a pull request.
var prURLRe = regexp.MustCompile(`https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/\d+`)

// ParsePRURL finds a GitHub pull request link in gh's output.
func ParsePRURL(out string) string { return prURLRe.FindString(out) }

// repoSlugOf turns https://github.com/owner/repo.git into owner/repo.
func repoSlugOf(u string) string {
	u = strings.TrimSuffix(strings.TrimPrefix(u, "https://github.com/"), ".git")
	if strings.Count(u, "/") != 1 {
		return ""
	}
	return u
}

// PROptions is what the user typed into the pull request window.
type PROptions struct {
	Title string
	Body  string
	Draft bool
}

// notSignedIn tells whether gh's complaint is about its sign-in.
func notSignedIn(out string) bool {
	l := strings.ToLower(out)
	return strings.Contains(l, "gh auth login") || strings.Contains(l, "not logged in") ||
		strings.Contains(l, "bad credentials") || strings.Contains(l, "http 401") ||
		strings.Contains(l, "authentication failed") || strings.Contains(l, "requires authentication")
}

// OpenPR opens a pull request for a branch Push already published, and
// returns its link.
//
// gh does not run in the session's container: that container runs an
// untrusted CLI and holds no GitHub sign-in, which must not be handed to it.
// It runs in a short-lived container with only the sign-in mounted. gh is
// told the repository, branches and text, so it needs no clone at all.
func (p *Publisher) OpenPR(ctx context.Context, x store.Session, plan PublishPlan, o PROptions) (string, error) {
	if p.Remote == nil && (p.SignedIn == nil || !p.SignedIn(ctx)) {
		return "", errors.New("GitHub is not connected: sign in under Settings → Accounts → GitHub")
	}
	if plan.ToDefault {
		return "", fmt.Errorf("%s is the default branch; a pull request needs a branch of its own", plan.To)
	}
	repo := repoSlugOf(plan.Repo)
	if repo == "" {
		return "", errors.New("could not tell which GitHub repository this is")
	}
	title := strings.TrimSpace(o.Title)
	if title == "" || len(title) > 256 || strings.ContainsAny(title, "\r\n\x00") {
		return "", errors.New("the title is empty, too long, or has line breaks")
	}
	args := []string{"gh", "pr", "create", "--repo", repo, "--head", plan.To, "--title=" + title, "--body-file", "-"}
	if plan.Default != "" {
		args = append(args, "--base", plan.Default)
	}
	if o.Draft {
		args = append(args, "--draft")
	}

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "brine-l-" + hex.EncodeToString(b)
	var mounts []env.Mount
	if p.GitHubDir != "" {
		mounts = append(mounts, env.Mount{Source: p.GitHubDir, Target: "/home/brine/.config/gh"})
	}
	spec := env.Spec{
		Name: name, Image: p.Image, Hostname: "brine-publish",
		Labels:    map[string]string{env.LabelLogin: "publish", env.LabelInstance: p.Instance},
		Mounts:    mounts,
		Env:       map[string]string{"TERM": "dumb", "GH_PROMPT_DISABLED": "1", "NO_COLOR": "1"},
		Limits:    env.Limits{CPUs: 1, MemoryMB: 512, PIDs: 128},
		Cmd:       []string{"brine-launch", "init"},
		HomeTmpfs: true,
	}
	if err := p.Backend.Create(ctx, spec); err != nil {
		return "", fmt.Errorf("pull request container: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = p.Backend.Remove(cctx, name)
	}()
	r, err := p.Backend.Exec(ctx, name, args, env.ExecOpts{Timeout: 2 * time.Minute, Stdin: strings.NewReader(o.Body)})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(string(r.Stdout) + "\n" + string(r.Stderr))
	if u := ParsePRURL(out); u != "" && (r.Code == 0 || strings.Contains(out, "already exists")) {
		return u, nil
	}
	if r.Code == 0 {
		return "", fmt.Errorf("gh did not say where the pull request is: %s", lastLines(out, 3))
	}
	if notSignedIn(out) {
		return "", fmt.Errorf("GitHub is not signed in: %s", lastLines(out, 3))
	}
	if strings.Contains(out, "No commits between") {
		def := plan.Default
		if def == "" {
			def = "the default branch"
		}
		return "", nothingNew(plan.To, def)
	}
	return "", fmt.Errorf("could not open the pull request: %s", lastLines(out, 6))
}
