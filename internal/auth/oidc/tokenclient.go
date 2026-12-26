package oidc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

const (
	// tokenTimeout bounds one request to the token endpoint of an issuer.
	tokenTimeout = 10 * time.Second
	// maxTokenAnswerSize bounds the answer of a token endpoint: tokens with many groups stay
	// far below.
	maxTokenAnswerSize = 1 << 20
)

// tokenAnswer is the part of a token endpoint answer the server reads (RFC 6749 §5.1, §5.2).
// The access token and the refresh token are ignored: the server keeps none of them.
type tokenAnswer struct {
	IDToken string `json:"id_token"`
	// Error is the error code of a refusal, such as invalid_grant; its description is never
	// read: it may repeat what the person typed.
	Error string `json:"error"`
}

// tokenClient calls the token endpoints of the issuers, authenticated with the client id and
// secret of the login (client_secret_basic).
type tokenClient struct {
	client *http.Client
}

func newTokenClient() *tokenClient {
	return &tokenClient{client: &http.Client{
		Timeout:   tokenTimeout,
		Transport: auth.ProviderTransport{},
		// A token endpoint answers, it does not redirect: following a redirect would send the
		// code or the password elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// credentials are what a token endpoint needs to know the client.
type credentials struct {
	clientID, clientSecret string
}

// exchangeCode trades the code of a redirect login for an ID token (RFC 6749 §4.1.3), with the
// PKCE verifier (RFC 7636 §4.5).
func (c *tokenClient) exchangeCode(ctx context.Context, endpoint string, client credentials, code, redirectURL, verifier string) (string, error) {
	return c.idToken(ctx, endpoint, client, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURL},
		"code_verifier": {verifier},
	})
}

// passwordGrant checks a user name and a password at the issuer and returns an ID token
// (RFC 6749 §4.3): the self-login. scopes must hold openid, or no ID token comes back.
func (c *tokenClient) passwordGrant(ctx context.Context, endpoint string, client credentials, username, password string, scopes []string) (string, error) {
	return c.idToken(ctx, endpoint, client, url.Values{
		"grant_type": {"password"},
		"username":   {username},
		"password":   {password},
		"scope":      {strings.Join(scopes, " ")},
	})
}

// idToken posts form to the token endpoint and returns the id_token of the answer. A refusal
// of the issuer (an error code) is a Failure naming the code; an issuer out of reach, or an
// answer that is not one, wraps ErrUnavailable.
func (c *tokenClient) idToken(ctx context.Context, endpoint string, client credentials, form url.Values) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", basicCredentials(client))
	response, err := c.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: token endpoint: %v", ErrUnavailable, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxTokenAnswerSize+1))
	if err != nil {
		return "", fmt.Errorf("%w: token endpoint: %v", ErrUnavailable, err)
	}
	if len(data) > maxTokenAnswerSize {
		return "", fmt.Errorf("%w: token endpoint: answer larger than %d bytes", ErrUnavailable, maxTokenAnswerSize)
	}
	var answer tokenAnswer
	decodeErr := json.Unmarshal(data, &answer)
	switch {
	case response.StatusCode == http.StatusOK && decodeErr == nil && answer.IDToken != "":
		return answer.IDToken, nil
	case response.StatusCode == http.StatusOK && decodeErr == nil:
		return "", refuse("no id_token in the answer (is openid among the scopes?)")
	case response.StatusCode >= 400 && response.StatusCode < 500 && decodeErr == nil && answer.Error != "":
		return "", refuse("issuer refused: " + errorCode(answer.Error))
	default:
		return "", fmt.Errorf("%w: token endpoint: status %d", ErrUnavailable, response.StatusCode)
	}
}

// basicCredentials is the Authorization header of client_secret_basic: the client id and the
// secret are form-encoded before base64 (RFC 6749 §2.3.1), so a ':' in them stays unambiguous.
func basicCredentials(client credentials) string {
	pair := url.QueryEscape(client.clientID) + ":" + url.QueryEscape(client.clientSecret)
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(pair))
}

// errorCode keeps an OAuth2 error code for the audit log: its characters are restricted
// (RFC 6749 §5.2), anything else is dropped, and it is cut at 40 characters.
func errorCode(code string) string {
	var kept strings.Builder
	for _, char := range code {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '_' || char == '-' || char == '.' {
			kept.WriteRune(char)
		}
		if kept.Len() >= 40 {
			break
		}
	}
	if kept.Len() == 0 {
		return "unknown"
	}
	return kept.String()
}

// ErrUnavailable marks an issuer that could not be asked: out of reach, an error status, or
// an answer that is not one. The person is not at fault: the login answers 502, not 401.
var ErrUnavailable = errors.New("identity provider unavailable")
