// Command fakeidp plays an OpenID Connect provider for the end-to-end tests of auth.type oidc.
// Test use only: it logs anybody in without asking anything.
//
//	fakeidp -addr 127.0.0.1:18095 [-client-id local-registry] [-post-logout-redirect-uri <url>]
//
// The secrets come from the environment, never from the command line:
//
//	FAKEIDP_CLIENT_SECRET  the secret of the client (client_secret_basic)
//	FAKEIDP_PASSWORDS      the passwords of the users, as alice=<password>,bob=<password>
//
// It serves, on the issuer http://<addr>:
//
//	GET  /.well-known/openid-configuration  discovery
//	GET  /keys                              the JWKS of its ES256 key, made at start
//	GET  /authorize                         the login page: it logs in the user of login_hint
//	                                        (alice by default) at once, and sends the browser
//	                                        back to redirect_uri with a code; login_hint=deny
//	                                        sends it back with error=access_denied
//	POST /token                             the code (with its PKCE verifier) or the password
//	                                        grant, for an ID token
//	GET|POST /logout                        end_session_endpoint (RP-Initiated Logout 1.0): with
//	                                        an id_token_hint it signed for the client, it sends the
//	                                        browser back to post_logout_redirect_uri with state;
//	                                        without, it shows a confirmation page, as an issuer
//	                                        must. post_logout_redirect_uri must be the one of
//	                                        -post-logout-redirect-uri, as registered at an issuer
//
// The users are fixed: alice is in the group lr-publish, bob in none.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// keyID names the signing key in the JWKS and in the header of the ID tokens.
const keyID = "fakeidp-1"

// codeTTL is how long a code may wait before the token endpoint trades it.
const codeTTL = time.Minute

// groups are the groups of the users, in the groups claim.
var groups = map[string][]string{"alice": {"lr-publish"}, "bob": {}}

// issuedCode is a code the login page handed out, with what its ID token must hold.
type issuedCode struct {
	user, clientID, redirectURI, nonce, challenge string
	created                                       time.Time
}

// provider is the identity provider.
type provider struct {
	issuer       string
	clientID     string
	clientSecret string
	// postLogoutRedirectURI is the only post_logout_redirect_uri accepted ("" accepts none).
	postLogoutRedirectURI string
	passwords             map[string]string
	key                   *ecdsa.PrivateKey

	mutex sync.Mutex
	codes map[string]issuedCode
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fakeidp:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:18095", "address to listen on; the issuer is http://<addr>")
	clientID := flag.String("client-id", "local-registry", "the client allowed to log in")
	postLogoutRedirectURI := flag.String("post-logout-redirect-uri", "", "the post_logout_redirect_uri registered for the client")
	flag.Parse()

	clientSecret := os.Getenv("FAKEIDP_CLIENT_SECRET")
	if clientSecret == "" {
		return errors.New("FAKEIDP_CLIENT_SECRET is empty")
	}
	passwords, err := parsePasswords(os.Getenv("FAKEIDP_PASSWORDS"))
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	idp := &provider{
		issuer: "http://" + *addr, clientID: *clientID, clientSecret: clientSecret,
		passwords: passwords, key: key, codes: map[string]issuedCode{},
		postLogoutRedirectURI: *postLogoutRedirectURI,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", idp.discovery)
	mux.HandleFunc("GET /keys", idp.keys)
	mux.HandleFunc("GET /authorize", idp.authorize)
	mux.HandleFunc("POST /token", idp.token)
	mux.HandleFunc("GET /logout", idp.logout)
	mux.HandleFunc("POST /logout", idp.logout)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	log.Printf("fakeidp: issuer %s, client %s", idp.issuer, idp.clientID)
	server := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return server.ListenAndServe()
}

// parsePasswords reads FAKEIDP_PASSWORDS: user=password pairs, separated by commas, for the
// known users only.
func parsePasswords(value string) (map[string]string, error) {
	passwords := map[string]string{}
	for pair := range strings.SplitSeq(value, ",") {
		user, password, found := strings.Cut(pair, "=")
		if !found || password == "" {
			return nil, errors.New("FAKEIDP_PASSWORDS must be alice=<password>,bob=<password>")
		}
		if _, known := groups[user]; !known {
			return nil, fmt.Errorf("FAKEIDP_PASSWORDS: unknown user %q (want alice or bob)", user)
		}
		passwords[user] = password
	}
	return passwords, nil
}

// discovery serves the OpenID Provider metadata.
func (idp *provider) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         idp.issuer,
		"jwks_uri":                                       idp.issuer + "/keys",
		"authorization_endpoint":                         idp.issuer + "/authorize",
		"token_endpoint":                                 idp.issuer + "/token",
		"end_session_endpoint":                           idp.issuer + "/logout",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "password"},
		"code_challenge_methods_supported":               []string{"S256"},
		"id_token_signing_alg_values_supported":          []string{"ES256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// keys serves the public key as a JWKS.
func (idp *provider) keys(w http.ResponseWriter, _ *http.Request) {
	coordinate := func(value interface{ FillBytes([]byte) []byte }) string {
		return base64.RawURLEncoding.EncodeToString(value.FillBytes(make([]byte, 32)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "EC", "crv": "P-256", "kid": keyID, "alg": "ES256", "use": "sig",
		"x": coordinate(idp.key.X), "y": coordinate(idp.key.Y),
	}}})
}

