package account

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/nikon-63/TrustSSH/cli/internal/api"
	"github.com/nikon-63/TrustSSH/cli/internal/auth"
	"github.com/nikon-63/TrustSSH/cli/internal/config"
	"github.com/nikon-63/TrustSSH/cli/internal/sshconfig"
)

const (
	accountScope   = "openid email profile aws.cognito.signin.user.admin"
	portalLifetime = 15 * time.Minute
	sessionCookie  = "trustssh_account"
)

//go:generate cp ../../../images/logo.png web/logo.png
//go:generate cp ../../../infra/modules/cognito_auth_domain/branding/assets/background.png web/background.png
//go:embed web/*
var assets embed.FS

var pages = template.Must(template.ParseFS(assets, "web/*.html"))

type portal struct {
	cfg      config.Config
	cognito  *cognitoidentityprovider.Client
	redirect *url.URL
	close    context.CancelFunc
	session  string
	csrf     string

	mu            sync.Mutex
	authorization auth.Authorization
	user          *accountSession
	enrollment    *passkeyEnrollment
}

type accountSession struct {
	details     accountDetails
	accessToken string
}

func Run(ctx context.Context, cfg config.Config) error {
	return run(ctx, cfg, auth.OpenBrowser)
}

func run(ctx context.Context, cfg config.Config, openBrowser func(string) error) error {
	domain, err := url.Parse(cfg.CognitoDomain)
	if err != nil || domain.Scheme != "https" || domain.Hostname() == "" || domain.User != nil {
		return errors.New("account authentication requires an HTTPS Cognito domain")
	}
	redirect, err := callbackURL(cfg.RedirectURI)
	if err != nil {
		return err
	}
	authorization, err := auth.NewAuthorization(cfg, accountScope, "login")
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", redirect.Host)
	if err != nil {
		return fmt.Errorf("start account portal on %s: %w", redirect.Host, err)
	}
	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		listener.Close()
		return errors.New("account portal listener must use a loopback address")
	}

	ctx, cancel := context.WithTimeout(ctx, portalLifetime)
	defer cancel()
	p := newPortal(cfg, redirect, authorization, cancel)
	server := &http.Server{
		Handler:           p.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	defer server.Close()

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	fmt.Printf("Account portal listening on http://%s/account\n", redirect.Host)
	fmt.Println("Opening browser for Cognito login...")
	fmt.Println("Close the portal in your browser or press Ctrl+C to exit.")
	if err := openBrowser(authorization.URL); err != nil {
		fmt.Println(err)
	}

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve account portal: %w", err)
		}
	case <-ctx.Done():
		shutdownCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("close account portal: %w", err)
		}
	}
	fmt.Println("Account portal closed.")
	return nil
}

func callbackURL(raw string) (*url.URL, error) {
	redirect, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse account callback URL: %w", err)
	}
	port, err := strconv.Atoi(redirect.Port())
	if redirect.Scheme != "http" || err != nil || port < 1 || port > 65535 ||
		(redirect.Hostname() != "localhost" && !net.ParseIP(redirect.Hostname()).IsLoopback()) {
		return nil, errors.New("account callback URL must use an HTTP loopback address and port")
	}
	if redirect.User != nil || redirect.RawQuery != "" || redirect.Fragment != "" ||
		redirect.Path == "" || redirect.Path == "/account" || strings.HasPrefix(redirect.Path, "/account/") ||
		strings.ContainsAny(redirect.Path, "{} \t\r\n") {
		return nil, errors.New("invalid account callback path")
	}
	return redirect, nil
}

func newPortal(cfg config.Config, redirect *url.URL, authorization auth.Authorization, close context.CancelFunc) *portal {
	return &portal{
		cfg:           cfg,
		cognito:       newCognitoClient(cfg.Region),
		redirect:      redirect,
		close:         close,
		session:       rand.Text(),
		csrf:          rand.Text(),
		authorization: authorization,
	}
}

