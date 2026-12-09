package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

// req builds a request that arrived on the given listener address.
func req(method, target, local string, header map[string]string, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = "localhost"
	host, port, _ := net.SplitHostPort(local)
	p, _ := net.LookupPort("tcp", port)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(host), Port: p}))
	r.RemoteAddr = "192.0.2.50:41000"
	for k, v := range header {
		r.Header.Set(k, v)
	}
	return r
}

func serve(s *Server, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	return rec
}

func authServer(t *testing.T, always bool) *Server {
	s := newServer(t)
	s.loopbackOnly = false // these tests reach the server on other addresses
	s.SetAuth(testToken, always)
	return s
}

const remote = "100.64.0.7:7878"

func TestLoopbackNeedsNoSignIn(t *testing.T) {
	s := authServer(t, false)
	if rec := serve(s, req("GET", "/api/networks", "127.0.0.1:7878", nil, "")); rec.Code != http.StatusOK {
		t.Errorf("loopback: got %d", rec.Code)
	}
}

func TestRemoteRequiresSignIn(t *testing.T) {
	s := authServer(t, false)
	if rec := serve(s, req("GET", "/api/networks", remote, nil, "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("API without token: got %d", rec.Code)
	}
	rec := serve(s, req("GET", "/", remote, nil, ""))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Sign in to this dashboard") {
		t.Errorf("page without token: got %d", rec.Code)
	}
	if rec := serve(s, req("GET", "/api/networks", remote, map[string]string{"Authorization": "Bearer " + testToken}, "")); rec.Code != http.StatusOK {
		t.Errorf("bearer token: got %d", rec.Code)
	}
	if rec := serve(s, req("GET", "/api/networks", remote, map[string]string{"Cookie": sessionCookie + "=" + testToken}, "")); rec.Code != http.StatusOK {
		t.Errorf("session cookie: got %d", rec.Code)
	}
	if rec := serve(s, req("GET", "/api/networks", remote, map[string]string{"Cookie": sessionCookie + "=wrong"}, "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong cookie: got %d", rec.Code)
	}
}

func TestAlwaysModeCoversLoopback(t *testing.T) {
	s := authServer(t, true)
	if rec := serve(s, req("GET", "/api/networks", "127.0.0.1:7878", nil, "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("got %d, want 401", rec.Code)
	}
}

func TestSignInLink(t *testing.T) {
	s := authServer(t, false)
	rec := serve(s, req("GET", "/?token="+testToken+"&x=1", remote, nil, ""))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "token") || loc != "/?x=1" {
		t.Errorf("redirect should drop the token: %q", loc)
	}
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Value != testToken || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %+v", c)
	}
	if rec := serve(s, req("GET", "/?token=nope", remote, nil, "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad link: got %d", rec.Code)
	}
}

func TestLoginEndpointAndRateLimit(t *testing.T) {
	s := authServer(t, false)
	h := map[string]string{"X-Nodex": "1"}
	rec := serve(s, req("POST", "/api/login", remote, h, `{"token":"`+testToken+`"}`))
	if rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("login: %d %v", rec.Code, rec.Result().Cookies())
	}
	for i := 0; i < 10; i++ {
		if rec := serve(s, req("POST", "/api/login", remote, h, `{"token":"wrong"}`)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: got %d", i, rec.Code)
		}
	}
	// Even the right token is refused while this client is locked out.
	if rec := serve(s, req("POST", "/api/login", remote, h, `{"token":"`+testToken+`"}`)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after 10 failures: got %d, want 429", rec.Code)
	}
	// Sign-in from the page still needs the X-Nodex header (CSRF protection).
	if rec := serve(s, req("POST", "/api/login", "127.0.0.1:7878", nil, `{"token":"`+testToken+`"}`)); rec.Code != http.StatusForbidden {
		t.Errorf("login without X-Nodex: got %d", rec.Code)
	}
}

func TestSessionEndpoint(t *testing.T) {
	s := authServer(t, false)
	if body := serve(s, req("GET", "/api/session", remote, nil, "")).Body.String(); !strings.Contains(body, `"required":true,"signed_in":false`) {
		t.Errorf("remote signed out: %s", body)
	}
	if body := serve(s, req("GET", "/api/session", "127.0.0.1:7878", nil, "")).Body.String(); !strings.Contains(body, `"required":false,"signed_in":true`) {
		t.Errorf("loopback: %s", body)
	}
}

func TestNoTokenMeansNoSignIn(t *testing.T) {
	s := newServer(t)
	if rec := serve(s, req("GET", "/api/networks", "127.0.0.1:7878", nil, "")); rec.Code != http.StatusOK {
		t.Errorf("got %d", rec.Code)
	}
}
