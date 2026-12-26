package oauth2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

const (
	// forcedRefreshInterval spaces the fetches a token triggers, with an unknown kid or while
	// the provider is down: a flood of crafted tokens cannot hammer the provider.
	forcedRefreshInterval = time.Minute
	// fetchTimeout bounds one request to the provider.
	fetchTimeout = 10 * time.Second
	// maxKeyDocumentSize bounds a discovery document or a JWKS.
	maxKeyDocumentSize = 1 << 20
)

// issuerKeys holds the verification keys of one issuer: read once from a PEM file, or fetched
// from its JWKS (found by OIDC discovery unless jwks-url is set), kept in memory and fetched
// again every jwks-refresh, or sooner when a token names an unknown kid.
//
// A provider that cannot be reached does not stop the server: its tokens are refused until a
// fetch succeeds, and the keys already fetched are kept when a later fetch fails.
type issuerKeys struct {
	name    string
	issuer  string
	jwksURL string // empty: discovery
	// fromFile is true for public-key-file: the keys never change.
	fromFile bool
	refresh  time.Duration
	client   *http.Client
	now      func() time.Time

	// fetchMutex lets one fetch run at a time, and guards discoveredURL.
	fetchMutex sync.Mutex
	// discoveredURL is the jwks_uri of the last discovery, kept so that a refresh reads the
	// JWKS alone; it is forgotten when reading the JWKS fails, and the next fetch discovers again.
	discoveredURL string

	// mutex guards the fields below.
	mutex sync.RWMutex
	keys  []publicKey
	// lastTry is when the last fetch started, successful or not.
	lastTry time.Time
	// endpoints are those of the last discovery; lastDiscovery is when loginEndpoints last
	// read the discovery document itself (keys from jwks-url or a file, or a failed discovery).
	endpoints     Endpoints
	lastDiscovery time.Time
}

// Endpoints are the addresses of an issuer that a login uses, read in its discovery document.
type Endpoints struct {
	// Authorization is where a browser is sent to log in (authorization_endpoint).
	Authorization string
	// Token is where the server exchanges a code, or a password, for tokens (token_endpoint).
	Token string
	// EndSession is where a browser is sent to log out at the issuer (end_session_endpoint,
	// OpenID Connect RP-Initiated Logout 1.0). Empty when the issuer does not offer it, or
	// offers it at an address that is not https (http towards the loopback only).
	EndSession string
}

