// Package oidc logs people in to the web interface with the issuers of auth.oauth2 that have a
// login block (auth.type oidc), in two ways:
//
//   - redirect: the browser goes to the issuer's login page, and comes back with a code that
//     the server trades for an ID token (Authorization Code with PKCE, RFC 6749 and 7636,
//     OpenID Connect Core 1.0 §3.1);
//   - self-login: the login form of the web interface sends a user name and a password, which
//     the server checks at the issuer (password grant, RFC 6749 §4.3).
//
// Either way the ID token is verified by package oauth2 (signature, issuer, audience, nonce,
// claims, permissions), and the caller it names gets a login session. This package holds no
// HTTP route: the routes, the cookies and the sessions are in package endpoints.
package oidc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oauth2"
)

// Verifier verifies the ID tokens of the issuers and knows their login endpoints: the
// oauth2.OAuth2Authenticator of the server.
type Verifier interface {
	VerifyIDToken(ctx context.Context, issuerName, token, nonce string) (*auth.Principal, error)
	LoginEndpoints(ctx context.Context, issuerName string) (oauth2.Endpoints, error)
	// KnownLoginEndpoints returns the endpoints kept from the last discovery, without reading it.
	KnownLoginEndpoints(issuerName string) oauth2.Endpoints
}

// Failure is a refused login; Reason says why, for the audit log, never with a secret.
type Failure struct {
	Reason string
	// LoginError is what the web interface is told of a refused redirect login: LoginDenied,
	// LoginExpired, or LoginFailed when empty.
	LoginError string
}

// The login_error the web interface gets after a refused redirect login: no more detail, the
// audit log has it.
const (
	// LoginDenied the person refused, or the issuer refused the person (error=access_denied).
	LoginDenied = "denied"
	// LoginExpired the login took longer than PendingTTL, or its state was used already.
	LoginExpired = "expired"
	// LoginFailed anything else, such as an ID token refused or an issuer out of reach.
	LoginFailed = "failed"
)

// LoginErrorOf returns the login_error of a refused redirect login.
func LoginErrorOf(err error) string {
	var failure *Failure
	if errors.As(err, &failure) && failure.LoginError != "" {
		return failure.LoginError
	}
	return LoginFailed
}

func (f *Failure) Error() string { return "login refused: " + f.Reason }

// RefusalReason gives the reason to auth.RefusalReason.
func (f *Failure) RefusalReason() string { return f.Reason }

// Unwrap makes a refused login an auth.ErrInvalidCredentials.
func (f *Failure) Unwrap() error { return auth.ErrInvalidCredentials }

func refuse(reason string) error { return &Failure{Reason: reason} }

// ErrNoLogin is returned for an issuer without a login of the asked kind: the route answers
// 404, as for an unknown issuer.
var ErrNoLogin = errors.New("no such login")

// ErrBusy is returned when too many redirect logins are in progress.
var ErrBusy = errors.New("too many logins in progress: retry later")

// maxReturnTo bounds the path a redirect login brings the browser back to.
const maxReturnTo = 2048

// Provider describes a login to the web interface, as GET /capabilities announces it: never a
// client id, a secret or an address of the issuer.
type Provider struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Redirect  bool   `json:"redirect"`
	SelfLogin bool   `json:"selfLogin"`
}

// login is the login block of one issuer, with its defaults applied.
type login struct {
	provider    Provider
	issuerURL   string // the iss of the issuer, which an iss parameter of the callback must repeat
	client      credentials
	scopes      []string
	callbackURL string
	// logoutCallbackURL is the post_logout_redirect_uri of a logout at the issuer; "" when
	// unknown or invalid: the logout at the issuer is then not offered.
	logoutCallbackURL string
}

// Identity is the outcome of a successful login: the caller, and the ID token that named it,
// kept in the session for the logout at the issuer (id_token_hint). The ID token is a
// credential: it is never logged, audited, nor sent to the browser.
type Identity struct {
	Principal *auth.Principal
	IDToken   string
}

// Service runs the logins of the issuers that have one.
type Service struct {
	verifier Verifier
	logins   map[string]login
	order    []string // the issuer names, in the order of the configuration
	pending  *pendingStore
	tokens   *tokenClient
}