// authorize is the login page: it checks the request of the client, logs the user of
// login_hint in, and sends the browser back to redirect_uri.
func (idp *provider) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	redirectURI := query.Get("redirect_uri")
	back, err := url.Parse(redirectURI)
	// An error about the client or its redirect_uri is shown here, never sent to redirect_uri.
	switch {
	case query.Get("client_id") != idp.clientID:
		http.Error(w, "unknown client_id", http.StatusBadRequest)
		return
	case err != nil || (back.Scheme != "http" && back.Scheme != "https") || back.Host == "":
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	answer := url.Values{"state": {query.Get("state")}, "iss": {idp.issuer}}
	user := query.Get("login_hint")
	if user == "" {
		user = "alice"
	}
	_, known := groups[user]
	switch {
	case !known: // login_hint=deny, or a user it does not know: the person refused
		answer.Set("error", "access_denied")
	case query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" ||
		!strings.Contains(" "+query.Get("scope")+" ", " openid "):
		answer.Set("error", "invalid_request")
	default:
		code := randomToken()
		idp.mutex.Lock()
		idp.codes[code] = issuedCode{
			user: user, clientID: idp.clientID, redirectURI: redirectURI, nonce: query.Get("nonce"),
			challenge: query.Get("code_challenge"), created: time.Now(),
		}
		idp.mutex.Unlock()
		answer.Set("code", code)
	}
	back.RawQuery = answer.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// token trades a code, or a user name and a password, for an ID token. The client
// authenticates with client_secret_basic.
func (idp *provider) token(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, code string) {
		writeJSON(w, status, map[string]string{"error": code})
	}
	clientID, clientSecret, ok := r.BasicAuth()
	clientID, _ = url.QueryUnescape(clientID)
	clientSecret, _ = url.QueryUnescape(clientSecret)
	if !ok || clientID != idp.clientID || subtle.ConstantTimeCompare([]byte(clientSecret), []byte(idp.clientSecret)) != 1 {
		refuse(http.StatusUnauthorized, "invalid_client")
		return
	}
	if err := r.ParseForm(); err != nil {
		refuse(http.StatusBadRequest, "invalid_request")
		return
	}
	var user, nonce string
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		code := r.PostForm.Get("code")
		idp.mutex.Lock()
		issued, found := idp.codes[code]
		delete(idp.codes, code) // a code serves once
		idp.mutex.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !found || time.Since(issued.created) > codeTTL || issued.redirectURI != r.PostForm.Get("redirect_uri") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != issued.challenge {
			refuse(http.StatusBadRequest, "invalid_grant")
			return
		}
		user, nonce = issued.user, issued.nonce
	case "password":
		user = r.PostForm.Get("username")
		password, known := idp.passwords[user]
		if !known || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("password")), []byte(password)) != 1 {
			refuse(http.StatusBadRequest, "invalid_grant")
			return
		}
		if !strings.Contains(" "+r.PostForm.Get("scope")+" ", " openid ") {
			writeJSON(w, http.StatusOK, map[string]string{"access_token": randomToken(), "token_type": "Bearer"})
			return
		}
	default:
		refuse(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	idToken, err := idp.idToken(user, nonce)
	if err != nil {
		refuse(http.StatusInternalServerError, "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": randomToken(), "token_type": "Bearer", "expires_in": 300, "id_token": idToken,
	})
}

// logout is the end_session_endpoint (OpenID Connect RP-Initiated Logout 1.0 §2-3), in GET or
// POST. An error about the request is shown here, never sent to post_logout_redirect_uri.
// With a valid id_token_hint (an expired one too, as the spec asks), it sends the browser back
// at once; without, it shows the confirmation page a real issuer shows, and stops there.
func (idp *provider) logout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	clientID, redirectURI := r.Form.Get("client_id"), r.Form.Get("post_logout_redirect_uri")
	hint := r.Form.Get("id_token_hint")
	switch {
	case clientID != "" && clientID != idp.clientID:
		http.Error(w, "unknown client_id", http.StatusBadRequest)
		return
	case redirectURI != "" && (idp.postLogoutRedirectURI == "" || redirectURI != idp.postLogoutRedirectURI):
		http.Error(w, "post_logout_redirect_uri not registered", http.StatusBadRequest)
		return
	case hint != "" && !idp.signedForClient(hint):
		http.Error(w, "invalid id_token_hint", http.StatusBadRequest)
		return
	case hint == "" || redirectURI == "":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintln(w, "<!doctype html><title>Log out?</title><p>Do you want to log out of fakeidp?</p>")
		return
	}
	back, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid post_logout_redirect_uri", http.StatusBadRequest)
		return
	}
	if state := r.Form.Get("state"); state != "" {
		back.RawQuery = url.Values{"state": {state}}.Encode()
	}
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// signedForClient reports whether token is an ID token this provider signed for its client,
// expired or not.
func (idp *provider) signedForClient(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(&idp.key.PublicKey, digest[:], r, s) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
	}
	return json.Unmarshal(payload, &claims) == nil && claims.Issuer == idp.issuer && claims.Audience == idp.clientID
}

// idToken signs the ID token of user, with nonce when not empty.
func (idp *provider) idToken(user, nonce string) (string, error) {
	now := time.Now()
	claims := map[string]any{
		"iss": idp.issuer, "aud": idp.clientID, "azp": idp.clientID, "sub": "u-" + user,
		"preferred_username": user, "email": user + "@example.com", "groups": groups[user],
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	encode := func(value any) (string, error) {
		raw, err := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(raw), err
	}
	header, err := encode(map[string]string{"alg": "ES256", "typ": "JWT", "kid": keyID})
	if err != nil {
		return "", err
	}
	payload, err := encode(claims)
	if err != nil {
		return "", err
	}
	signingInput := header + "." + payload
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, idp.key, digest[:])
	if err != nil {
		return "", err
	}
	// JOSE writes an ES256 signature as r||s, 32 bytes each.
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// randomToken returns 256 random bits in base64url: a code, or an access token nobody reads.
func randomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
