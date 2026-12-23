package account

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nikon-63/TrustSSH/cli/internal/auth"
	"github.com/nikon-63/TrustSSH/cli/internal/config"
)

func TestAccountPortal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-123","email":"alice@example.com"}`))
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/token" || r.FormValue("code") != "valid-code" || r.FormValue("code_verifier") != "verifier" {
			http.Error(w, "invalid token request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(auth.Tokens{
			AccessToken: "secret-access-token",
			IDToken:     "header." + claims + ".signature",
		})
	}))
	defer provider.Close()

	cfg := config.Config{
		CognitoDomain:          provider.URL,
		ClientID:               "client",
		RedirectURI:            "http://localhost:8765/callback",
		DefaultDurationSeconds: 1800,
		SetDefaultKey:          true,
	}
	redirect, err := callbackURL(cfg.RedirectURI)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newPortal(cfg, redirect, auth.Authorization{State: "state", Verifier: "verifier"}, cancel)
	handler := p.handler()
	request := func(method, path, body string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost:8765"+path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	if got := request(http.MethodGet, "/account", "", nil, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated account status = %d", got)
	}
	if got := request(http.MethodGet, "/callback?state=wrong&code=valid-code", "", nil, "").Code; got != http.StatusBadRequest {
		t.Fatalf("invalid callback state status = %d", got)
	}
	result := request(http.MethodGet, "/callback?state=state&code=valid-code", "", nil, "")
	if result.Code != http.StatusSeeOther || result.Header().Get("Location") != "/account" {
		t.Fatalf("callback response = %d: %s", result.Code, result.Body.String())
	}
	cookies := result.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Name != sessionCookie {
		t.Fatalf("unexpected session cookies: %v", cookies)
	}
	cookie := cookies[0]
	if got := request(http.MethodGet, "/callback?state=state&code=valid-code", "", nil, "").Code; got != http.StatusBadRequest {
		t.Fatalf("callback replay status = %d", got)
	}
	page := request(http.MethodGet, "/account", "", cookie, "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "alice@example.com") || !strings.Contains(page.Body.String(), "30 minutes") {
		t.Fatalf("account page = %d: %s", page.Code, page.Body.String())
	}
	if strings.Contains(page.Body.String(), "secret-access-token") || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("account page exposed token or missing cache control")
	}
	stylesheet := request(http.MethodGet, "/account/style.css", "", nil, "")
	if stylesheet.Code != http.StatusOK || !strings.HasPrefix(stylesheet.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("portal styles were not served: %d", stylesheet.Code)
	}
	for _, path := range []string{"/account/logo.png", "/account/background.png"} {
		asset := request(http.MethodGet, path, "", nil, "")
		if asset.Code != http.StatusOK || asset.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("branding asset %s was not served: %d", path, asset.Code)
		}
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "img-src 'self'") {
		t.Fatal("account page prevents embedded branding images from loading")
	}
	if _, err := os.Stat(config.TokensPath()); !os.IsNotExist(err) {
		t.Fatalf("account login created a local SSH token file: %v", err)
	}

	foreign := httptest.NewRequest(http.MethodGet, "http://example.com/account", nil)
	foreign.AddCookie(cookie)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, foreign)
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign host status = %d", w.Code)
	}

	form := url.Values{"csrf": {p.csrf}}.Encode()
	if got := request(http.MethodPost, "/account/close", form, cookie, "https://example.com").Code; got != http.StatusForbidden {
		t.Fatalf("foreign origin close status = %d", got)
	}
	if got := request(http.MethodPost, "/account/close", "csrf=wrong", cookie, "http://localhost:8765").Code; got != http.StatusForbidden {
		t.Fatalf("invalid CSRF close status = %d", got)
	}
	if got := request(http.MethodPost, "/account/close", form, cookie, "http://localhost:8765").Code; got != http.StatusOK {
		t.Fatalf("close status = %d", got)
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("closing portal did not cancel the server context")
	}
	if got := request(http.MethodGet, "/account", "", cookie, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("closed session status = %d", got)
	}
}

func TestCallbackURLRejectsNonLoopback(t *testing.T) {
	for _, raw := range []string{
		"http://0.0.0.0:8765/callback",
		"http://example.com:8765/callback",
		"https://localhost:8765/callback",
		"http://localhost/callback",
		"http://localhost:0/callback",
		"http://localhost:8765/account",
	} {
		if _, err := callbackURL(raw); err == nil {
			t.Errorf("accepted invalid callback URL %q", raw)
		}
	}
}

func TestRunOpensAccountAuthorizationAndStopsServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		CognitoDomain: "https://auth.example.com",
		ClientID:      "cli-client",
		RedirectURI:   "http://" + address + "/callback",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opened := false
	client := &http.Client{Timeout: time.Second}
	err = run(ctx, cfg, func(rawURL string) error {
		defer cancel()
		opened = true
		authorization, err := url.Parse(rawURL)
		if err != nil {
			t.Errorf("parse browser URL: %v", err)
			return err
		}
		query := authorization.Query()
		if query.Get("scope") != accountScope || query.Get("prompt") != "login" || query.Get("state") == "" || query.Get("code_challenge_method") != "S256" {
			t.Errorf("unexpected account authorization query: %v", query)
		}
		response, err := client.Get("http://" + address + "/account")
		if err != nil {
			t.Errorf("connect to account server: %v", err)
			return err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Errorf("account server status before login = %d", response.StatusCode)
		}
		return nil
	})
	if err != nil || !opened {
		t.Fatalf("run returned %v, browser opened = %t", err, opened)
	}
	response, err := client.Get("http://" + address + "/account")
	if err == nil {
		response.Body.Close()
		t.Fatal("account portal still listening after shutdown")
	}
}