// New prepares the logins of the issuers of cfg that have a login block. publicURL is
// public-url, from which a redirect login builds its callback when redirect-url is empty. cfg
// must have been validated (auth.ValidateLogin, auth.ValidateCallbacks).
func New(cfg *auth.OAuth2Config, publicURL string, verifier Verifier) (*Service, error) {
	if !cfg.HasLogin() {
		return nil, errors.New("oidc: no issuer of auth.oauth2 has a login block")
	}
	service := &Service{verifier: verifier, logins: map[string]login{}, pending: newPendingStore(), tokens: newTokenClient()}
	for _, issuer := range cfg.WithDefaults().Issuers {
		if issuer.Login == nil {
			continue
		}
		block := *issuer.Login
		entry := login{
			provider:    Provider{Name: issuer.Name, Label: block.Label, Redirect: block.RedirectEnabled(), SelfLogin: block.SelfLogin},
			issuerURL:   issuer.Issuer,
			client:      credentials{clientID: block.ClientID, clientSecret: block.ClientSecret},
			scopes:      block.Scopes,
			callbackURL: block.CallbackURL(issuer.Name, publicURL),
		}
		if logoutCallback := block.LogoutCallbackURL(issuer.Name, publicURL); logoutCallback != "" {
			// logout-redirect-url was checked with the configuration; a default built from a
			// public-url that does not fit only turns the logout at the issuer off.
			if err := auth.CheckLogoutCallbackURL(issuer.Name, logoutCallback); err != nil {
				slog.Warn("oidc: no logout at the issuer: invalid logout callback", "issuer", issuer.Name, "error", err)
			} else {
				entry.logoutCallbackURL = logoutCallback
			}
		}
		if entry.provider.Redirect && entry.callbackURL == "" {
			return nil, fmt.Errorf("oidc: issuer %q: a redirect login needs public-url or redirect-url", issuer.Name)
		}
		service.logins[issuer.Name] = entry
		service.order = append(service.order, issuer.Name)
	}
	return service, nil
}

// Providers lists the logins, in the order of the configuration.
func (s *Service) Providers() []Provider {
	providers := make([]Provider, 0, len(s.order))
	for _, name := range s.order {
		providers = append(providers, s.logins[name].provider)
	}
	return providers
}

// Run reads the discovery document of each issuer once, so that LogoutOffered knows its
// end_session_endpoint before the first login (an issuer out of reach is read again at the
// first login), then purges the expired redirect logins until ctx ends.
func (s *Service) Run(ctx context.Context) {
	go func() {
		for _, name := range s.order {
			_, _ = s.verifier.LoginEndpoints(ctx, name) // a failure is logged there
		}
	}()
	s.pending.run(ctx)
}

// BeginRedirect starts a redirect login with the issuer named issuerName: it keeps a new state,
// nonce and PKCE verifier for PendingTTL, and returns the address of the issuer's login page to
// send the browser to, and the state, which the caller binds to the browser with a cookie.
// returnTo is the path of the web interface to come back to ("" for its root); see
// CleanReturnTo.
func (s *Service) BeginRedirect(ctx context.Context, issuerName, returnTo string) (authorizationURL, state string, err error) {
	entry, found := s.logins[issuerName]
	if !found || !entry.provider.Redirect {
		return "", "", ErrNoLogin
	}
	returnTo, err = CleanReturnTo(returnTo)
	if err != nil {
		return "", "", err
	}
	endpoints, err := s.verifier.LoginEndpoints(ctx, issuerName)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	pending := pendingLogin{issuer: issuerName, nonce: randomToken(), verifier: randomToken(), returnTo: returnTo}
	state, kept := s.pending.add(pending)
	if !kept {
		return "", "", ErrBusy
	}
	address, err := url.Parse(endpoints.Authorization)
	if err != nil {
		return "", "", fmt.Errorf("%w: authorization_endpoint: %v", ErrUnavailable, err)
	}
	query := address.Query() // an endpoint may carry its own parameters: keep them
	query.Set("response_type", "code")
	query.Set("client_id", entry.client.clientID)
	query.Set("redirect_uri", entry.callbackURL)
	query.Set("scope", strings.Join(entry.scopes, " "))
	query.Set("state", state)
	query.Set("nonce", pending.nonce)
	query.Set("code_challenge", codeChallenge(pending.verifier))
	query.Set("code_challenge_method", "S256")
	address.RawQuery = query.Encode()
	return address.String(), state, nil
}

