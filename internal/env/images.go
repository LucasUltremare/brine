package env

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Every Brine release has a session image of its own, about 2.2 GB. After an
// update the older ones are only taking space.

var releaseImageRe = regexp.MustCompile(`^(\S+):(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// Where the releases' images are, and where they were up to 0.3.2, before the
// repository moved to Saltbe's organization.
const (
	releaseImages    = "ghcr.io/saltbe-dev/brine-base"
	oldReleaseImages = "ghcr.io/lucasultremare/brine-base"
)

// imageRepos are the repositories that hold the same releases as repo.
func imageRepos(repo string) []string {
	if repo == releaseImages {
		return []string{repo, oldReleaseImages}
	}
	return []string{repo}
}

// imageVersion splits REPO:X.Y.Z.
func imageVersion(ref string) (repo string, v []int, ok bool) {
	m := releaseImageRe.FindStringSubmatch(ref)
	if m == nil {
		return "", nil, false
	}
	v = make([]int, 3)
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+2])
	}
	return m[1], v, true
}

// oldImages picks what current makes useless: images of the same repository
// (or the one it moved from) older than the version before it. The current and the previous version
// stay, and so does anything newer, anything without an X.Y.Z tag and every
// other repository.
func oldImages(current string, local []string) []string {
	repo, cur, ok := imageVersion(current)
	if !ok {
		return nil
	}
	type image struct {
		ref string
		v   []int
	}
	var older []image
	for _, ref := range local {
		r, v, ok := imageVersion(ref)
		if ok && slices.Contains(imageRepos(repo), r) && slices.Compare(v, cur) < 0 {
			older = append(older, image{ref, v})
		}
	}
	slices.SortFunc(older, func(a, b image) int { return slices.Compare(b.v, a.v) })
	var out []string
	for i, x := range older {
		if i > 0 && !slices.Contains(out, x.ref) && x.ref != older[0].ref {
			out = append(out, x.ref)
		}
	}
	return out
}

// RemoveOldImages deletes the session images of earlier Brine releases,
// except the one before current. An image that any container uses, running
// or not, stays. Nothing is removed while current is not here.
func (o *OCI) RemoveOldImages(ctx context.Context, current string) (removed []string, err error) {
	repo, _, ok := imageVersion(current)
	if !ok {
		return nil, nil
	}
	if here, err := o.ImagePresent(ctx, current); err != nil || !here {
		return nil, err
	}
	var local []string
	for _, repo := range imageRepos(repo) {
		r, err := o.call(ctx, 30*time.Second, "images", "--format", "{{.Repository}}:{{.Tag}}", repo)
		if err != nil {
			return nil, err
		}
		if r.Code != 0 {
			return nil, failed("images", r)
		}
		local = append(local, strings.Fields(string(r.Stdout))...)
	}
	var problems []error
	for _, ref := range oldImages(current, local) {
		used, err := o.call(ctx, 30*time.Second, "ps", "--all", "--quiet", "--filter", "ancestor="+ref)
		if err != nil {
			return removed, err
		}
		if used.Code != 0 {
			return removed, failed("ps", used)
		}
		if strings.TrimSpace(string(used.Stdout)) != "" {
			continue
		}
		// Never forced: the runtime itself refuses an image in use.
		d, err := o.call(ctx, 5*time.Minute, "rmi", ref)
		if err != nil {
			return removed, err
		}
		if d.Code != 0 {
			problems = append(problems, failed("rmi "+ref, d))
			continue
		}
		removed = append(removed, ref)
	}
	return removed, errors.Join(problems...)
}
