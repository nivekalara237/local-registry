//go:build webapp

package webapp_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/nivekalara237/local-registry/internal/webapp"
)

// TestBundled serves the interface embedded by -tags webapp, when the CI extracted one into
// build/: the page, and the first asset it links to.
func TestBundled(t *testing.T) {
	files, ok := webapp.Bundled()
	if !ok {
		t.Skip("build/ holds no interface: run scripts/fetch-webapp.sh first")
	}
	h, err := webapp.Handler(files, webapp.Config{APIURL: "http://localhost:8077"})
	if err != nil {
		t.Fatal(err)
	}
	page := get(h, "GET", "/")
	if page.Code != http.StatusOK {
		t.Fatalf("GET / = %d", page.Code)
	}
	asset := regexp.MustCompile(`/assets/[^"' >]+`).FindString(page.Body.String())
	if asset == "" {
		t.Fatalf("index.html links no asset:\n%s", page.Body.String())
	}
	if rec := get(h, "GET", asset); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("GET %s = %d (%q)", asset, rec.Code, rec.Header().Get("Cache-Control"))
	}
}
