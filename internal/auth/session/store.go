// Package session keeps the login sessions of the web interface in memory: a browser logs in
// once and then reads with a cookie holding a random session id. Only the SHA-256 of an id is
// kept, so a memory dump does not give a usable cookie. A restart logs everybody out.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// idBytes is the size of a session id: 256 random bits.
const idBytes = 32

// purgeInterval is how often Run removes the expired sessions and the stale login failures.
const purgeInterval = time.Minute

// Session is one logged-in browser.
type Session struct {
	Principal  auth.Principal
	CreatedAt  time.Time
	LastSeenAt time.Time
	// ExpiresAt is CreatedAt plus the absolute timeout, or the end of the credentials when it
	// comes first: the session ends then, however active.
	ExpiresAt time.Time
	// CSRFToken is the anti-CSRF token of the session: a write authenticated by the cookie must
	// repeat it in a header. Random, given to the browser at the login and by /whoami, never
	// in a cookie: a page of another site cannot read it.
	CSRFToken string
	// IDToken is the ID token of an OIDC login, sent back to the issuer as id_token_hint when
	// the person logs out there too; empty for the other logins. It never leaves the server
	// otherwise: not in /whoami, the audit log, the logs or a URL.
	IDToken string
}

// State is the outcome of Store.Lookup.
type State int

const (
	// Unknown no session has this id (never created, logged out, or dropped by a restart).
	Unknown State = iota
	// Expired the session existed but timed out; Lookup has removed it.
	Expired
	// Valid the session is active; Lookup has refreshed its LastSeenAt.
	Valid
)

// Store holds the sessions, by the SHA-256 of their id. It is safe for concurrent use.
type Store struct {
	cfg auth.SessionConfig
	// now is the clock; tests replace it.
	now func() time.Time

	mu       sync.Mutex
	sessions map[[sha256.Size]byte]*Session
	// sessionsBySubject indexes sessions by Principal.Subject, so a login only looks at the
	// sessions of its caller (see dropOldest). It holds the same *Session values as sessions.
	sessionsBySubject map[string]map[[sha256.Size]byte]*Session
}

// NewStore returns an empty store with the limits of cfg (defaults for its zero values).
func NewStore(cfg auth.SessionConfig) *Store {
	return &Store{
		cfg: cfg.WithDefaults(), now: time.Now,
		sessions:          map[[sha256.Size]byte]*Session{},
		sessionsBySubject: map[string]map[[sha256.Size]byte]*Session{},
	}
}

// Config returns the limits the store applies.
func (s *Store) Config() auth.SessionConfig { return s.cfg }

// Create opens a session for principal and returns its id, to send in the cookie. The id is
// always new: an id sent by the browser is never reused (session fixation). Beyond MaxPerUser
// sessions of the same subject, the oldest are dropped.
func (s *Store) Create(principal auth.Principal) (string, *Session, error) {
	return s.CreateWithIDToken(principal, "")
}

// CreateWithIDToken is Create for an OIDC login: the session also keeps idToken, the ID token
// the issuer gave, for the logout at the issuer.
func (s *Store) CreateWithIDToken(principal auth.Principal, idToken string) (string, *Session, error) {
	raw := make([]byte, idBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	csrfRaw := make([]byte, idBytes)
	if _, err := rand.Read(csrfRaw); err != nil {
		return "", nil, err
	}
	now := s.now()
	created := &Session{
		Principal: principal, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(s.cfg.AbsoluteTimeout),
		CSRFToken: base64.RawURLEncoding.EncodeToString(csrfRaw),
		IDToken:   idToken,
	}
	// A session never outlives the credentials it was opened with, such as the exp of a JWT.
	if !principal.ExpiresAt.IsZero() && principal.ExpiresAt.Before(created.ExpiresAt) {
		created.ExpiresAt = principal.ExpiresAt
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.add(hashID(id), created)
	s.dropOldest(principal.Subject)
	return id, created, nil
}

// dropOldest removes the oldest sessions of subject beyond MaxPerUser. s.mu is held.
func (s *Store) dropOldest(subject string) {
	ofSubject := s.sessionsBySubject[subject]
	for len(ofSubject) > s.cfg.MaxPerUser {
		var oldestKey [sha256.Size]byte
		var oldest *Session
		for key, session := range ofSubject {
			if oldest == nil || session.CreatedAt.Before(oldest.CreatedAt) {
				oldestKey, oldest = key, session
			}
		}
		s.remove(oldestKey)
	}
}

// add stores session under key, in sessions and in its subject's index. s.mu is held.
func (s *Store) add(key [sha256.Size]byte, session *Session) {
	s.sessions[key] = session
	subject := session.Principal.Subject
	ofSubject := s.sessionsBySubject[subject]
	if ofSubject == nil {
		ofSubject = map[[sha256.Size]byte]*Session{}
		s.sessionsBySubject[subject] = ofSubject
	}
	ofSubject[key] = session
}

// remove deletes the session of key from sessions and from its subject's index, and drops
// the index of a subject left without sessions. No-op when key is unknown. s.mu is held.
func (s *Store) remove(key [sha256.Size]byte) {
	session, found := s.sessions[key]
	if !found {
		return
	}
	delete(s.sessions, key)
	subject := session.Principal.Subject
	ofSubject := s.sessionsBySubject[subject]
	delete(ofSubject, key)
	if len(ofSubject) == 0 {
		delete(s.sessionsBySubject, subject)
	}
}

// Lookup returns the session of id and its state. A valid session gets its LastSeenAt
// refreshed; an expired one is removed and returned, so the caller can audit it.
func (s *Store) Lookup(id string) (*Session, State) {
	key := hashID(id)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.sessions[key]
	if !ok {
		return nil, Unknown
	}
	if s.expired(found, now) {
		s.remove(key)
		return found, Expired
	}
	found.LastSeenAt = now
	return found, Valid
}

// Delete removes the session of id and returns it, nil when there is none (logout).
func (s *Store) Delete(id string) *Session {
	key := hashID(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.sessions[key]
	s.remove(key)
	return found
}

// Len returns the number of sessions held, expired ones not purged yet included.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Purge removes the expired sessions and returns how many it removed.
func (s *Store) Purge() int {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for key, session := range s.sessions {
		if s.expired(session, now) {
			s.remove(key)
			removed++
		}
	}
	return removed
}

// expired reports whether session has timed out at now: idle for longer than IdleTimeout, or
// past its absolute expiry.
func (s *Store) expired(session *Session, now time.Time) bool {
	return !now.Before(session.ExpiresAt) || now.Sub(session.LastSeenAt) >= s.cfg.IdleTimeout
}

// Run purges the store, and limiter when not nil, every minute until ctx is done.
func (s *Store) Run(ctx context.Context, limiter *LoginLimiter) {
	ticker := time.NewTicker(purgeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Purge()
			if limiter != nil {
				limiter.Purge()
			}
		}
	}
}

// hashID is the key of a session id in the store.
func hashID(id string) [sha256.Size]byte {
	return sha256.Sum256([]byte(id))
}
