package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"
)

const (
	// PendingTTL is how long a redirect login may take between the login route and the
	// callback: the time to type a password at the issuer.
	PendingTTL = 5 * time.Minute
	// maxPending caps the redirect logins in progress, so that a flood of login requests cannot
	// fill the memory; beyond it, a new login is refused until older ones end or expire.
	maxPending = 1000
	// purgeInterval spaces the purges of the expired logins.
	purgeInterval = time.Minute
)

// pendingLogin is a redirect login between the login route and the callback, or a logout at
// the issuer between the logout route and its callback. Only the server knows nonce and
// verifier: the issuer only ever sees the nonce inside the ID token it signs, and the
// challenge derived from the verifier.
type pendingLogin struct {
	issuer   string
	nonce    string
	verifier string
	returnTo string
	// logout marks a logout at the issuer (RP-Initiated Logout) rather than a login: its state
	// only brings the browser back to returnTo, and a login callback refuses it.
	logout  bool
	created time.Time
}

// pendingStore keeps the redirect logins in progress, in memory, by the sha256 of their state:
// the state itself travels in URLs and is never kept. A restart drops them; the person clicks
// again.
type pendingStore struct {
	now    func() time.Time
	mutex  sync.Mutex
	logins map[[sha256.Size]byte]pendingLogin
}

func newPendingStore() *pendingStore {
	return &pendingStore{now: time.Now, logins: map[[sha256.Size]byte]pendingLogin{}}
}

// add keeps login under a new random state, and returns the state; false when maxPending
// logins are already in progress.
func (store *pendingStore) add(login pendingLogin) (string, bool) {
	state := randomToken()
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.purgeLocked()
	if len(store.logins) >= maxPending {
		return "", false
	}
	login.created = store.now()
	store.logins[sha256.Sum256([]byte(state))] = login
	return state, true
}

// take returns the login of state and forgets it: a state serves once. False when state is
// unknown, already used, or older than PendingTTL.
func (store *pendingStore) take(state string) (pendingLogin, bool) {
	key := sha256.Sum256([]byte(state))
	store.mutex.Lock()
	defer store.mutex.Unlock()
	login, found := store.logins[key]
	delete(store.logins, key)
	if !found || store.expired(login) {
		return pendingLogin{}, false
	}
	return login, true
}

// len returns the number of logins kept, expired ones included.
func (store *pendingStore) len() int {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	return len(store.logins)
}

// purgeLocked forgets the expired logins; the caller holds the mutex.
func (store *pendingStore) purgeLocked() {
	for key, login := range store.logins {
		if store.expired(login) {
			delete(store.logins, key)
		}
	}
}

func (store *pendingStore) expired(login pendingLogin) bool {
	return store.now().Sub(login.created) >= PendingTTL
}

// run purges the expired logins every purgeInterval until ctx ends.
func (store *pendingStore) run(ctx context.Context) {
	ticker := time.NewTicker(purgeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			store.mutex.Lock()
			store.purgeLocked()
			store.mutex.Unlock()
		}
	}
}

// randomToken returns 256 random bits, base64url without padding (43 characters): a state, a
// nonce, or a PKCE code verifier (RFC 7636 §4.1 asks for 43 to 128 characters).
func randomToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

func randomBytes(size int) []byte {
	data := make([]byte, size)
	_, _ = rand.Read(data) // crypto/rand.Read never fails (it panics if the system cannot give randomness)
	return data
}

// codeChallenge is the S256 challenge of a PKCE code verifier (RFC 7636 §4.2).
func codeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
