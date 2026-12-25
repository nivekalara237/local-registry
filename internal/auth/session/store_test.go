package session

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// clock is a fake clock the tests move forward.
type clock struct{ current time.Time }

func (c *clock) now() time.Time           { return c.current }
func (c *clock) advance(by time.Duration) { c.current = c.current.Add(by) }

func newTestStore(cfg auth.SessionConfig) (*Store, *clock) {
	fake := &clock{current: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	store := NewStore(cfg)
	store.now = fake.now
	return store, fake
}

var alice = auth.Principal{Subject: "basic:alice", Name: "alice", Method: auth.AuthMethodBasic}

func TestCreateAndLookup(t *testing.T) {
	store, _ := newTestStore(auth.SessionConfig{})
	id, _, err := store.Create(alice)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(id); err != nil || len(raw) != idBytes {
		t.Fatalf("id %q is not %d bytes of base64url", id, idBytes)
	}
	other, _, _ := store.Create(alice)
	if other == id {
		t.Fatal("two logins got the same id")
	}
	found, state := store.Lookup(id)
	if state != Valid || found.Principal.Subject != "basic:alice" {
		t.Fatalf("Lookup = %v, %v", found, state)
	}
	if _, state := store.Lookup("not-an-id"); state != Unknown {
		t.Fatalf("unknown id: state %v", state)
	}
	for key := range store.sessions {
		if string(key[:]) == id {
			t.Fatal("the store keeps the id itself")
		}
	}
}

func TestIdleTimeout(t *testing.T) {
	store, fake := newTestStore(auth.SessionConfig{IdleTimeout: time.Hour, AbsoluteTimeout: 24 * time.Hour})
	id, _, _ := store.Create(alice)
	fake.advance(50 * time.Minute)
	if _, state := store.Lookup(id); state != Valid {
		t.Fatal("a session used within the idle timeout expired")
	}
	fake.advance(50 * time.Minute) // 50 min after the last use: still valid
	if _, state := store.Lookup(id); state != Valid {
		t.Fatal("using the session did not refresh it")
	}
	fake.advance(time.Hour)
	if found, state := store.Lookup(id); state != Expired || found == nil {
		t.Fatalf("idle session: state %v", state)
	}
	if _, state := store.Lookup(id); state != Unknown {
		t.Fatal("an expired session was not removed")
	}
}

func TestAbsoluteTimeout(t *testing.T) {
	store, fake := newTestStore(auth.SessionConfig{IdleTimeout: time.Hour, AbsoluteTimeout: 2 * time.Hour})
	id, _, _ := store.Create(alice)
	for range 3 {
		fake.advance(45 * time.Minute)
		store.Lookup(id)
	}
	if _, state := store.Lookup(id); state != Unknown {
		t.Fatal("an active session outlived its absolute timeout")
	}
}

func TestMaxPerUserDropsTheOldest(t *testing.T) {
	store, fake := newTestStore(auth.SessionConfig{MaxPerUser: 2})
	first, _, _ := store.Create(alice)
	fake.advance(time.Second)
	second, _, _ := store.Create(alice)
	fake.advance(time.Second)
	third, _, _ := store.Create(alice)
	bob := auth.Principal{Subject: "basic:bob"}
	bobID, _, _ := store.Create(bob)

	if _, state := store.Lookup(first); state != Unknown {
		t.Error("the oldest session was kept beyond max-per-user")
	}
	for _, id := range []string{second, third, bobID} {
		if _, state := store.Lookup(id); state != Valid {
			t.Error("a recent session was dropped")
		}
	}
}

func TestDeleteAndPurge(t *testing.T) {
	store, fake := newTestStore(auth.SessionConfig{IdleTimeout: time.Minute})
	id, _, _ := store.Create(alice)
	if store.Delete(id) == nil || store.Delete(id) != nil {
		t.Fatal("Delete: the first call returns the session, the second nil")
	}
	if _, _, err := store.Create(alice); err != nil {
		t.Fatal(err)
	}
	fake.advance(2 * time.Minute)
	if removed := store.Purge(); removed != 1 || store.Len() != 0 {
		t.Fatalf("Purge removed %d, %d left", removed, store.Len())
	}
}

func TestLoginLimiter(t *testing.T) {
	fake := &clock{current: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	limiter := NewLoginLimiter()
	limiter.now = fake.now
	const key = "127.0.0.1\x00alice"

	for range maxLoginFailures - 1 {
		limiter.Fail(key)
	}
	if limiter.Wait(key) != 0 {
		t.Fatal("blocked before the 5th failure")
	}
	limiter.Fail(key)
	if wait := limiter.Wait(key); wait != time.Minute {
		t.Fatalf("first block = %v, want 1m", wait)
	}
	if limiter.Wait("127.0.0.1\x00bob") != 0 {
		t.Fatal("another user is blocked")
	}

	fake.advance(time.Minute)
	for range maxLoginFailures {
		limiter.Fail(key)
	}
	if wait := limiter.Wait(key); wait != 2*time.Minute {
		t.Fatalf("second block = %v, want 2m (growing wait)", wait)
	}

	limiter.Succeed(key)
	if limiter.Wait(key) != 0 {
		t.Fatal("a success did not forget the failures")
	}

	// Failures spread over more than a minute never block.
	for range 10 {
		limiter.Fail(key)
		fake.advance(20 * time.Second)
	}
	if limiter.Wait(key) != 0 {
		t.Fatal("slow failures blocked the key")
	}
	fake.advance(time.Hour)
	limiter.Purge()
	if len(limiter.failures) != 0 {
		t.Fatal("Purge kept a stale key")
	}
}

func TestSessionEndsWithTheCredentials(t *testing.T) {
	store, fake := newTestStore(auth.SessionConfig{IdleTimeout: time.Hour})
	jwtCaller := auth.Principal{Subject: "oauth2:corp:alice", Method: auth.AuthMethodOAuth2, ExpiresAt: fake.now().Add(10 * time.Minute)}
	id, created, err := store.Create(jwtCaller)
	if err != nil {
		t.Fatal(err)
	}
	if !created.ExpiresAt.Equal(jwtCaller.ExpiresAt) {
		t.Errorf("ExpiresAt = %v, want the exp of the token %v", created.ExpiresAt, jwtCaller.ExpiresAt)
	}
	fake.advance(10 * time.Minute)
	if _, state := store.Lookup(id); state != Expired {
		t.Errorf("after the exp of the token: state %v, want Expired", state)
	}

	// Credentials that outlive absolute-timeout do not lengthen the session.
	jwtCaller.ExpiresAt = fake.now().Add(48 * time.Hour)
	_, created, err = store.Create(jwtCaller)
	if err != nil {
		t.Fatal(err)
	}
	if want := fake.now().Add(auth.DefaultSessionAbsoluteTimeout); !created.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want absolute-timeout %v", created.ExpiresAt, want)
	}
}
