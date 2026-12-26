package auth

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// errorBodyExcerpt bounds the part of an error answer of a provider written at the debug level.
const errorBodyExcerpt = 512

// providerCallKey keeps in a request context which issuer and which operation a call to an
// identity provider is for, so that ProviderTransport can name them.
type providerCallKey struct{}

type providerCall struct {
	issuer, operation string
}

// WithProviderCall returns ctx naming the issuer (its name in auth.oauth2.issuers) and the
// operation (discovery, jwks, code_exchange, password_grant) of the calls made with it.
func WithProviderCall(ctx context.Context, issuer, operation string) context.Context {
	return context.WithValue(ctx, providerCallKey{}, providerCall{issuer: issuer, operation: operation})
}

// ProviderTransport is the transport of the HTTP clients that call identity providers. Under
// --debug, it writes one line per call: issuer, operation, method, address without query,
// status, duration, size and media type, and for an error status (400 and above) the start of
// the answer, which the provider wrote (error, error_description). It never writes a request
// header nor a request body: they hold the client secret, the code, the password. Nor the body
// of a successful answer: it holds the tokens.
type ProviderTransport struct {
	// Base sends the requests; nil means http.DefaultTransport.
	Base http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t ProviderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	ctx := request.Context()
	if !slog.Default().Enabled(ctx, slog.LevelDebug) {
		return base.RoundTrip(request)
	}
	start := time.Now()
	response, err := base.RoundTrip(request)
	call, _ := ctx.Value(providerCallKey{}).(providerCall)
	attributes := []any{
		"issuer", call.issuer, "operation", call.operation,
		"method", request.Method, "url", addressWithoutQuery(request), "duration", time.Since(start).Round(time.Millisecond),
	}
	if err != nil {
		slog.DebugContext(ctx, "auth: identity provider call failed", append(attributes, "error", err)...)
		return nil, err
	}
	attributes = append(attributes, "status", response.StatusCode,
		"content_type", response.Header.Get("Content-Type"), "size", response.ContentLength)
	if response.StatusCode >= http.StatusBadRequest {
		excerpt := readExcerpt(response)
		attributes = append(attributes, "body", excerpt)
	}
	slog.DebugContext(ctx, "auth: identity provider call", attributes...)
	return response, nil
}

// addressWithoutQuery is the address of request without user info, query or fragment.
func addressWithoutQuery(request *http.Request) string {
	address := *request.URL
	address.User, address.RawQuery, address.Fragment = nil, "", ""
	return address.String()
}

// readExcerpt reads the first errorBodyExcerpt bytes of the answer, and puts them back in
// front of the rest of the body, so that the caller reads the whole answer as sent. The
// excerpt keeps printable characters only, on one line.
func readExcerpt(response *http.Response) string {
	start := make([]byte, errorBodyExcerpt)
	read, _ := io.ReadFull(response.Body, start)
	start = start[:read]
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(start), response.Body), response.Body}

	excerpt := strings.Map(func(char rune) rune {
		switch {
		case char == '\n' || char == '\r' || char == '\t':
			return ' '
		case !unicode.IsPrint(char):
			return -1
		}
		return char
	}, string(bytes.ToValidUTF8(start, nil)))
	if read == errorBodyExcerpt {
		excerpt += "…"
	}
	return strings.TrimSpace(excerpt)
}