func (p *portal) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+p.redirect.Path, p.callback)
	mux.HandleFunc("GET /account", p.account)
	mux.HandleFunc("POST /account/preferences", p.updatePreferences)
	mux.HandleFunc("GET /account/passkeys", p.passkeysPage)
	mux.HandleFunc("POST /account/passkeys/add", p.addPasskey)
	mux.HandleFunc("POST /account/passkeys/confirm-remove", p.confirmRemovePasskey)
	mux.HandleFunc("POST /account/passkeys/remove", p.removePasskey)
	for _, name := range []string{"style.css", "logo.png", "background.png"} {
		mux.HandleFunc("GET /account/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, assets, "web/"+name)
		})
	}
	mux.HandleFunc("POST /account/close", p.closeAccount)

	formAction := "'self'"
	if domain, err := url.Parse(p.cfg.CognitoDomain); err == nil && domain.Scheme == "https" && domain.Host != "" {
		formAction += " " + domain.Scheme + "://" + domain.Host
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; form-action "+formAction+"; base-uri 'none'; frame-ancestors 'none'")
		if r.Host != p.redirect.Host {
			http.Error(w, "Invalid portal host.", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (p *portal) callback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	p.mu.Lock()
	if p.authorization.State == "" && p.enrollment != nil {
		p.mu.Unlock()
		p.completePasskeyEnrollment(w, r)
		return
	}
	if p.authorization.State == "" || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(p.authorization.State)) != 1 {
		p.mu.Unlock()
		http.Error(w, "Invalid or expired account login request.", http.StatusBadRequest)
		return
	}
	verifier := p.authorization.Verifier
	p.authorization = auth.Authorization{}
	p.mu.Unlock()

	if query.Get("error") != "" || query.Get("code") == "" {
		http.Error(w, "Cognito login failed. Restart trustssh account to try again.", http.StatusBadRequest)
		return
	}
	tokens, err := auth.ExchangeCode(p.cfg, query.Get("code"), verifier)
	if err != nil {
		http.Error(w, "Account login failed. Restart trustssh account to try again.", http.StatusBadGateway)
		return
	}
	claims, err := auth.DecodeIDTokenClaims(tokens.IDToken)
	if err != nil || claims.Subject == "" {
		http.Error(w, "Could not read account details. Restart trustssh account to try again.", http.StatusBadGateway)
		return
	}

	p.mu.Lock()
	p.user = &accountSession{
		details:     accountDetails{Subject: claims.Subject},
		accessToken: tokens.AccessToken,
	}
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    p.session,
		Path:     "/account",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func (p *portal) authenticated(r *http.Request) (accountSession, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(p.session)) != 1 {
		return accountSession{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.user == nil {
		return accountSession{}, false
	}
	return *p.user, true
}

func (p *portal) account(w http.ResponseWriter, r *http.Request) {
	user, ok := p.authenticated(r)
	if !ok {
		http.Error(w, "Sign in through trustssh account to access the portal.", http.StatusUnauthorized)
		return
	}
	details, err := getAccountDetails(r.Context(), p.cognito, user.accessToken)
	if err != nil {
		http.Error(w, "Unable to retrieve account details from Cognito. Refresh the page or restart trustssh account.", http.StatusBadGateway)
		return
	}
	if details.Subject != user.details.Subject {
		http.Error(w, "Cognito account did not match the signed-in user.", http.StatusForbidden)
		return
	}
	details.Principals, err = api.GetPrincipals(r.Context(), p.cfg, user.accessToken)
	details.PrincipalsUnavailable = err != nil
	p.mu.Lock()
	if p.user == nil {
		p.mu.Unlock()
		http.Error(w, "Account session required.", http.StatusUnauthorized)
		return
	}
	p.user.details = details
	p.mu.Unlock()
	cfg, err := config.Load()
	if err != nil {
		http.Error(w, "Unable to read local SSH preferences.", http.StatusInternalServerError)
		return
	}
	p.renderAccount(w, details, cfg, r.URL.Query().Get("preferences") == "saved", "", http.StatusOK)
}

func durationMinutes(cfg config.Config) string {
	return strconv.FormatFloat(float64(cfg.DefaultDurationSeconds)/60, 'f', -1, 64)
}

func (p *portal) renderAccount(w http.ResponseWriter, details accountDetails, cfg config.Config, saved bool, message string, status int) {
	data := struct {
		Details         accountDetails
		DurationMinutes string
		WholeMinutes    bool
		SetDefaultKey   bool
		CSRF            string
		Saved           bool
		PreferenceError string
	}{
		Details:         details,
		DurationMinutes: durationMinutes(cfg),
		WholeMinutes:    cfg.DefaultDurationSeconds >= 60 && cfg.DefaultDurationSeconds%60 == 0,
		SetDefaultKey:   cfg.SetDefaultKey,
		CSRF:            p.csrf,
		Saved:           saved,
		PreferenceError: message,
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	render(w, "account.html", data)
}

func (p *portal) authenticatedForm(w http.ResponseWriter, r *http.Request) (accountSession, bool) {
	user, ok := p.authenticated(r)
	if !ok {
		http.Error(w, "Account session required.", http.StatusUnauthorized)
		return accountSession{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	origin := r.Header.Get("Origin")
	if (origin != "" && origin != "http://"+p.redirect.Host) || r.ParseForm() != nil ||
		subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(p.csrf)) != 1 {
		http.Error(w, "Invalid account request.", http.StatusForbidden)
		return accountSession{}, false
	}
	return user, true
}

func (p *portal) updatePreferences(w http.ResponseWriter, r *http.Request) {
	if _, ok := p.authenticatedForm(w, r); !ok {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.user == nil {
		http.Error(w, "Account session required.", http.StatusUnauthorized)
		return
	}
	current, err := config.Load()
	if err != nil {
		http.Error(w, "Unable to read local SSH preferences.", http.StatusInternalServerError)
		return
	}

	duration := r.PostForm.Get("duration_minutes")
	seconds, durationErr := config.ParseMinutesToSeconds(duration)
	if duration == durationMinutes(current) {
		seconds, durationErr = current.DefaultDurationSeconds, nil
	}
	key := r.PostForm.Get("set_default_key")
	if len(r.PostForm["duration_minutes"]) != 1 || durationErr != nil || seconds <= 0 ||
		len(r.PostForm["set_default_key"]) != 1 || (key != "true" && key != "false") {
		p.renderAccount(w, p.user.details, current, false, "Enter a positive whole number of minutes and select a default key preference.", http.StatusBadRequest)
		return
	}

	if err := sshconfig.SavePreferences(seconds, key == "true"); err != nil {
		fmt.Printf("Unable to save SSH preferences: %v\n", err)
		p.renderAccount(w, p.user.details, current, false, "Unable to save SSH preferences. Check the terminal and try again.", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/account?preferences=saved#preferences", http.StatusSeeOther)
}

func (p *portal) closeAccount(w http.ResponseWriter, r *http.Request) {
	if _, ok := p.authenticatedForm(w, r); !ok {
		return
	}
	p.mu.Lock()
	p.user = nil
	p.enrollment = nil
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Path:     "/account",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	render(w, "closed.html", nil)
	p.close()
}

func render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "Unable to display account page.", http.StatusInternalServerError)
	}
}
