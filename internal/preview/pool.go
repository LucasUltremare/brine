package preview

import (
	"sync"
	"time"
)

// poolIdle is how long a session keeps its preview port without use while
// another session needs one.
const poolIdle = 15 * time.Minute

// pool gives each session that previews a port of its own. A port given to
// another session gets a new generation, which ends every grant of the old.
type pool struct {
	ports []int

	mu        sync.Mutex
	bySession map[string]int
	slots     map[int]*slot
	gen       uint64
}

type slot struct {
	session string
	gen     uint64
	used    time.Time
	cleared map[string]bool // viewers whose browser storage was cleared for gen
}

func newPool(ports []int) *pool {
	p := &pool{ports: append([]int(nil), ports...), bySession: map[string]int{}, slots: map[int]*slot{}}
	for _, port := range ports {
		p.slots[port] = &slot{}
	}
	return p
}

// assign returns the session's port, giving it one when it has none: a free
// port, else the one longest unused among sessions not running or idle.
func (p *pool) assign(id string, now time.Time, running func(id string) bool) (int, uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if port, ok := p.bySession[id]; ok {
		sl := p.slots[port]
		sl.used = now
		return port, sl.gen, nil
	}
	best := 0
	for _, port := range p.ports {
		sl := p.slots[port]
		if sl.session == "" {
			best = port
			break
		}
		if now.Sub(sl.used) < poolIdle && running(sl.session) {
			continue
		}
		if best == 0 || sl.used.Before(p.slots[best].used) {
			best = port
		}
	}
	if best == 0 {
		return 0, 0, &Error{State: StateNoPort, Msg: message(StateNoPort, len(p.ports), "en")}
	}
	sl := p.slots[best]
	if sl.session != "" {
		delete(p.bySession, sl.session)
	}
	p.gen++
	sl.session, sl.gen, sl.used, sl.cleared = id, p.gen, now, nil
	p.bySession[id] = best
	return best, sl.gen, nil
}

// owner returns the session and generation that hold port.
func (p *pool) owner(port int) (string, uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sl, ok := p.slots[port]
	if !ok || sl.session == "" {
		return "", 0, false
	}
	return sl.session, sl.gen, true
}

// touch marks the port used.
func (p *pool) touch(port int, now time.Time) {
	p.mu.Lock()
	if sl, ok := p.slots[port]; ok {
		sl.used = now
	}
	p.mu.Unlock()
}

// clearOnce reports whether viewer's browser storage for this port's origin
// still has to be cleared for generation gen (its first entry after the port
// changed hands, or after the daemon started), and records it as done.
func (p *pool) clearOnce(port int, gen uint64, viewer string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	sl, ok := p.slots[port]
	if !ok || sl.gen != gen || sl.cleared[viewer] {
		return false
	}
	if sl.cleared == nil {
		sl.cleared = map[string]bool{}
	}
	sl.cleared[viewer] = true
	return true
}

func (p *pool) has(port int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.slots[port]
	return ok
}
