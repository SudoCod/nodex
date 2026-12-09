package api

import (
	_ "embed"
	"encoding/json"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SudoCod/nodex/internal/auth"
)

const sessionCookie = "nodex_token"

//go:embed login.html
var loginHTML string

var loginPage = template.Must(template.New("login").Parse(loginHTML))

// SetAuth turns on the access token. Requests that arrive on a non-loopback
// listener (or every request, with always) must then present it, either as
// the session cookie set at sign-in or as an "Authorization: Bearer" header.
// Without a token, nothing is required.
func (s *Server) SetAuth(token string, always bool) {
	s.token = token
	s.authAlways = always
	s.limiter = auth.NewLimiter(10, 10*time.Minute)
}

// needsAuth reports whether this request must be signed in. Connections
// that reached a loopback listener came from this computer.
func (s *Server) needsAuth(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	if s.authAlways {
		return true
	}
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if tcp, ok := a.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
			return false
		}
	}
	return true
}

func (s *Server) signedIn(r *http.Request) bool {
	if c, err := r.Cookie(sessionCookie); err == nil && auth.Equal(c.Value, s.token) {
		return true
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && auth.Equal(strings.TrimSpace(v), s.token) {
		return true
	}
	return false
}

func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: s.token, Path: "/",
		MaxAge: 400 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
}

// authenticate runs before routing. It returns true if it has answered
// the request itself.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) bool {
	// Sign-in links: /?token=… sets the session cookie, then reloads the
	// page without the token so it doesn't stay in the address bar.
	if presented := r.URL.Query().Get("token"); presented != "" && r.Method == http.MethodGet && s.token != "" {
		client := clientKey(r)
		switch {
		case !s.limiter.Allowed(client):
			s.showLogin(w, http.StatusTooManyRequests, "Too many attempts from this device. Wait a few minutes and try again.")
		case auth.Equal(presented, s.token):
			s.setSession(w, r)
			clean := *r.URL
			q := clean.Query()
			q.Del("token")
			clean.RawQuery = q.Encode()
			http.Redirect(w, r, (&url.URL{Path: clean.Path, RawQuery: clean.RawQuery}).String(), http.StatusSeeOther)
		default:
			s.limiter.Fail(client)
			s.showLogin(w, http.StatusUnauthorized, "That sign-in link isn't valid. It may be from before the token was reset.")
		}
		return true
	}

	if !s.needsAuth(r) || s.signedIn(r) {
		return false
	}
	switch path := r.URL.Path; {
	case path == "/api/login", path == "/api/session":
		return false // these handle signed-out requests themselves
	case strings.HasPrefix(path, "/api/"):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"sign in required"}` + "\n"))
	default:
		s.showLogin(w, http.StatusUnauthorized, "")
	}
	return true
}

func (s *Server) showLogin(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginPage.Execute(w, struct{ Error string }{message})
}

// login checks a token sent from the sign-in page.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.token == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	client := clientKey(r)
	if !s.limiter.Allowed(client) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if !auth.Equal(strings.TrimSpace(body.Token), s.token) {
		s.limiter.Fail(client)
		s.log.Warn("failed dashboard sign-in", "from", client)
		http.Error(w, "wrong token", http.StatusUnauthorized)
		return
	}
	s.log.Info("dashboard signed in", "from", client)
	s.setSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// logout clears this browser's session cookie.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	// Same attributes as the sign-in cookie, so the browser replaces it.
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
	w.WriteHeader(http.StatusNoContent)
}

// session tells the dashboard whether sign-in applies to it.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	required := s.needsAuth(r)
	s.writeJSON(w, struct {
		Required bool `json:"required"`
		SignedIn bool `json:"signed_in"`
	}{required, !required || s.signedIn(r)})
}
