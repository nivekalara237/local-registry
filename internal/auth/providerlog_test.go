package auth

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// captureDebugLog makes the default logger write to the returned buffer at level, until the
// test ends.
func captureDebugLog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &output
}

// providerServer answers /ok with a token and /refused with an OAuth2 error longer than the
// excerpt.
func providerServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/ok" {
			_, _ = io.WriteString(w, `{"id_token":"secret-id-token"}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "{\"error\":\"invalid_grant\",\n\"error_description\":\"Invalid user credentials\"\x01"+strings.Repeat("x", 600)+"}")
	}))
	t.Cleanup(server.Close)
	return server
}

// post sends a form to address through the provider transport, as the token client does, and
// returns the whole answer body.
func post(t *testing.T, address string) string {
	t.Helper()
	ctx := WithProviderCall(context.Background(), "keycloak", "password_grant")
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, address+"?debug=query-secret", strings.NewReader("password=form-secret"))
	request.Header.Set("Authorization", "Basic header-secret")
	response, err := (&http.Client{Transport: ProviderTransport{}}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestProviderTransportLogsTheCalls(t *testing.T) {
	output := captureDebugLog(t, slog.LevelDebug)
	server := providerServer(t)

	if body := post(t, server.URL+"/ok"); body != `{"id_token":"secret-id-token"}` {
		t.Fatalf("body = %q", body)
	}
	refused := post(t, server.URL+"/refused")
	if !strings.HasPrefix(refused, `{"error":"invalid_grant"`) || !strings.HasSuffix(refused, strings.Repeat("x", 600)+"}") {
		t.Fatalf("the caller must read the whole error answer: %q", refused)
	}

	logs := output.String()
	for _, want := range []string{
		"issuer=keycloak", "operation=password_grant", "method=POST", "url=" + server.URL + "/ok ", "status=200",
		"content_type=application/json", "status=400",
		`\"error_description\":\"Invalid user credentials\"`, // the error answer, on one line, control characters dropped
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("the debug log lacks %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{"secret-id-token", "form-secret", "header-secret", "query-secret", "\x01"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the debug log holds %q:\n%s", secret, logs)
		}
	}
	if strings.Count(logs, "x") > errorBodyExcerpt || !strings.Contains(logs, "…") {
		t.Errorf("the error answer is not cut at %d bytes:\n%s", errorBodyExcerpt, logs)
	}
}

func TestProviderTransportQuietWithoutDebug(t *testing.T) {
	output := captureDebugLog(t, slog.LevelInfo)
	server := providerServer(t)
	post(t, server.URL+"/refused")
	if output.Len() != 0 {
		t.Errorf("logs without --debug:\n%s", output)
	}
}

func TestProviderTransportUnreachable(t *testing.T) {
	output := captureDebugLog(t, slog.LevelDebug)
	server := providerServer(t)
	address := server.URL
	server.Close()
	request, _ := http.NewRequestWithContext(WithProviderCall(context.Background(), "dex", "discovery"), http.MethodGet, address, nil)
	if _, err := (&http.Client{Transport: ProviderTransport{}}).Do(request); err == nil {
		t.Fatal("a closed server answered")
	}
	if logs := output.String(); !strings.Contains(logs, "identity provider call failed") || !strings.Contains(logs, "operation=discovery") {
		t.Errorf("logs = %s", logs)
	}
}
