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
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/nikon-63/TrustSSH/cli/internal/auth"
	"github.com/nikon-63/TrustSSH/cli/internal/config"
	"github.com/nikon-63/TrustSSH/cli/internal/sshconfig"
)

func TestAccountPortal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-123","email":"old@example.com"}`))
	var unverified atomic.Bool
	var mismatchedSubject atomic.Bool
	var noPrincipals, unavailablePrincipals atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/me/principals" {
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer secret-access-token" || r.URL.RawQuery != "" {
				http.Error(w, "invalid principals request", http.StatusBadRequest)
				return
			}
			if unavailablePrincipals.Load() {
				http.Error(w, "lookup failed", http.StatusBadGateway)
				return
			}
			principals := []string{"ubuntu", "developer"}
			if noPrincipals.Load() {
				principals = []string{}
			}
			_ = json.NewEncoder(w).Encode(map[string][]string{"principals": principals})
			return
		}
		if r.Header.Get("X-Amz-Target") == "AWSCognitoIdentityProviderService.GetUser" {
			var input cognitoidentityprovider.GetUserInput
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&input) != nil || aws.ToString(input.AccessToken) != "secret-access-token" || r.Header.Get("Authorization") != "" {
				http.Error(w, "invalid account details request", http.StatusBadRequest)
				return
			}
			verified := "true"
			if unverified.Load() {
				verified = "false"
			}
			subject := "user-123"
			if mismatchedSubject.Load() {
				subject = "another-user"
			}
			w.Header().Set("Content-Type", "application/x-amz-json-1.0")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Username": "alice",
				"UserAttributes": []map[string]string{
					{"Name": "sub", "Value": subject},
					{"Name": "email", "Value": "alice@example.com"},
					{"Name": "email_verified", "Value": verified},
				},
			})
			return
		}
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
		Region:                 "eu-west-2",
		CognitoDomain:          provider.URL,
		ClientID:               "client",
		RedirectURI:            "http://localhost:8765/callback",
		APIBaseURL:             provider.URL,
		DefaultDurationSeconds: 1800,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	userSSHConfig := "Host existing\n    HostName existing.example.com\n"
	if err := os.MkdirAll(filepath.Dir(sshconfig.ConfigPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshconfig.ConfigPath(), []byte(userSSHConfig), 0600); err != nil {
		t.Fatal(err)
	}
	redirect, err := callbackURL(cfg.RedirectURI)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newPortal(cfg, redirect, auth.Authorization{State: "state", Verifier: "verifier"}, cancel)
	p.cognito = cognitoidentityprovider.New(cognitoidentityprovider.Options{
		Region:       cfg.Region,
		Credentials:  aws.AnonymousCredentials{},
		BaseEndpoint: aws.String(provider.URL),
		HTTPClient:   provider.Client(),
	})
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
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "alice@example.com") || !strings.Contains(page.Body.String(), `value="30"`) ||
		!strings.Contains(page.Body.String(), ">Verified</span>") || !strings.Contains(page.Body.String(), ">alice</dd>") || strings.Contains(page.Body.String(), "old@example.com") {
		t.Fatalf("account page = %d: %s", page.Code, page.Body.String())
	}
	unverified.Store(true)
	if page := request(http.MethodGet, "/account", "", cookie, ""); page.Code != http.StatusOK || !strings.Contains(page.Body.String(), ">Unverified</span>") {
		t.Fatalf("account details did not refresh: %d", page.Code)
	}
	unverified.Store(false)
	if !strings.Contains(page.Body.String(), "ubuntu, developer") {
		t.Fatal("authorised principals missing from account details")
	}
	noPrincipals.Store(true)
	if page := request(http.MethodGet, "/account", "", cookie, ""); page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "None assigned") {
		t.Fatal("empty principal list was not displayed")
	}
	noPrincipals.Store(false)
	unavailablePrincipals.Store(true)
	if page := request(http.MethodGet, "/account", "", cookie, ""); page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Unavailable — refresh to retry") || strings.Contains(page.Body.String(), "ubuntu, developer") {
		t.Fatal("principal lookup failure was not displayed correctly")
	}
	unavailablePrincipals.Store(false)
	mismatchedSubject.Store(true)
	if page := request(http.MethodGet, "/account", "", cookie, ""); page.Code != http.StatusForbidden || strings.Contains(page.Body.String(), "another-user") {
		t.Fatalf("mismatched account details response: %d", page.Code)
	}
	mismatchedSubject.Store(false)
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

	preferences := url.Values{"csrf": {p.csrf}, "duration_minutes": {"45"}, "set_default_key": {"true"}}
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), nil, "http://localhost:8765").Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated preference update status = %d", got)
	}
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "https://example.com").Code; got != http.StatusForbidden {
		t.Fatalf("foreign origin preference update status = %d", got)
	}
	preferences.Set("csrf", "wrong")
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765").Code; got != http.StatusForbidden {
		t.Fatalf("invalid CSRF preference update status = %d", got)
	}
	preferences.Set("csrf", p.csrf)
	preferences.Set("duration_minutes", "0")
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765").Code; got != http.StatusBadRequest {
		t.Fatalf("invalid duration update status = %d", got)
	}
	preferences.Set("duration_minutes", "45")
	preferences.Set("set_default_key", "invalid")
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765").Code; got != http.StatusBadRequest {
		t.Fatalf("invalid key preference update status = %d", got)
	}
	current, err := config.Load()
	if err != nil || current.DefaultDurationSeconds != 1800 || current.SetDefaultKey {
		t.Fatalf("invalid updates changed preferences: %+v, %v", current, err)
	}
	preferences.Set("set_default_key", "true")
	updated := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765")
	if updated.Code != http.StatusSeeOther || updated.Header().Get("Location") != "/account?preferences=saved#preferences" {
		t.Fatalf("preference update status = %d: %s", updated.Code, updated.Body.String())
	}
	current, err = config.Load()
	if err != nil || current.DefaultDurationSeconds != 2700 || !current.SetDefaultKey || current.ClientID != cfg.ClientID {
		t.Fatalf("preferences not persisted correctly: %+v, %v", current, err)
	}
	sshConfig, err := os.ReadFile(sshconfig.ConfigPath())
	if err != nil || !strings.Contains(string(sshConfig), "IdentityFile ~/.trustssh/id_ed25519") || !strings.Contains(string(sshConfig), userSSHConfig) {
		t.Fatalf("default SSH key not enabled correctly: %s, %v", sshConfig, err)
	}
	updatedPage := request(http.MethodGet, "/account?preferences=saved", "", cookie, "")
	if !strings.Contains(updatedPage.Body.String(), `value="45"`) || !strings.Contains(updatedPage.Body.String(), "SSH preferences saved.") {
		t.Fatal("updated preferences or success message missing from account page")
	}
	preferences.Set("set_default_key", "false")
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765").Code; got != http.StatusSeeOther {
		t.Fatalf("disable default key status = %d", got)
	}
	current, err = config.Load()
	if err != nil || current.DefaultDurationSeconds != 2700 || current.SetDefaultKey {
		t.Fatalf("default key not disabled: %+v, %v", current, err)
	}
	sshConfig, err = os.ReadFile(sshconfig.ConfigPath())
	if err != nil || string(sshConfig) != userSSHConfig {
		t.Fatalf("user SSH config not preserved: %s, %v", sshConfig, err)
	}
	if err := config.SetDefaultDurationSeconds(90); err != nil {
		t.Fatal(err)
	}
	preferences.Set("duration_minutes", "1.5")
	if got := request(http.MethodPost, "/account/preferences", preferences.Encode(), cookie, "http://localhost:8765").Code; got != http.StatusSeeOther {
		t.Fatalf("existing fractional-minute duration update status = %d", got)
	}
	current, err = config.Load()
	if err != nil || current.DefaultDurationSeconds != 90 {
		t.Fatalf("existing duration was changed: %+v, %v", current, err)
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
