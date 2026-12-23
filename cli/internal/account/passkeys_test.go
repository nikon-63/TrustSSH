package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/nikon-63/TrustSSH/cli/internal/auth"
	"github.com/nikon-63/TrustSSH/cli/internal/config"
)

func TestPasskeyManagement(t *testing.T) {
	var mu sync.Mutex
	keys := []map[string]any{
		{"CredentialId": "first-key", "FriendlyCredentialName": "MacBook", "CreatedAt": 1767225600},
		{"CredentialId": "second-key", "FriendlyCredentialName": "Security key", "CreatedAt": 1767312000},
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var input map[string]any
		if json.NewDecoder(r.Body).Decode(&input) != nil || input["AccessToken"] != "user-access-token" || r.Header.Get("Authorization") != "" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		switch r.Header.Get("X-Amz-Target") {
		case "AWSCognitoIdentityProviderService.ListWebAuthnCredentials":
			if len(keys) > 1 && input["NextToken"] == nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"Credentials": keys[:1], "NextToken": "next-page"})
			} else if input["NextToken"] == "next-page" {
				_ = json.NewEncoder(w).Encode(map[string]any{"Credentials": keys[1:]})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"Credentials": keys})
			}
		case "AWSCognitoIdentityProviderService.DeleteWebAuthnCredential":
			for i, key := range keys {
				if key["CredentialId"] == input["CredentialId"] {
					keys = append(keys[:i], keys[i+1:]...)
					w.WriteHeader(http.StatusOK)
					return
				}
			}
			http.Error(w, "credential not found", http.StatusBadRequest)
		default:
			http.Error(w, "unexpected operation", http.StatusBadRequest)
		}
	}))
	defer provider.Close()

	cfg := config.Config{Region: "eu-west-2", CognitoDomain: "https://auth.example.com", ClientID: "client", RedirectURI: "http://127.0.0.1:8765/callback"}
	redirect, err := callbackURL(cfg.RedirectURI)
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newPortal(cfg, redirect, auth.Authorization{}, cancel)
	p.user = &accountSession{details: accountDetails{Subject: "user-123", Email: "alice@example.com"}, accessToken: "user-access-token"}
	p.cognito = cognitoidentityprovider.New(cognitoidentityprovider.Options{
		Region:       cfg.Region,
		Credentials:  aws.AnonymousCredentials{},
		BaseEndpoint: aws.String(provider.URL),
		HTTPClient:   provider.Client(),
	})
	handler := p.handler()
	cookie := &http.Cookie{Name: sessionCookie, Value: p.session}
	request := func(method, path string, form url.Values, origin string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:8765"+path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	origin := "http://127.0.0.1:8765"
	form := url.Values{"csrf": {p.csrf}}
	if got := request(http.MethodGet, "/account/passkeys", nil, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status = %d", got)
	}
	page := request(http.MethodGet, "/account/passkeys", nil, "", cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "MacBook") || !strings.Contains(page.Body.String(), "Security key") || !strings.Contains(page.Body.String(), "1 Jan 2026") || strings.Contains(page.Body.String(), "user-access-token") {
		t.Fatalf("passkey list status = %d: %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "form-action 'self' https://auth.example.com") {
		t.Fatal("passkey registration redirect is blocked by the portal content security policy")
	}
	if got := request(http.MethodPost, "/account/passkeys/add", form, "https://other.example.com", cookie).Code; got != http.StatusForbidden {
		t.Fatalf("foreign origin add status = %d", got)
	}
	if got := request(http.MethodPost, "/account/passkeys/add", url.Values{"csrf": {"wrong"}}, origin, cookie).Code; got != http.StatusForbidden {
		t.Fatalf("invalid CSRF add status = %d", got)
	}

	startEnrollment := func() (*url.URL, *http.Cookie) {
		t.Helper()
		result := request(http.MethodPost, "/account/passkeys/add", form, origin, cookie)
		location, err := url.Parse(result.Header().Get("Location"))
		if result.Code != http.StatusSeeOther || err != nil || location.Host != "auth.example.com" || location.Path != "/passkeys/add" || location.Query().Get("redirect_uri") != cfg.RedirectURI || location.Query().Get("state") == "" {
			t.Fatalf("invalid registration redirect: %d, %v, %v", result.Code, location, err)
		}
		cookies := result.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != enrollmentCookie || !cookies[0].HttpOnly || cookies[0].Path != redirect.Path {
			t.Fatal("registration callback cookie missing")
		}
		return location, cookies[0]
	}
	location, enrollment := startEnrollment()
	if got := request(http.MethodGet, "/callback?result=success&state=wrong", nil, "", enrollment).Code; got != http.StatusBadRequest {
		t.Fatalf("invalid enrollment state status = %d", got)
	}
	if result := request(http.MethodGet, "/callback?result=success&state="+url.QueryEscape(location.Query().Get("state")), nil, "", enrollment); result.Header().Get("Location") != "/account/passkeys?result=not-found" {
		t.Fatalf("registration was confirmed without a new passkey: %d %s", result.Code, result.Header().Get("Location"))
	}
	_, enrollment = startEnrollment()
	mu.Lock()
	keys = append(keys, map[string]any{"CredentialId": "new-key", "FriendlyCredentialName": "Phone", "CreatedAt": 1767398400})
	mu.Unlock()
	result := request(http.MethodGet, "/callback?result=success", nil, "", enrollment)
	if result.Code != http.StatusSeeOther || result.Header().Get("Location") != "/account/passkeys?result=added" {
		t.Fatalf("enrollment callback did not confirm the new key: %d %s", result.Code, result.Header().Get("Location"))
	}
	if got := request(http.MethodGet, "/callback?result=success", nil, "", enrollment).Code; got != http.StatusBadRequest {
		t.Fatalf("enrollment callback replay status = %d", got)
	}
	page = request(http.MethodGet, "/account/passkeys?result=added", nil, "", cookie)
	if !strings.Contains(page.Body.String(), "Phone") || !strings.Contains(page.Body.String(), "Passkey added successfully.") {
		t.Fatal("new credential not visible after registration")
	}

	remove := url.Values{"csrf": {p.csrf}, "credential_id": {"second-key"}}
	confirmation := request(http.MethodPost, "/account/passkeys/confirm-remove", remove, origin, cookie)
	if confirmation.Code != http.StatusOK || !strings.Contains(confirmation.Body.String(), "Remove passkey?") || !strings.Contains(confirmation.Body.String(), "Security key") {
		t.Fatalf("remove confirmation status = %d", confirmation.Code)
	}
	mu.Lock()
	remaining := len(keys)
	mu.Unlock()
	if remaining != 3 {
		t.Fatal("confirmation removed the passkey before consent")
	}
	if got := request(http.MethodPost, "/account/passkeys/remove", url.Values{"csrf": {p.csrf}, "credential_id": {"other-users-key"}}, origin, cookie).Code; got != http.StatusNotFound {
		t.Fatalf("unknown credential removal status = %d", got)
	}
	if result := request(http.MethodPost, "/account/passkeys/remove", remove, origin, cookie); result.Code != http.StatusSeeOther || result.Header().Get("Location") != "/account/passkeys?result=removed" {
		t.Fatalf("remove status = %d", result.Code)
	}
	page = request(http.MethodGet, "/account/passkeys?result=removed", nil, "", cookie)
	if strings.Contains(page.Body.String(), "Security key") || !strings.Contains(page.Body.String(), "MacBook") || !strings.Contains(page.Body.String(), "Phone") || !strings.Contains(page.Body.String(), "Passkey removed successfully.") {
		t.Fatal("passkey list did not reflect the selected removal")
	}
}
