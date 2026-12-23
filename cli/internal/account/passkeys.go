package account

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/nikon-63/TrustSSH/cli/internal/auth"
)

const (
	enrollmentCookie   = "trustssh_passkey_enrollment"
	enrollmentLifetime = 5 * time.Minute
)

type passkey struct {
	ID        string
	Name      string
	CreatedAt string
}

type passkeyEnrollment struct {
	state    string
	expires  time.Time
	existing map[string]struct{}
}

type passkeysView struct {
	Email      string
	Keys       []passkey
	CSRF       string
	Notice     string
	Error      string
	ListFailed bool
	Confirm    *passkey
}

func listPasskeys(ctx context.Context, client *cognitoidentityprovider.Client, token string) ([]passkey, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	input := &cognitoidentityprovider.ListWebAuthnCredentialsInput{AccessToken: aws.String(token)}
	var keys []passkey
	seenTokens := map[string]bool{}
	for {
		page, err := client.ListWebAuthnCredentials(ctx, input)
		if err != nil {
			return nil, err
		}
		for _, credential := range page.Credentials {
			key := passkey{ID: aws.ToString(credential.CredentialId), Name: aws.ToString(credential.FriendlyCredentialName)}
			if key.ID == "" {
				return nil, errors.New("Cognito returned a passkey without a credential ID")
			}
			if key.Name == "" {
				key.Name = "Passkey"
			}
			if credential.CreatedAt != nil {
				key.CreatedAt = credential.CreatedAt.UTC().Format("2 Jan 2006")
			}
			keys = append(keys, key)
		}
		next := aws.ToString(page.NextToken)
		if next == "" {
			return keys, nil
		}
		if seenTokens[next] {
			return nil, errors.New("Cognito returned a duplicate passkey pagination token")
		}
		seenTokens[next] = true
		input.NextToken = page.NextToken
	}
}

func (p *portal) passkeysPage(w http.ResponseWriter, r *http.Request) {
	user, ok := p.authenticated(r)
	if !ok {
		http.Error(w, "Account session required.", http.StatusUnauthorized)
		return
	}
	view := passkeysView{Email: user.details.Email, CSRF: p.csrf}
	keys, err := listPasskeys(r.Context(), p.cognito, user.accessToken)
	if err != nil {
		view.ListFailed = true
		view.Error = "Unable to retrieve your passkeys from Cognito. Please try again."
		p.renderPasskeys(w, view, http.StatusBadGateway)
		return
	}
	view.Keys = keys
	switch r.URL.Query().Get("result") {
	case "added":
		view.Notice = "Passkey added successfully."
	case "removed":
		view.Notice = "Passkey removed successfully."
	case "cancelled":
		view.Notice = "Passkey registration cancelled."
	case "not-found":
		view.Error = "No new passkey was found for your account. Refresh the list or try registering again."
	case "failed":
		view.Error = "Passkey registration could not be confirmed. Please try again."
	case "remove-failed":
		view.Error = "Unable to remove the passkey. Please try again."
	}
	p.renderPasskeys(w, view, http.StatusOK)
}

func (p *portal) renderPasskeys(w http.ResponseWriter, view passkeysView, status int) {
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	render(w, "passkeys.html", view)
}

func (p *portal) addPasskey(w http.ResponseWriter, r *http.Request) {
	user, ok := p.authenticatedForm(w, r)
	if !ok {
		return
	}
	keys, err := listPasskeys(r.Context(), p.cognito, user.accessToken)
	if err != nil {
		http.Redirect(w, r, "/account/passkeys?result=failed", http.StatusSeeOther)
		return
	}
	state := rand.Text()
	registrationURL, err := auth.PasskeyAddURL(p.cfg, state)
	if err != nil {
		http.Redirect(w, r, "/account/passkeys?result=failed", http.StatusSeeOther)
		return
	}
	existing := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		existing[key.ID] = struct{}{}
	}
	p.mu.Lock()
	if p.user == nil {
		p.mu.Unlock()
		http.Error(w, "Account session required.", http.StatusUnauthorized)
		return
	}
	p.enrollment = &passkeyEnrollment{state: state, expires: time.Now().Add(enrollmentLifetime), existing: existing}
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     enrollmentCookie,
		Value:    state,
		Path:     p.redirect.Path,
		MaxAge:   int(enrollmentLifetime.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, registrationURL, http.StatusSeeOther)
}

