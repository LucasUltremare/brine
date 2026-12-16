package preview

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strings"
)

// Messages of every state, in the languages the UI has. The UI shows its
// own texts over the frame; these are for a preview opened in its own tab.
var messages = map[string]map[string]string{
	"en": {
		StateNoServer:    "No web server is running in this session yet. Start one in the terminal (for example npm run dev); the preview opens by itself when it is up.",
		StatePortClosed:  "Nothing is listening on port %d any more. Choose another port in Brine, or start the server again.",
		StateStarting:    "The server on port %d is starting. The preview opens by itself when it answers.",
		StateSessionOff:  "This session is paused or stopped. Resume it in Brine to see the preview.",
		StateCreating:    "This session is starting. The preview opens by itself when it is ready.",
		StateRestarting:  "The session's container is not running right now. Trying again…",
		StateLost:        "Brine lost the connection to the session. Trying again…",
		StateOldImage:    "This session was created from an older image without the preview. Create a new session to use it.",
		StateBusy:        "Too many connections to this session at once. Trying again…",
		StateExpired:     "This preview link has expired. Open the preview again from Brine.",
		StateFrameDenied: "This site does not allow being shown inside another page. Open it in a new tab.",
		StateNoPort:      "All %d preview ports are in use by other sessions. Close a preview or stop a session, then try again.",
		StateViewOnly:    "This device can only watch, and previews are off for watching devices: clicking in a site can change its data.",
		StateUnavailable: "The preview is not available at this address. Open Brine on this computer, on your local network or over Tailscale.",
	},
	"pt": {
		StateNoServer:    "Nenhum servidor web está rodando nesta sessão. Inicie um no terminal (por exemplo npm run dev); o preview abre sozinho quando ele subir.",
		StatePortClosed:  "Nada está escutando na porta %d agora. Escolha outra porta no Brine ou inicie o servidor de novo.",
		StateStarting:    "O servidor na porta %d está subindo. O preview abre sozinho quando ele responder.",
		StateSessionOff:  "Esta sessão está pausada ou parada. Retome-a no Brine para ver o preview.",
		StateCreating:    "Esta sessão está iniciando. O preview abre sozinho quando ela estiver pronta.",
		StateRestarting:  "O container da sessão não está rodando agora. Tentando de novo…",
		StateLost:        "O Brine perdeu a conexão com a sessão. Tentando de novo…",
		StateOldImage:    "Esta sessão foi criada com uma imagem antiga, sem o preview. Crie uma nova sessão para usá-lo.",
		StateBusy:        "Conexões demais com esta sessão ao mesmo tempo. Tentando de novo…",
		StateExpired:     "Este link do preview expirou. Abra o preview de novo pelo Brine.",
		StateFrameDenied: "Este site não permite ser mostrado dentro de outra página. Abra-o em outra aba.",
		StateNoPort:      "Todas as %d portas de preview estão em uso por outras sessões. Feche um preview ou pare uma sessão e tente de novo.",
		StateViewOnly:    "Este aparelho só pode assistir, e o preview está desligado para esses aparelhos: clicar num site pode mudar seus dados.",
		StateUnavailable: "O preview não está disponível neste endereço. Abra o Brine neste computador, na rede local ou pelo Tailscale.",
	},
}

func message(state string, n int, lang string) string {
	m := messages[lang]
	if m == nil {
		m = messages["en"]
	}
	t := m[state]
	if t == "" {
		t = messages["en"][StateLost]
	}
	if strings.Contains(t, "%d") {
		t = strings.Replace(t, "%d", itoa(n), 1)
	}
	return t
}

func lang(r *http.Request) string {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "pt") {
		return "pt"
	}
	return "en"
}

// retries: states that can clear up by themselves.
var retries = map[string]bool{
	StateNoServer: true, StatePortClosed: true, StateStarting: true, StateSessionOff: true, StateCreating: true,
	StateRestarting: true, StateLost: true, StateBusy: true,
}

