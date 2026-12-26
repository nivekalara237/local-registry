package basic

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// encoded is the stored form of a password: standard base64 with padding.
func encoded(password string) string { return base64.StdEncoding.EncodeToString([]byte(password)) }

func basicRequest(username, password string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.SetBasicAuth(username, password)
	return req
}

func newAuthenticator(t *testing.T, cfg auth.BasicConfig) *BasicAuthenticator {
	t.Helper()
	authenticator, err := NewBasicAuth(cfg)
	if err != nil {
		t.Fatalf("NewBasicAuth: %v", err)
	}
	return authenticator
}

func TestAuthenticate(t *testing.T) {
	authenticator := newAuthenticator(t, auth.BasicConfig{Users: []auth.BasicUser{
		{Username: "alice", Password: encoded("s3cret:with colon"), Scopes: auth.Scopes{"read", "publish"}},
		{Username: "bob", Password: encoded("other")},
	}})

	principal, err := authenticator.Authenticate(context.Background(), basicRequest("alice", "s3cret:with colon"))
	if err != nil {
		t.Fatalf("right credentials: %v", err)
	}
	if principal.Subject != "basic:alice" || principal.Name != "alice" || principal.Method != auth.AuthMethodBasic ||
		!slices.Equal(principal.Permissions, []string{"read", "publish"}) {
		t.Errorf("principal = %+v", principal)
	}
	// Without scopes, a user may only read.
	if principal, err := authenticator.Authenticate(context.Background(), basicRequest("bob", "other")); err != nil ||
		!slices.Equal(principal.Permissions, auth.DefaultPermissions) {
		t.Errorf("bob = %+v, %v", principal, err)
	}

	refused := map[string]*http.Request{
		"wrong password":            basicRequest("alice", "wrong"),
		"password of another user":  basicRequest("alice", "other"),
		"unknown user":              basicRequest("mallory", "s3cret:with colon"),
		"stored value as password":  basicRequest("alice", encoded("s3cret:with colon")),
		"empty password":            basicRequest("alice", ""),
		"malformed basic":           headerRequest("Basic !!!"),
		"bearer sent to basic only": headerRequest("Bearer abc"),
	}
	for name, req := range refused {
		if _, err := authenticator.Authenticate(context.Background(), req); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%s: err = %v, want ErrInvalidCredentials", name, err)
		}
	}
	if _, err := authenticator.Authenticate(context.Background(), headerRequest("")); !errors.Is(err, auth.ErrMissingCredentials) {
		t.Errorf("no header: err = %v, want ErrMissingCredentials", err)
	}
}

func TestUserPermissions(t *testing.T) {
	// permissions is another name for scopes.
	authenticator := newAuthenticator(t, auth.BasicConfig{Users: []auth.BasicUser{
		{Username: "ci", Password: encoded("pw"), Permissions: auth.Scopes{"publish"}},
	}})
	if principal, err := authenticator.Authenticate(context.Background(), basicRequest("ci", "pw")); err != nil ||
		!slices.Equal(principal.Permissions, []string{"publish"}) {
		t.Errorf("permissions: %+v, %v", principal, err)
	}

	for name, user := range map[string]auth.BasicUser{
		"typo":                   {Username: "alice", Password: encoded("pw"), Scopes: auth.Scopes{"read", "pubish"}},
		"scopes and permissions": {Username: "alice", Password: encoded("pw"), Scopes: auth.Scopes{"read"}, Permissions: auth.Scopes{"publish"}},
	} {
		if _, err := NewBasicAuth(auth.BasicConfig{Users: []auth.BasicUser{user}}); err == nil || !strings.Contains(err.Error(), "alice") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func headerRequest(authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func TestUsersFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"users.csv":  "username,password,scopes\nalice," + encoded("pw-a") + ",\"read,publish\"\nbob," + encoded("pw-b") + "\n",
		"users.json": `[{"username":"alice","password":"` + encoded("pw-a") + `","scopes":["read","publish"]},{"username":"bob","password":"` + encoded("pw-b") + `"}]`,
		"users.yml":  "- username: alice\n  password: " + encoded("pw-a") + "\n  scopes: read, publish\n- username: bob\n  password: " + encoded("pw-b") + "\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		authenticator := newAuthenticator(t, auth.BasicConfig{File: path})
		principal, err := authenticator.Authenticate(context.Background(), basicRequest("alice", "pw-a"))
		if err != nil || !slices.Equal(principal.Permissions, []string{"read", "publish"}) {
			t.Errorf("%s alice: %+v, %v", name, principal, err)
		}
		if _, err := authenticator.Authenticate(context.Background(), basicRequest("bob", "pw-b")); err != nil {
			t.Errorf("%s bob: %v", name, err)
		}
	}
}

func TestInlineAndFileUsersAreMerged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.csv")
	if err := os.WriteFile(path, []byte("bob,"+encoded("pw-b")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	authenticator := newAuthenticator(t, auth.BasicConfig{
		File:  path,
		Users: []auth.BasicUser{{Username: "alice", Password: encoded("pw-a")}},
	})
	for user, password := range map[string]string{"alice": "pw-a", "bob": "pw-b"} {
		if _, err := authenticator.Authenticate(context.Background(), basicRequest(user, password)); err != nil {
			t.Errorf("%s: %v", user, err)
		}
	}
}

func TestConfigurationErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const secret = "not base64 secret!"
	cases := map[string]struct {
		cfg     auth.BasicConfig
		wantErr string
	}{
		"no user":           {auth.BasicConfig{}, "no user configured"},
		"empty username":    {users(auth.BasicUser{Password: encoded("x")}), "username is empty"},
		"colon in username": {users(auth.BasicUser{Username: "a:b", Password: encoded("x")}), "contains ':'"},
		"no password":       {users(auth.BasicUser{Username: "alice"}), "has no password"},
		"not base64":        {users(auth.BasicUser{Username: "alice", Password: secret}), "not standard base64"},
		"unpadded base64":   {users(auth.BasicUser{Username: "alice", Password: "cHc"}), "not standard base64"},
		"duplicate":         {users(auth.BasicUser{Username: "alice", Password: encoded("x")}, auth.BasicUser{Username: "alice", Password: encoded("y")}), "defined twice"},
		"missing file":      {auth.BasicConfig{File: filepath.Join(dir, "absent.csv")}, "users file"},
		"directory":         {auth.BasicConfig{File: dir}, "not a regular file"},
		"unknown extension": {auth.BasicConfig{File: write("users.txt", "x")}, "unknown extension"},
		"bad json":          {auth.BasicConfig{File: write("users.json", "{")}, "users.json"},
		"bad csv":           {auth.BasicConfig{File: write("users.csv", "a,b,c,d\n")}, "got 4 fields"},
	}
	for name, tc := range cases {
		_, err := NewBasicAuth(tc.cfg)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.wantErr)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error reveals the password: %v", name, err)
		}
	}
}

func users(list ...auth.BasicUser) auth.BasicConfig { return auth.BasicConfig{Users: list} }
