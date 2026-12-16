package session

import (
	"context"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/store"
)

// New sessions start from the newest code on the project's remote when the
// project's folder is only behind it (gitx.StartOf). The folder itself never
// moves: that is the Update button's job (orch.UpdateProject).

const (
	// remoteWait is how long a new session waits for the remote. Past it the
	// session starts from what was fetched before, and the fetch goes on for
	// the next one.
	remoteWait = 5 * time.Second
	// remoteFresh is how long an answer is good for.
	remoteFresh = 30 * time.Second
	// remoteRetry is how long a remote that could not be read is left alone,
	// so that working offline does not slow every session down.
	remoteRetry = 2 * time.Minute
)

// RemoteFetcher fetches origin's branch of a project's folder into
// refs/remotes/origin/branch, after the computer's own git failed with
// hostErr. It is orch.GitHubRepos.FetchTracking.
type RemoteFetcher func(ctx context.Context, project, dir, branch string, hostErr error) error

// SetRemoteFetcher sets what reads the remotes the computer's git cannot
// (nil: nothing does). Call it before sessions are created.
func (m *Manager) SetRemoteFetcher(f RemoteFetcher) { m.remote.fetch = f }

type remotes struct {
	fetch RemoteFetcher
	mu    sync.Mutex
	m     map[string]*remoteState // by project id
}

type remoteState struct {
	running chan struct{} // closed when the fetch under way ends; nil: none
	next    time.Time     // not asked again before
}

// startOf is where a new session of p begins, after a look at its remote.
func (m *Manager) startOf(ctx context.Context, p store.Project) gitx.Start {
	up, ok := m.git.OnDefault(ctx, p.HostPath)
	if !ok {
		return gitx.Start{} // the folder's own commit, whatever the remote has
	}
	if done := m.fetchRemote(p, up.Branch); done != nil {
		t := time.NewTimer(remoteWait)
		defer t.Stop()
		select {
		case <-done:
		case <-t.C:
		case <-ctx.Done():
		}
	}
	return m.git.StartOf(ctx, p.HostPath)
}

// fetchRemote fetches p's origin in the background, once at a time. The
// channel closes when it ends; nil means that the last answer is still good.
func (m *Manager) fetchRemote(p store.Project, branch string) <-chan struct{} {
	m.remote.mu.Lock()
	defer m.remote.mu.Unlock()
	if m.remote.m == nil {
		m.remote.m = map[string]*remoteState{}
	}
	st := m.remote.m[p.ID]
	if st == nil {
		st = &remoteState{}
		m.remote.m[p.ID] = st
	}
	if st.running != nil {
		return st.running
	}
	if time.Now().Before(st.next) {
		return nil
	}
	done := make(chan struct{})
	st.running = done
	m.spareWG.Add(1)
	go func() {
		defer m.spareWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := m.git.FetchOrigin(ctx, p.HostPath)
		if err != nil && m.remote.fetch != nil {
			err = m.remote.fetch(ctx, p.ID, p.HostPath, branch, err)
		}
		good := remoteFresh
		if err != nil {
			good = remoteRetry
		}
		m.remote.mu.Lock()
		st.running, st.next = nil, time.Now().Add(good)
		m.remote.mu.Unlock()
		close(done)
	}()
	return done
}
