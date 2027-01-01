package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
)

// A signed-in browser keeps a session token in the storage of this one origin
// and sends it itself. It is not a cookie: a browser sends a cookie to every
// port on 127.0.0.1, so any other local web server would receive it.
const (
	sessionHeader = "Crimson-Session"
	oldCookie     = "crimson_session" // earlier versions; cleared at sign-in
)

// Local authenticates a server reached directly: the owner holds a secret
// shown when the server starts, agents hold their own tokens.
type Local struct {
	owner []byte // sha256 of the owner secret
	// Hosts are the accepted Host header values; others are refused so that a
	// web page cannot reach the server through a rebound DNS name.
	hosts []string
	// AgentFor resolves an agent token.
	AgentFor func(secret string) (string, bool)
}

// NewSecret returns a random owner secret.
func NewSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "crk_" + base64.RawURLEncoding.EncodeToString(b), nil
}

// NewLocal accepts requests addressed to one of hosts ("127.0.0.1:8080").
func NewLocal(secret string, hosts []string, agentFor func(string) (string, bool)) *Local {
	sum := sha256.Sum256([]byte(secret))
	return &Local{owner: sum[:], hosts: hosts, AgentFor: agentFor}
}

// Hosts lists the accepted names for a listen address plus extra names.
func Hosts(addr net.Addr, extra []string) []string {
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return extra
	}
	out := []string{"127.0.0.1:" + port, "localhost:" + port, "[::1]:" + port, addr.String()}
	for _, h := range extra {
		if _, _, err := net.SplitHostPort(h); err != nil {
			out = append(out, net.JoinHostPort(h, port))
		}
		out = append(out, h)
	}
	return out
}

func (l *Local) isOwner(secret string) bool {
	sum := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(sum[:], l.owner) == 1
}

// session is the token browsers hold. It is derived from the owner's secret, so
// it survives a restart, and it is not that secret.
func (l *Local) session() string {
	m := hmac.New(sha256.New, l.owner)
	m.Write([]byte("crimson web session"))
	return "crs_" + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Handle checks the Host header and turns ?token= links into a session.
func (l *Local) Handle(w http.ResponseWriter, r *http.Request) bool {
	if !slices.ContainsFunc(l.hosts, func(h string) bool { return strings.EqualFold(h, r.Host) }) {
		http.Error(w, "this server does not answer to that host name", http.StatusMisdirectedRequest)
		return true
	}
	token := r.URL.Query().Get("token")
	if token == "" || r.Method != http.MethodGet || strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	if !l.isOwner(token) {
		http.Error(w, "that sign-in link is no longer valid; start Crimson again for a new one", http.StatusUnauthorized)
		return true
	}
	http.SetCookie(w, &http.Cookie{Name: oldCookie, Path: "/", HttpOnly: true, MaxAge: -1})
	// Drop the secret from the address bar and history. The session travels in
	// the fragment, which the page reads and no server ever receives.
	q := r.URL.Query()
	q.Del("token")
	to := "./"
	if e := q.Encode(); e != "" {
		to += "?" + e
	}
	to += "#session=" + l.session()
	// Not http.Redirect: it would resolve the address against the server's own
	// path, which is not the browser's behind a proxy with a path prefix.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
	return true
}

// Actor reads the browser's session or the bearer token.
func (l *Local) Actor(r *http.Request) (jobs.Actor, error) {
	browser := r.Header.Get(sessionHeader)
	// Pictures, downloads and event streams cannot set a header, so reading
	// also takes the session from the address.
	if browser == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		browser = r.URL.Query().Get("session")
	}
	if browser != "" {
		if hmac.Equal([]byte(browser), []byte(l.session())) {
			return jobs.Actor{Kind: "person", ID: "owner", Via: "web"}, nil
		}
		return jobs.Actor{}, actions.Errorf("unauthorized", "that sign-in has expired; open Crimson with the link it printed")
	}
	if h := r.Header.Get("Authorization"); h != "" {
		secret, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return jobs.Actor{}, actions.Errorf("unauthorized", "use a bearer token")
		}
		if l.isOwner(secret) {
			via := "api"
			if v := r.Header.Get("Crimson-Via"); v == "cli" || v == "mcp" {
				via = v
			}
			return jobs.Actor{Kind: "person", ID: "owner", Via: via}, nil
		}
		if l.AgentFor != nil {
			if name, ok := l.AgentFor(secret); ok {
				return jobs.Actor{Kind: "agent", ID: name, Via: "api"}, nil
			}
		}
		return jobs.Actor{}, actions.Errorf("unauthorized", "unknown token")
	}
	return jobs.Actor{}, actions.Errorf("unauthorized", "open Crimson with the link it printed, or send its token")
}