func (p *portal) completePasskeyEnrollment(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	cookie, cookieErr := r.Cookie(enrollmentCookie)
	p.mu.Lock()
	pending := p.enrollment
	if pending == nil || p.user == nil || time.Now().After(pending.expires) {
		p.enrollment = nil
		p.mu.Unlock()
		http.Error(w, "Passkey registration request has expired.", http.StatusBadRequest)
		return
	}
	stateMatches := subtle.ConstantTimeCompare([]byte(state), []byte(pending.state)) == 1
	cookieMatches := cookieErr == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(pending.state)) == 1
	// Cognito can return a result without OAuth state. The callback cookie binds that result to our request.
	if (state != "" && !stateMatches) || (!stateMatches && !cookieMatches) {
		p.mu.Unlock()
		http.Error(w, "Invalid passkey registration request.", http.StatusBadRequest)
		return
	}
	user := *p.user
	p.enrollment = nil
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: enrollmentCookie, Path: p.redirect.Path, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})

	result := strings.ToLower(r.URL.Query().Get("result"))
	if result == "cancelled" || result == "canceled" || result == "cancel" {
		http.Redirect(w, r, "/account/passkeys?result=cancelled", http.StatusSeeOther)
		return
	}
	if r.URL.Query().Get("error") != "" || (result != "" && result != "success") {
		http.Redirect(w, r, "/account/passkeys?result=failed", http.StatusSeeOther)
		return
	}
	keys, err := listPasskeys(r.Context(), p.cognito, user.accessToken)
	if err != nil {
		http.Redirect(w, r, "/account/passkeys?result=failed", http.StatusSeeOther)
		return
	}
	for _, key := range keys {
		if _, existed := pending.existing[key.ID]; !existed {
			http.Redirect(w, r, "/account/passkeys?result=added", http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, "/account/passkeys?result=not-found", http.StatusSeeOther)
}

func (p *portal) selectedPasskey(w http.ResponseWriter, r *http.Request, user accountSession) (passkey, bool) {
	id := r.PostForm.Get("credential_id")
	if id == "" || len(r.PostForm["credential_id"]) != 1 {
		http.Error(w, "Select a passkey to remove.", http.StatusBadRequest)
		return passkey{}, false
	}
	keys, err := listPasskeys(r.Context(), p.cognito, user.accessToken)
	if err != nil {
		http.Redirect(w, r, "/account/passkeys?result=remove-failed", http.StatusSeeOther)
		return passkey{}, false
	}
	for _, key := range keys {
		if key.ID == id {
			return key, true
		}
	}
	http.Error(w, "Passkey not found in your account.", http.StatusNotFound)
	return passkey{}, false
}

func (p *portal) confirmRemovePasskey(w http.ResponseWriter, r *http.Request) {
	user, ok := p.authenticatedForm(w, r)
	if !ok {
		return
	}
	key, ok := p.selectedPasskey(w, r, user)
	if !ok {
		return
	}
	p.renderPasskeys(w, passkeysView{Email: user.details.Email, CSRF: p.csrf, Confirm: &key}, http.StatusOK)
}

func (p *portal) removePasskey(w http.ResponseWriter, r *http.Request) {
	user, ok := p.authenticatedForm(w, r)
	if !ok {
		return
	}
	key, ok := p.selectedPasskey(w, r, user)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	_, err := p.cognito.DeleteWebAuthnCredential(ctx, &cognitoidentityprovider.DeleteWebAuthnCredentialInput{
		AccessToken:  aws.String(user.accessToken),
		CredentialId: aws.String(key.ID),
	})
	if err != nil {
		http.Redirect(w, r, "/account/passkeys?result=remove-failed", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/account/passkeys?result=removed", http.StatusSeeOther)
}