// discoveryDocument is the part of an OIDC discovery document the server reads.
type discoveryDocument struct {
	Issuer                string `json:"issuer"`
	JWKSURI               string `json:"jwks_uri"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

// newIssuerKeys prepares the keys of issuer. A public-key-file is read now, and an invalid one
// is an error; the keys of a JWKS are fetched by Run or by the first token.
func newIssuerKeys(issuer auth.Issuer, refresh time.Duration, client *http.Client) (*issuerKeys, error) {
	keys := &issuerKeys{name: issuer.Name, issuer: issuer.Issuer, jwksURL: issuer.JWKSURL,
		refresh: refresh, client: client, now: time.Now}
	if issuer.PublicKeyFile != "" {
		loaded, err := loadPublicKeyFile(issuer.PublicKeyFile)
		if err != nil {
			return nil, fmt.Errorf("auth.oauth2.issuers[%s].public-key-file: %v", issuer.Name, err)
		}
		keys.fromFile, keys.keys = true, loaded
	}
	return keys, nil
}

// newKeyClient is the HTTP client of the key fetches: a short timeout, and redirects only to
// URLs CheckKeyURL accepts, so a redirect cannot downgrade to plain http.
func newKeyClient() *http.Client {
	return &http.Client{
		Timeout:   fetchTimeout,
		Transport: auth.ProviderTransport{},
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return auth.CheckKeyURL(request.URL.String())
		},
	}
}

// find returns the key that checks a signature by keyID with algorithm. A kid the keys do not
// hold fetches the JWKS again, at most once per forcedRefreshInterval. Without kid, the only
// key that fits algorithm is taken; several are ambiguous.
func (k *issuerKeys) find(ctx context.Context, keyID, algorithm string) (publicKey, error) {
	key, err := k.pick(keyID, algorithm)
	if err == nil || k.fromFile {
		return key, err
	}
	// Look again even when this call did not fetch: it may have waited for a fetch that another
	// request started, and that brought the key.
	k.fetchIfDue(ctx)
	return k.pick(keyID, algorithm)
}

// pick looks for the key among the keys held now.
func (k *issuerKeys) pick(keyID, algorithm string) (publicKey, error) {
	k.mutex.RLock()
	defer k.mutex.RUnlock()
	if len(k.keys) == 0 {
		return publicKey{}, refuse("keys of the issuer unavailable")
	}
	var found []publicKey
	for _, key := range k.keys {
		if (keyID == "" || key.keyID == keyID) && key.fits(algorithm) {
			found = append(found, key)
		}
	}
	switch {
	case len(found) == 1, len(found) > 1 && keyID != "":
		return found[0], nil
	case len(found) > 1:
		return publicKey{}, refuse("no kid and several keys fit " + algorithm)
	case keyID != "":
		return publicKey{}, refuse("unknown key id " + quoteReason(keyID))
	default:
		return publicKey{}, refuse("no key fits " + algorithm)
	}
}

// fetchIfDue fetches the keys unless the last try is more recent than forcedRefreshInterval.
// A call that waits for a fetch in progress finds that try recent and does not fetch again.
func (k *issuerKeys) fetchIfDue(ctx context.Context) {
	k.fetchMutex.Lock()
	defer k.fetchMutex.Unlock()
	k.mutex.RLock()
	due := k.lastTry.IsZero() || k.now().Sub(k.lastTry) >= forcedRefreshInterval
	k.mutex.RUnlock()
	if due {
		_ = k.fetchLocked(ctx) // logged by fetchLocked
	}
}

// fetch fetches the keys now, as Run does.
func (k *issuerKeys) fetch(ctx context.Context) error {
	k.fetchMutex.Lock()
	defer k.fetchMutex.Unlock()
	return k.fetchLocked(ctx)
}

// fetchLocked fetches the JWKS, the caller holding fetchMutex. On success the keys are
// replaced; on failure the previous keys are kept and the error is logged.
func (k *issuerKeys) fetchLocked(ctx context.Context) error {
	keys, err := k.download(ctx)
	k.mutex.Lock()
	defer k.mutex.Unlock()
	k.lastTry = k.now()
	if err != nil {
		slog.Warn("oauth2: cannot fetch the keys of an issuer: its tokens are refused until it answers",
			"issuer", k.name, "kept_keys", len(k.keys), "error", err)
		return err
	}
	if len(k.keys) == 0 {
		slog.Info("oauth2: keys fetched", "issuer", k.name, "keys", len(keys))
	}
	k.keys = keys
	return nil
}

// download finds the JWKS URL (jwks-url, else the jwks_uri of the last discovery, else a new
// discovery) and reads the keys. The caller holds fetchMutex.
func (k *issuerKeys) download(ctx context.Context) ([]publicKey, error) {
	jwksURL := k.jwksURL
	if jwksURL == "" {
		if k.discoveredURL == "" {
			discovered, err := k.discover(ctx)
			if err != nil {
				return nil, err
			}
			k.discoveredURL = discovered
		}
		jwksURL = k.discoveredURL
	}
	data, err := k.get(ctx, "jwks", jwksURL)
	if err != nil {
		// The provider may have moved its JWKS: discover again next time.
		k.discoveredURL = ""
		return nil, err
	}
	return parseJWKS(data)
}

// discover reads the OIDC discovery document of the issuer, keeping its login endpoints, and
// returns its jwks_uri.
func (k *issuerKeys) discover(ctx context.Context) (string, error) {
	document, err := k.readDiscovery(ctx)
	if err != nil {
		return "", err
	}
	if document.JWKSURI == "" {
		return "", errors.New("discovery: no jwks_uri")
	}
	if err := auth.CheckKeyURL(document.JWKSURI); err != nil {
		return "", fmt.Errorf("discovery: jwks_uri: %v", err)
	}
	return document.JWKSURI, nil
}

// readDiscovery reads the OIDC discovery document of the issuer, which must name the same
// issuer (OpenID Connect Discovery 1.0 §4.3), and keeps its login endpoints.
func (k *issuerKeys) readDiscovery(ctx context.Context) (discoveryDocument, error) {
	var document discoveryDocument
	data, err := k.get(ctx, "discovery", strings.TrimSuffix(k.issuer, "/")+"/.well-known/openid-configuration")
	if err != nil {
		return document, err
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return document, fmt.Errorf("discovery: %v", err)
	}
	if document.Issuer != k.issuer {
		return document, fmt.Errorf("discovery: the document names issuer %q, want %q", document.Issuer, k.issuer)
	}
	endSession := document.EndSessionEndpoint
	if endSession != "" {
		if err := auth.CheckKeyURL(endSession); err != nil {
			// The logins still work: only the logout at the issuer is not offered.
			slog.Warn("oauth2: end_session_endpoint ignored: the logout at the issuer is not offered",
				"issuer", k.name, "error", err)
			endSession = ""
		}
	}
	k.mutex.Lock()
	k.endpoints = Endpoints{Authorization: document.AuthorizationEndpoint, Token: document.TokenEndpoint, EndSession: endSession}
	k.mutex.Unlock()
	return document, nil
}

// loginEndpoints returns the login endpoints of the issuer, kept from the last discovery.
// Without them (keys from jwks-url or a file, or a discovery that failed), it reads the
// discovery document, at most once per forcedRefreshInterval. Both must be https (http towards
// the loopback only): the token endpoint receives the client secret, the codes and passwords.
func (k *issuerKeys) loginEndpoints(ctx context.Context) (Endpoints, error) {
	endpoints := k.knownEndpoints()
	if endpoints.Token == "" {
		k.fetchMutex.Lock()
		k.mutex.Lock()
		due := k.endpoints.Token == "" && (k.lastDiscovery.IsZero() || k.now().Sub(k.lastDiscovery) >= forcedRefreshInterval)
		if due {
			k.lastDiscovery = k.now()
		}
		k.mutex.Unlock()
		if due {
			if _, err := k.readDiscovery(ctx); err != nil {
				slog.Warn("oauth2: cannot read the discovery document of an issuer: its logins fail until it answers",
					"issuer", k.name, "error", err)
			}
		}
		k.fetchMutex.Unlock()
		endpoints = k.knownEndpoints()
	}
	if endpoints.Authorization == "" || endpoints.Token == "" {
		return Endpoints{}, errors.New("discovery: no authorization_endpoint or token_endpoint")
	}
	if err := auth.CheckKeyURL(endpoints.Authorization); err != nil {
		return Endpoints{}, fmt.Errorf("discovery: authorization_endpoint: %v", err)
	}
	if err := auth.CheckKeyURL(endpoints.Token); err != nil {
		return Endpoints{}, fmt.Errorf("discovery: token_endpoint: %v", err)
	}
	return endpoints, nil
}

// knownEndpoints returns the login endpoints kept from the last discovery.
func (k *issuerKeys) knownEndpoints() Endpoints {
	k.mutex.RLock()
	defer k.mutex.RUnlock()
	return k.endpoints
}

// get reads url, which must answer 200 within maxKeyDocumentSize. operation (discovery, jwks)
// names the call in the debug log of the provider calls (see auth.ProviderTransport).
func (k *issuerKeys) get(ctx context.Context, operation, url string) ([]byte, error) {
	ctx = auth.WithProviderCall(ctx, k.name, operation)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := k.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", url, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxKeyDocumentSize+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %v", url, err)
	}
	if len(data) > maxKeyDocumentSize {
		return nil, fmt.Errorf("GET %s: larger than %d bytes", url, maxKeyDocumentSize)
	}
	return data, nil
}

// Run fetches the keys at once, then every refresh while they come; after a failure it tries
// again every forcedRefreshInterval. It returns when ctx ends. A key file needs no Run.
func (k *issuerKeys) Run(ctx context.Context) {
	if k.fromFile {
		return
	}
	for {
		wait := k.refresh
		if k.fetch(ctx) != nil {
			wait = forcedRefreshInterval
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