// Callback holds the query parameters the issuer sends the browser back with (RFC 6749 §4.1.2,
// RFC 9207).
type Callback struct {
	State string
	Code  string
	// Error is the error code of a refused login, such as access_denied: then there is no code.
	Error string
	// Issuer is the iss parameter, sent by issuers that support RFC 9207; empty otherwise.
	Issuer string
}

// FinishRedirect ends a redirect login: the state of callback must be one that BeginRedirect
// returned for this issuer, less than PendingTTL ago, and not used yet. It trades the code for
// an ID token, verifies it with the nonce of the login, and returns the caller and the path to
// bring the browser back to (also when the login is refused, once the state is known).
func (s *Service) FinishRedirect(ctx context.Context, issuerName string, callback Callback) (*Identity, string, error) {
	entry, found := s.logins[issuerName]
	if !found || !entry.provider.Redirect {
		return nil, "", ErrNoLogin
	}
	pending, found := s.pending.take(callback.State)
	switch {
	case !found:
		return nil, "", &Failure{Reason: "state unknown, used or expired", LoginError: LoginExpired}
	case pending.issuer != issuerName:
		return nil, "", refuse("state of another issuer")
	case pending.logout:
		return nil, "", refuse("state of a logout")
	case callback.Issuer != "" && callback.Issuer != entry.issuerURL:
		// RFC 9207: the answer comes from another issuer than the one the login went to (mix-up).
		return nil, pending.returnTo, refuse("iss parameter mismatch")
	case callback.Error == "access_denied":
		return nil, pending.returnTo, &Failure{Reason: "issuer answered access_denied", LoginError: LoginDenied}
	case callback.Error != "":
		return nil, pending.returnTo, refuse("issuer answered " + errorCode(callback.Error))
	case callback.Code == "":
		return nil, pending.returnTo, refuse("no code")
	}
	endpoints, err := s.verifier.LoginEndpoints(ctx, issuerName)
	if err != nil {
		return nil, pending.returnTo, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	idToken, err := s.tokens.exchangeCode(auth.WithProviderCall(ctx, issuerName, "code_exchange"), endpoints.Token, entry.client, callback.Code, entry.callbackURL, pending.verifier)
	if err != nil {
		return nil, pending.returnTo, err
	}
	principal, err := s.verifier.VerifyIDToken(ctx, issuerName, idToken, pending.nonce)
	if err != nil {
		return nil, pending.returnTo, err
	}
	return &Identity{Principal: principal, IDToken: idToken}, pending.returnTo, nil
}

// CancelRedirect forgets the redirect login of state, if any, so that it cannot end anymore,
// and returns the path it would have brought the browser back to ("/" when unknown).
func (s *Service) CancelRedirect(state string) string {
	if pending, found := s.pending.take(state); found {
		return pending.returnTo
	}
	return "/"
}

// SelfLogin checks username and password at the issuer named issuerName (password grant) and
// returns the caller its ID token names. The password is neither kept nor logged.
func (s *Service) SelfLogin(ctx context.Context, issuerName, username, password string) (*Identity, error) {
	entry, found := s.logins[issuerName]
	if !found || !entry.provider.SelfLogin {
		return nil, ErrNoLogin
	}
	if username == "" || password == "" {
		return nil, refuse("empty user name or password")
	}
	endpoints, err := s.verifier.LoginEndpoints(ctx, issuerName)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	idToken, err := s.tokens.passwordGrant(auth.WithProviderCall(ctx, issuerName, "password_grant"), endpoints.Token, entry.client, username, password, entry.scopes)
	if err != nil {
		return nil, err
	}
	// The password grant carries no nonce: the ID token comes straight from the token endpoint,
	// over https, in answer to this request.
	principal, err := s.verifier.VerifyIDToken(ctx, issuerName, idToken, "")
	if err != nil {
		return nil, err
	}
	return &Identity{Principal: principal, IDToken: idToken}, nil
}

// ErrNoLogout is returned for an issuer that offers no logout: no end_session_endpoint in its
// discovery document, or no post_logout_redirect_uri known (public-url, logout-redirect-url).
var ErrNoLogout = errors.New("no logout at the issuer")

// LogoutRequest is a logout at the issuer (OpenID Connect RP-Initiated Logout 1.0 §2): the
// browser is sent to EndSession with Parameters.
type LogoutRequest struct {
	// EndSession is the end_session_endpoint of the issuer.
	EndSession string
	// Parameters are client_id, post_logout_redirect_uri, state and, when known,
	// id_token_hint. The ID token is a credential: send them in a POST body, never in a URL.
	Parameters url.Values
}

// BeginLogout starts a logout at the issuer named issuerName: it keeps a new state for
// PendingTTL with returnTo (see CleanReturnTo), and returns where to send the browser.
// idToken, the ID token of the session ("" when unknown), becomes id_token_hint: the issuer
// then logs the person out without asking. Without it, the issuer asks for a confirmation.
func (s *Service) BeginLogout(ctx context.Context, issuerName, returnTo, idToken string) (*LogoutRequest, error) {
	entry, found := s.logins[issuerName]
	if !found {
		return nil, ErrNoLogin
	}
	if entry.logoutCallbackURL == "" {
		return nil, ErrNoLogout
	}
	returnTo, err := CleanReturnTo(returnTo)
	if err != nil {
		return nil, err
	}
	endpoints, err := s.verifier.LoginEndpoints(ctx, issuerName)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if endpoints.EndSession == "" {
		return nil, ErrNoLogout
	}
	state, kept := s.pending.add(pendingLogin{issuer: issuerName, returnTo: returnTo, logout: true})
	if !kept {
		return nil, ErrBusy
	}
	parameters := url.Values{
		"client_id":                {entry.client.clientID},
		"post_logout_redirect_uri": {entry.logoutCallbackURL},
		"state":                    {state},
	}
	if idToken != "" {
		parameters.Set("id_token_hint", idToken)
	}
	return &LogoutRequest{EndSession: endpoints.EndSession, Parameters: parameters}, nil
}

// FinishLogout ends a logout at the issuer named issuerName, when the issuer sends the browser
// back, and returns the path of the web interface to bring it back to. A state unknown, used,
// expired, of a login or of another issuer gives the root of the web interface: the logout at
// the issuer happened anyway, and the state grants nothing. ErrNoLogin for an unknown issuer.
func (s *Service) FinishLogout(issuerName, state string) (string, error) {
	if _, found := s.logins[issuerName]; !found {
		return "", ErrNoLogin
	}
	pending, found := s.pending.take(state)
	if !found || !pending.logout || pending.issuer != issuerName {
		return "/", nil
	}
	return pending.returnTo, nil
}

// LogoutOffered reports whether the issuer named issuerName offers the logout at the issuer: a
// post_logout_redirect_uri is known, and its last discovery gave an end_session_endpoint. It
// never waits for the issuer.
func (s *Service) LogoutOffered(issuerName string) bool {
	entry, found := s.logins[issuerName]
	return found && entry.logoutCallbackURL != "" && s.verifier.KnownLoginEndpoints(issuerName).EndSession != ""
}

// LogoutCallbackURL returns the post_logout_redirect_uri of the issuer named issuerName, ""
// when the logout at the issuer is not offered.
func (s *Service) LogoutCallbackURL(issuerName string) string {
	return s.logins[issuerName].logoutCallbackURL
}

// CleanReturnTo checks the path a redirect login brings the browser back to, so that a login
// link cannot send a person to another site (open redirect): a path of the web interface,
// starting with one /, without scheme, host, backslash or control character, at most
// maxReturnTo long. "" becomes "/".
func CleanReturnTo(returnTo string) (string, error) {
	if returnTo == "" {
		return "/", nil
	}
	invalid := fmt.Errorf("%w: return_to must be a path of the web interface, such as /products", ErrInvalidReturnTo)
	if len(returnTo) > maxReturnTo || !strings.HasPrefix(returnTo, "/") || strings.HasPrefix(returnTo, "//") ||
		strings.ContainsAny(returnTo, "\\") || strings.ContainsFunc(returnTo, func(char rune) bool { return char < 0x20 || char == 0x7f }) {
		return "", invalid
	}
	parsed, err := url.Parse(returnTo)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return "", invalid
	}
	return returnTo, nil
}

// ErrInvalidReturnTo is returned for a return_to that is not a path of the web interface.
var ErrInvalidReturnTo = errors.New("invalid return_to")
