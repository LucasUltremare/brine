package preview

import (
	"net/http"
	"strings"
	"sync"
)

// Cookies belong to a host, not to a port: the browser sends every cookie
// of the host to every preview port, Brine's own, other sessions' sites and
// any other service on that host name (a notebook, a dashboard). The site
// gets only its own:
//
//   - A cookie it sets HttpOnly is renamed into a namespace of its preview
//     port and generation (salted per daemon run, so not guessable). Page
//     scripts cannot read HttpOnly cookies, so the site does not notice.
//   - A cookie it sets readable by scripts keeps its name (scripts of every
//     port can read it anyway, and the site's own may need it, such as an
//     XSRF token); the proxy notes the name.
//   - A request carries only the namespace's cookies, named back, and the
//     noted names. Cookies made only by page scripts do not reach the server.
//
// Domain attributes are dropped, so every cookie stays on its host.
// Brine's own cookies (brine_*) are never sent nor set.

// nsPrefix starts every namespaced name; the site may not use it.
const nsPrefix = "bpv"

// maxSiteCookies bounds the noted names of one port and generation.
const maxSiteCookies = 256

type cookieNames struct {
	mu    sync.Mutex
	names map[string]map[string]bool // namespace -> names set readable
}

func (c *cookieNames) note(ns, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.names == nil {
		c.names = map[string]map[string]bool{}
	}
	m := c.names[ns]
	if m == nil {
		m = map[string]bool{}
		c.names[ns] = m
	}
	if len(m) < maxSiteCookies {
		m[name] = true
	}
}

func (c *cookieNames) has(ns, name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.names[ns][name]
}

// forget drops the names of namespaces no port uses any more.
func (c *cookieNames) forget(keep map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ns := range c.names {
		if !keep[ns] {
			delete(c.names, ns)
		}
	}
}

// namespace is the cookie namespace of a preview port and generation.
func (s *Service) namespace(pport int, gen uint64) string {
	return nsPrefix + hashKey(s.salt + "\x00" + itoa(pport) + "\x00" + itoa(int(gen)))[:12] + "_"
}

// splitPrefix separates a cookie name's __Host- or __Secure- prefix, which
// the browser enforces and which must stay in front.
func splitPrefix(name string) (string, string) {
	for _, p := range []string{"__Host-", "__Secure-"} {
		if len(name) > len(p) && strings.EqualFold(name[:len(p)], p) {
			return name[:len(p)], name[len(p):]
		}
	}
	return "", name
}

// brineCookie: Brine's own cookie and the preview's, never the site's to
// read or set.
func brineCookie(name string) bool {
	_, n := splitPrefix(name)
	return strings.HasPrefix(strings.ToLower(n), "brine_")
}

// reserved: names the site may not set itself.
func reserved(name string) bool {
	_, n := splitPrefix(name)
	return brineCookie(name) || strings.HasPrefix(strings.ToLower(n), nsPrefix)
}

// requestCookies keeps, of r's cookies, those of the site at ns.
func (s *Service) requestCookies(r *http.Request, ns string) {
	cs := r.Cookies()
	r.Header.Del("Cookie")
	var keep []string
	for _, c := range cs {
		pre, n := splitPrefix(c.Name)
		switch {
		case brineCookie(c.Name):
		case strings.HasPrefix(n, ns) && len(n) > len(ns):
			keep = append(keep, pre+n[len(ns):]+"="+c.Value)
		case !reserved(c.Name) && s.siteCookies.has(ns, c.Name):
			keep = append(keep, c.Name+"="+c.Value)
		}
	}
	if len(keep) > 0 {
		r.Header.Set("Cookie", strings.Join(keep, "; "))
	}
}

// responseCookies rewrites the site's Set-Cookie lines for ns.
func (s *Service) responseCookies(h http.Header, ns string) {
	lines := h.Values("Set-Cookie")
	h.Del("Set-Cookie")
	for _, line := range lines {
		if out, ok := s.setCookie(line, ns); ok {
			h.Add("Set-Cookie", out)
		}
	}
}

func (s *Service) setCookie(line, ns string) (string, bool) {
	parts := strings.Split(line, ";")
	name, value, ok := strings.Cut(parts[0], "=")
	name = strings.TrimSpace(name)
	if !ok || name == "" || reserved(name) {
		return "", false
	}
	attrs := make([]string, 0, len(parts))
	httpOnly := false
	for _, a := range parts[1:] {
		k, _, _ := strings.Cut(a, "=")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "domain":
			continue
		case "httponly":
			httpOnly = true
		}
		attrs = append(attrs, a)
	}
	if httpOnly {
		pre, n := splitPrefix(name)
		name = pre + ns + n
	} else {
		s.siteCookies.note(ns, name)
	}
	return strings.Join(append([]string{name + "=" + value}, attrs...), ";"), true
}