// wantsPage: a page load gets a page; anything else a short text.
func wantsPage(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe":
		return true
	case "":
		return strings.Contains(r.Header.Get("Accept"), "text/html")
	}
	return false
}

func nonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// pageHeaders are the headers of Brine's own pages on a preview port.
func pageHeaders(h http.Header, csp string) {
	h.Set("Content-Security-Policy", csp)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// fail answers with the state: a page that retries by itself, or text.
func (s *Service) fail(w http.ResponseWriter, r *http.Request, g *grant, e *Error, status int) {
	if !wantsPage(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Brine-Preview", e.State)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(message(e.State, e.Port, "en") + "\n"))
		return
	}
	body, csp := s.page(r, g, e)
	pageHeaders(w.Header(), csp)
	w.Header().Set("X-Brine-Preview", e.State)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// uiOrigin is the configured UI origin for r, if it is a plain origin.
func (s *Service) uiOrigin(r *http.Request) string {
	if s.cfg.UIOrigin == nil {
		return ""
	}
	o := s.cfg.UIOrigin(r)
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.User != nil || o != u.Scheme+"://"+u.Host {
		return ""
	}
	return o
}

func (g *grant) frameOrigin() string {
	if g == nil {
		return ""
	}
	return g.uiOrigin
}

// page renders the state page and its Content-Security-Policy.
func (s *Service) page(r *http.Request, g *grant, e *Error) (string, string) {
	n := nonce()
	parent, ancestors := g.frameOrigin(), g.frameOrigin()
	if g == nil {
		// Nobody known asks: say only the state (no ports, no port number),
		// to the UI of this address alone.
		e = &Error{State: e.State}
		parent, ancestors = s.uiOrigin(r), s.uiOrigin(r)
	}
	if ancestors == "" {
		parent, ancestors = "null", "'none'"
	}
	num := e.Port
	if e.State == StateNoPort {
		num = len(s.pool.ports)
	}
	l := lang(r)
	data, _ := json.Marshal(map[string]any{
		"state": e.State, "port": e.Port, "ports": e.Ports, "parent": parent, "retry": retries[e.State],
		"status": StatusPath,
	})
	open := ""
	if e.State == StateFrameDenied {
		label := "Open in a new tab"
		if l == "pt" {
			label = "Abrir em outra aba"
		}
		open = `<p><a href="` + html.EscapeString(r.URL.RequestURI()) + `" target="_blank" rel="noopener">` + label + `</a></p>`
	}
	csp := "default-src 'none'; script-src 'nonce-" + n + "'; style-src 'nonce-" + n + "'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors " + ancestors
	return `<!doctype html><html lang="` + l + `"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Brine preview</title>
<style nonce="` + n + `">
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#050d1b;color:#e6f4fb;font:14px/1.5 system-ui,sans-serif}
main{max-width:30rem;padding:2rem;text-align:center}
p.s{color:#8aa3b8;font-size:12px}a{color:#7dd3fc}
</style></head><body><main>
<p>` + html.EscapeString(message(e.State, num, l)) + `</p>` + open + `
<p class="s" id="s"></p>
</main>
<script nonce="` + n + `">
(function(){
var d=` + string(data) + `;
function tell(st,ports){try{if(window.parent!==window)window.parent.postMessage({brinePreview:{state:st,port:d.port,ports:ports||d.ports||[]}},d.parent)}catch(e){}}
tell(d.state);
if(!d.retry)return;
var n=0;
function poll(){
  var wait=Math.min(10000,500*Math.pow(2,n++))*(0.8+0.4*Math.random());
  document.getElementById("s").textContent="…";
  setTimeout(function(){
    fetch(d.status,{cache:"no-store",credentials:"same-origin"}).then(function(r){return r.json()}).then(function(j){
      if(j.state==="ok"){tell("ok");location.reload();return}
      if(j.state!==d.state){d.state=j.state;tell(j.state,j.ports)}
      poll();
    }).catch(poll);
  },wait);
}
poll();
})();
</script></body></html>`, csp
}
