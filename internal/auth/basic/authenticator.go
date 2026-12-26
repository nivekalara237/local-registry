// Package basic authenticates users sent as "Authorization: Basic base64(user:password)".
// The configuration stores each password encoded in standard base64, not hashed.
package basic

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"go.yaml.in/yaml/v3"
)

// BasicAuthenticator checks a username and password against the configured users.
type BasicAuthenticator struct {
	usersByName map[string]auth.BasicUser
}

// NewBasicAuth loads the users of cfg.Users and cfg.File and checks them: a username is
// required, unique and without ':', a password is required and must be valid base64.
// The errors name the user or the file, never a password.
func NewBasicAuth(cfg auth.BasicConfig) (*BasicAuthenticator, error) {
	users := slices.Clone(cfg.Users)
	if cfg.File != "" {
		fileUsers, err := readUsersFile(cfg.File)
		if err != nil {
			return nil, err
		}
		users = append(users, fileUsers...)
	}
	if len(users) == 0 {
		return nil, errors.New("basic: no user configured (auth.basic.users or auth.basic.file)")
	}

	usersByName := make(map[string]auth.BasicUser, len(users))
	for index, user := range users {
		if err := checkUser(user); err != nil {
			return nil, fmt.Errorf("basic: user #%d: %w", index+1, err)
		}
		if _, duplicate := usersByName[user.Username]; duplicate {
			return nil, fmt.Errorf("basic: user %q is defined twice", user.Username)
		}
		usersByName[user.Username] = user
	}
	return &BasicAuthenticator{usersByName: usersByName}, nil
}

// Scheme implements auth.Authenticator.
func (a *BasicAuthenticator) Scheme() string { return "Basic" }

// Challenge implements auth.Authenticator.
func (a *BasicAuthenticator) Challenge() string {
	return `Basic realm="Local Registry", charset="UTF-8"`
}

// Authenticate encodes the received password in base64 and compares it, in constant time, to
// the stored value of the user.
func (a *BasicAuthenticator) Authenticate(_ context.Context, request *http.Request) (*auth.Principal, error) {
	if request.Header.Get("Authorization") == "" {
		return nil, auth.ErrMissingCredentials
	}
	username, password, ok := request.BasicAuth()
	if !ok {
		return nil, auth.ErrInvalidCredentials
	}
	user, found := a.usersByName[username]
	received := base64.StdEncoding.EncodeToString([]byte(password))
	// An unknown user is still compared, against an empty value, to keep a similar timing.
	matches := subtle.ConstantTimeCompare([]byte(received), []byte(user.Password)) == 1
	if !found || !matches {
		return nil, auth.ErrInvalidCredentials
	}
	return &auth.Principal{
		Subject:     "basic:" + user.Username,
		Name:        user.Username,
		Method:      auth.AuthMethodBasic,
		Permissions: user.GrantedPermissions(),
	}, nil
}

// checkUser validates one configured user.
func checkUser(user auth.BasicUser) error {
	switch {
	case user.Username == "":
		return errors.New("username is empty")
	case strings.Contains(user.Username, ":"):
		return fmt.Errorf("username %q contains ':', which Basic authentication cannot carry", user.Username)
	case user.Password == "":
		return fmt.Errorf("user %q has no password", user.Username)
	}
	if _, err := base64.StdEncoding.DecodeString(user.Password); err != nil {
		return fmt.Errorf("the password of user %q is not standard base64 (printf '%%s' 'the-password' | base64)", user.Username)
	}
	if len(user.Scopes) > 0 && len(user.Permissions) > 0 {
		return fmt.Errorf("user %q: set scopes or permissions, not both", user.Username)
	}
	if err := auth.CheckPermissions(slices.Concat(user.Scopes, user.Permissions)); err != nil {
		return fmt.Errorf("user %q: %v", user.Username, err)
	}
	return nil
}

// readUsersFile reads a users file, its format chosen by its extension: .csv, .json, .yaml or .yml.
func readUsersFile(path string) ([]auth.BasicUser, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("basic: users file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("basic: users file %s is not a regular file", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("basic: users file: %w", err)
	}

	var users []auth.BasicUser
	switch extension := strings.ToLower(filepath.Ext(path)); extension {
	case ".csv":
		users, err = parseCSV(bytes.NewReader(content))
	case ".json":
		err = json.Unmarshal(content, &users)
	case ".yaml", ".yml":
		err = yaml.Unmarshal(content, &users)
	default:
		return nil, fmt.Errorf("basic: users file %s: unknown extension %q (use .csv, .json, .yaml or .yml)", path, extension)
	}
	if err != nil {
		return nil, fmt.Errorf("basic: users file %s: %w", path, err)
	}
	return users, nil
}

// parseCSV reads "username,password,scopes" lines. A first line equal to that header is
// skipped; scopes are optional and comma-separated, so quote them: alice,cGFzcw==,"read,publish".
func parseCSV(reader io.Reader) ([]auth.BasicUser, error) {
	csvReader := csv.NewReader(reader)
	csvReader.FieldsPerRecord = -1
	csvReader.TrimLeadingSpace = true
	records, err := csvReader.ReadAll()
	if err != nil {
		return nil, err
	}

	var users []auth.BasicUser
	for index, record := range records {
		if index == 0 && strings.EqualFold(strings.TrimSpace(record[0]), "username") {
			continue
		}
		if len(record) < 2 || len(record) > 3 {
			return nil, fmt.Errorf("line %d: want username,password[,scopes], got %d fields", index+1, len(record))
		}
		user := auth.BasicUser{Username: strings.TrimSpace(record[0]), Password: strings.TrimSpace(record[1])}
		if len(record) == 3 {
			user.Scopes = auth.ParseScopes(record[2])
		}
		users = append(users, user)
	}
	return users, nil
}
