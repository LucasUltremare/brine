package update

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// A release install (scripts/get-release.sh) has no source checkout: just
// the binary in PREFIX/bin, stamped with its version. It updates from the
// repository's latest GitHub release: download the archive for this OS and
// CPU, check it against the release's SHA256SUMS, swap the binary, pull the
// new session image, restart.

// DefaultRepo is where releases come from (BRINE_REPO overrides it).
const DefaultRepo = "LucasUltremare/brine"

var semver = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// newer reports whether version a is later than b (both X.Y.Z).
func newer(a, b string) bool {
	ma, mb := semver.FindStringSubmatch(a), semver.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(ma[i])
		y, _ := strconv.Atoi(mb[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func (s *Service) repo() string {
	if r := os.Getenv("BRINE_REPO"); r != "" {
		return r
	}
	return DefaultRepo
}

func (s *Service) apiBase() string {
	if s.API != "" {
		return s.API
	}
	return "https://api.github.com"
}

func (s *Service) downloadBase() string {
	if s.Download != "" {
		return s.Download
	}
	return "https://github.com"
}

// isRelease reports whether this is a release build installed in a bin
// folder without a source checkout.
func (s *Service) isRelease() bool {
	if fi, err := os.Stat(filepath.Join(s.Src, ".git")); err == nil && fi.IsDir() {
		return false
	}
	_, _, inBin := s.prefix()
	return inBin && semver.MatchString(s.Version)
}

// errNotFound is GitHub's answer for what does not exist and for what is
// private.
var errNotFound = errors.New("not found")

func (s *Service) getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "brine/"+s.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

// fetchRelease returns the latest release's version and the subjects of the
// commits since this one (best effort).
func (s *Service) fetchRelease(ctx context.Context) (string, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var rel struct {
		Tag string `json:"tag_name"`
	}
	err := s.getJSON(ctx, s.apiBase()+"/repos/"+s.repo()+"/releases/latest", &rel)
	signed := errors.Is(err, errNotFound)
	if signed {
		if s.Signed == nil {
			return "", nil, fmt.Errorf("%s is private or has no release; start Brine and update from Settings → Updates, which can use your GitHub sign-in", s.repo())
		}
		if rel.Tag, err = s.Signed.LatestTag(ctx, s.repo()); err != nil {
			return "", nil, fmt.Errorf("%s is private or has no release: %w", s.repo(), err)
		}
	}
	if err != nil {
		return "", nil, fmt.Errorf("could not reach GitHub: %w", err)
	}
	latest := strings.TrimPrefix(rel.Tag, "v")
	if !semver.MatchString(latest) {
		return "", nil, fmt.Errorf("the latest release has an unexpected tag %q", rel.Tag)
	}
	var notes []string
	if newer(latest, s.Version) {
		if signed {
			subj, _ := s.Signed.Subjects(ctx, s.repo(), "v"+s.Version, rel.Tag)
			for i := len(subj) - 1; i >= 0 && len(notes) < 30; i-- {
				if l := strings.TrimSpace(subj[i]); l != "" {
					notes = append(notes, l)
				}
			}
			return latest, notes, nil
		}
		var cmp struct {
			Commits []struct {
				Commit struct {
					Message string `json:"message"`
				} `json:"commit"`
			} `json:"commits"`
		}
		if s.getJSON(ctx, s.apiBase()+"/repos/"+s.repo()+"/compare/v"+s.Version+"...v"+latest, &cmp) == nil {
			for i := len(cmp.Commits) - 1; i >= 0 && len(notes) < 30; i-- {
				subj, _, _ := strings.Cut(cmp.Commits[i].Commit.Message, "\n")
				if subj = strings.TrimSpace(subj); subj != "" {
					notes = append(notes, subj)
				}
			}
		}
	}
	return latest, notes, nil
}

// copyMax copies r into w, up to max bytes.
func copyMax(w io.Writer, r io.Reader, name string, max int64) error {
	n, err := io.Copy(w, io.LimitReader(r, max+1))
	if err == nil && n > max {
		err = fmt.Errorf("%s is larger than expected", name)
	}
	return err
}

// openRelease returns a function that copies a file of release tag into a
// writer, and one that cleans up. The files come from the public download
// links, or through the GitHub sign-in when those answer 404.
func (s *Service) openRelease(ctx context.Context, tag, sums, file string) (func(name string, w io.Writer, max int64) error, func(), error) {
	base := s.downloadBase() + "/" + s.repo() + "/releases/download/" + tag + "/"
	err := s.download(ctx, base+sums, io.Discard, 1<<16)
	if !errors.Is(err, errNotFound) || s.Signed == nil {
		return func(name string, w io.Writer, max int64) error { return s.download(ctx, base+name, w, max) }, func() {}, err
	}
	dir, err := s.Signed.DownloadRelease(ctx, s.repo(), tag, sums, file)
	if err != nil {
		return nil, nil, fmt.Errorf("could not download %s: %w", tag, err)
	}
	return func(name string, w io.Writer, max int64) error {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		defer f.Close()
		return copyMax(w, f, name, max)
	}, func() { _ = os.RemoveAll(dir) }, nil
}

// download fetches url into w, up to max bytes.
func (s *Service) download(ctx context.Context, url string, w io.Writer, max int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "brine/"+s.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s: %w", url, errNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return copyMax(w, resp.Body, url, max)
}

// installRelease replaces this binary with the latest release's and pulls
// its session image.
func (s *Service) installRelease(ctx context.Context, say func(string)) error {
	say("Getting the new version")
	latest, notes, err := s.fetchRelease(ctx)
	if err != nil {
		return err
	}
	s.change(func(st *State) { st.Latest, st.Notes = latest, notes })
	if !newer(latest, s.Version) {
		return fmt.Errorf("already on the latest release (%s)", s.Version)
	}
	tag := "v" + latest
	file := "brine_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"

	say("Downloading Brine " + latest)
	dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	get, clean, err := s.openRelease(dctx, tag, "SHA256SUMS", file)
	if err != nil {
		return err
	}
	defer clean()
	var sums strings.Builder
	if err := get("SHA256SUMS", &sums, 1<<16); err != nil {
		return err
	}
	want := ""
	for _, l := range strings.Split(sums.String(), "\n") {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(strings.TrimPrefix(f[1], "*"), "./") == file {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("SHA256SUMS of %s does not list %s", tag, file)
	}
	tmp, err := os.CreateTemp("", "brine-update-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if err := get(file, io.MultiWriter(tmp, h), 512<<20); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s does not match its checksum: the download is damaged or was changed", file)
	}
	s.logLine("checksum ok: " + file)

	say("Installing")
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	next := filepath.Join(filepath.Dir(s.Exe), ".brine.new")
	if err := extractBinary(tmp, next); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("cannot write to %s; update from a terminal instead: %s", filepath.Dir(s.Exe), s.releaseCommand())
		}
		return err
	}
	out, err := exec.CommandContext(ctx, next, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), latest) {
		os.Remove(next)
		return fmt.Errorf("the new brine does not run as expected: %v: %s", err, strings.TrimSpace(string(out)))
	}
	// Renamed over the running binary: Linux and macOS keep the old file
	// alive for this process.
	if err := os.Rename(next, s.Exe); err != nil {
		os.Remove(next)
		return fmt.Errorf("could not replace %s (%v); update from a terminal instead: %s", s.Exe, err, s.releaseCommand())
	}
	s.logLine(strings.TrimSpace(string(out)))

	// The new binary names its own session image. Brine also pulls it on
	// start; doing it now keeps the restart short.
	if img, err := exec.CommandContext(ctx, s.Exe, "image").Output(); err == nil && s.Runtime != "" {
		image := strings.TrimSpace(string(img))
		say("Pulling the session image " + image)
		cmd := exec.CommandContext(ctx, s.Runtime, "pull", image)
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err == nil {
			done := make(chan struct{})
			go func() {
				defer close(done)
				sc := bufio.NewScanner(pr)
				for sc.Scan() {
					s.logLine(sc.Text())
				}
			}()
			if err := cmd.Wait(); err != nil {
				s.logLine("could not pull it now (" + err.Error() + "); Brine pulls it on start")
			}
			pw.Close()
			<-done
		}
	}
	return nil
}

// releaseCommand is the get-release.sh line that installs the latest release
// over this binary, with its runtime and prefix.
func (s *Service) releaseCommand() string {
	cmd := "curl -fsSL https://raw.githubusercontent.com/" + s.repo() + "/main/scripts/get-release.sh | sh"
	var args []string
	if s.Runtime != "" {
		args = append(args, "--runtime", s.Runtime)
	}
	if prefix, _, ok := s.prefix(); ok {
		args = append(args, "--prefix", prefix)
	}
	if len(args) > 0 {
		cmd += " -s -- " + strings.Join(args, " ")
	}
	return cmd
}

// extractBinary writes the archive's "brine" file to dst (mode 0755).
func extractBinary(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		hd, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("the archive has no brine binary")
		}
		if err != nil {
			return err
		}
		if hd.Typeflag != tar.TypeReg || filepath.Base(hd.Name) != "brine" {
			continue
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(tr, 512<<20))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dst)
		}
		return err
	}
}
