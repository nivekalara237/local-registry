package endpoints_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// publishedVersion is one version written by writePublishedProduct. An empty publishedBy
// leaves the key out, as a release.json written before it existed.
type publishedVersion struct {
	version, publishedAt, publishedBy, deletedAt string
}

// writePublishedProduct writes the versions of product with their release.json, then index.json.
func writePublishedProduct(t *testing.T, l core.Layout, product string, versions ...publishedVersion) {
	t.Helper()
	for _, v := range versions {
		dir := filepath.Join(l.BinariesDir(), product, v.version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		fields := map[string]any{
			"apiVersion": "local-registry/v1", "product": product, "displayName": "The " + product,
			"version": v.version, "publishedAt": v.publishedAt, "prerelease": strings.Contains(v.version, "-"), "deprecated": false,
		}
		if v.publishedBy != "" {
			fields["publishedBy"] = v.publishedBy
		}
		if v.deletedAt != "" {
			fields["deletedAt"] = v.deletedAt
		}
		doc, _ := json.Marshal(fields)
		testutil.WriteFile(t, filepath.Join(dir, "release.json"), string(doc))
	}
	writeIndexFile(t, l, product)
}

// newReleaseSearchRegistry serves the product routes on a registry where basic:alice
// published 4 versions (one of them deleted), oauth2:corp:bob 1, and one version has no
// publishedBy.
func newReleaseSearchRegistry(t *testing.T) *core.Registry {
	t.Helper()
	_, reg := testutil.NewRegistry(t)
	endpoints.AddProductRoutes(reg)
	writePublishedProduct(t, reg.Layout, "alpha",
		publishedVersion{"v1.0.0", "2026-10-10T10:00:00Z", "basic:alice", ""},
		publishedVersion{"v1.1.0", "2026-10-12T10:00:00Z", "basic:alice", ""},
		publishedVersion{"v1.2.0", "2026-10-14T10:00:00Z", "basic:alice", "2026-10-15T10:00:00Z"},
		publishedVersion{"v0.9.0", "2026-10-01T10:00:00Z", "", ""})
	writePublishedProduct(t, reg.Layout, "bravo",
		publishedVersion{"v2.0.0-rc.1", "2026-10-11T10:00:00Z", "basic:alice", ""},
		publishedVersion{"v2.0.0", "2026-10-13T10:00:00Z", "oauth2:corp:bob", ""})
	return reg
}

// releaseSearchResponse is the answer of GET /releases/search.
type releaseSearchResponse struct {
	code   int
	page   endpoints.ReleaseQuery
	header http.Header
	body   string
}

// releaseSearchGet sends GET target, and decodes the page on a 200.
func releaseSearchGet(t *testing.T, reg *core.Registry, target string) releaseSearchResponse {
	t.Helper()
	rec, _ := testutil.Do(t, reg.Mux, testutil.Call{Method: "GET", Target: target})
	response := releaseSearchResponse{code: rec.Code, header: rec.Header(), body: rec.Body.String()}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &response.page); err != nil {
			t.Fatalf("GET %s: %v: %s", target, err, rec.Body)
		}
	}
	return response
}

// releaseNames lists the items of a page as product@version, comma-separated.
func releaseNames(page endpoints.ReleaseQuery) string {
	names := make([]string, 0, len(page.Items))
	for _, it := range page.Items {
		names = append(names, it.Product+"@"+it.Version)
	}
	return strings.Join(names, ",")
}

func TestSearchReleasesByPublisher(t *testing.T) {
	reg := newReleaseSearchRegistry(t)
	cases := []struct{ query, want string }{
		// Newest first by default; the deleted v1.2.0 and the v0.9.0 without publishedBy are left out.
		{"publishedBy=basic:alice", "alpha@v1.1.0,bravo@v2.0.0-rc.1,alpha@v1.0.0"},
		{"publishedBy=basic:alice&sort=publishedAt", "alpha@v1.0.0,bravo@v2.0.0-rc.1,alpha@v1.1.0"},
		{"publishedBy=oauth2:corp:bob", "bravo@v2.0.0"},
		{"publishedBy=basic:nobody", ""},
		{"publishedBy=basic", ""}, // the exact value, not a prefix
	}
	for _, tc := range cases {
		response := releaseSearchGet(t, reg, "/releases/search?"+tc.query)
		if response.code != http.StatusOK || releaseNames(response.page) != tc.want || response.page.Items == nil {
			t.Errorf("%s: %d %q, want %q (%s)", tc.query, response.code, releaseNames(response.page), tc.want, response.body)
		}
	}

	response := releaseSearchGet(t, reg, "/releases/search?publishedBy=basic:alice&limit=1")
	page, body := response.page, response.body
	first := page.Items[0]
	if page.APIVersion != "local-registry/v1" || page.Total != 3 || page.Limit != 1 || first.DisplayName != "The alpha" ||
		first.PublishedAt != "2026-10-12T10:00:00Z" || first.PublishedBy != "basic:alice" || first.Prerelease || first.Deprecated != false {
		t.Errorf("page = %s", body)
	}
	page = releaseSearchGet(t, reg, "/releases/search?publishedBy=basic:alice").page
	if !page.Items[1].Prerelease || page.Limit != 25 || page.Cursor != nil {
		t.Errorf("rc item = %+v, limit %d, next %v", page.Items[1], page.Limit, page.Cursor)
	}
}

func TestSearchReleasesPagination(t *testing.T) {
	reg := newReleaseSearchRegistry(t)
	for _, sort := range []string{"publishedAt", "-publishedAt"} {
		whole := releaseSearchGet(t, reg, "/releases/search?publishedBy=basic:alice&sort="+sort).page
		var walked []string
		target := "/releases/search?publishedBy=" + url.QueryEscape("basic:alice") + "&sort=" + url.QueryEscape(sort) + "&limit=2"
		for pages := 0; target != ""; pages++ {
			if pages == 5 {
				t.Fatalf("%s: the pages do not end", sort)
			}
			response := releaseSearchGet(t, reg, target)
			code, page, header, body := response.code, response.page, response.header, response.body
			if code != http.StatusOK || page.Total != 3 {
				t.Fatalf("%s: GET %s: %d %s", sort, target, code, body)
			}
			walked = append(walked, releaseNames(page))
			target = ""
			if link := header.Get("Link"); link != "" {
				next, ok := strings.CutSuffix(strings.TrimPrefix(link, "<"), `>; rel="next"`)
				if !ok || !strings.HasPrefix(next, "/releases/search?") || page.Cursor == nil {
					t.Fatalf("%s: Link = %q, next = %v", sort, link, page.Cursor)
				}
				target = next
			} else if page.Cursor != nil {
				t.Fatalf("%s: next without a Link header", sort)
			}
		}
		if got := strings.Join(walked, ","); got != releaseNames(whole) || len(walked) != 2 {
			t.Errorf("%s: pages %q, want %q in 2 pages", sort, walked, releaseNames(whole))
		}
	}
}

func TestSearchReleasesRefusals(t *testing.T) {
	reg := newReleaseSearchRegistry(t)
	page := releaseSearchGet(t, reg, "/releases/search?publishedBy=basic:alice&limit=1").page
	otherQuery := "/releases/search?publishedBy=oauth2:corp:bob&cursor=" + url.QueryEscape(*page.Cursor)
	cases := []struct{ target, message string }{
		{"/releases/search", "publishedBy is required"},
		{"/releases/search?publishedBy=", "publishedBy is required"},
		{"/releases/search?publishedBy=basic:alice&product=alpha", `unknown parameter \"product\": use publishedBy, sort, limit, cursor`},
		{"/releases/search?publishedBy=basic:alice&sort=version", "sort must be publishedAt or -publishedAt"},
		{"/releases/search?publishedBy=basic:alice&limit=0", "limit must be between 1 and 100"},
		{"/releases/search?publishedBy=basic:alice&limit=101", "limit must be between 1 and 100"},
		{"/releases/search?sort=x&limit=x", "such as basic:alice; sort must be publishedAt or -publishedAt; limit must be"},
		{"/releases/search?publishedBy=basic:alice&cursor=%25%25", "invalid cursor"},
		{otherQuery, "cursor does not match the query"},
	}
	for _, tc := range cases {
		response := releaseSearchGet(t, reg, tc.target)
		if response.code != http.StatusBadRequest || !strings.Contains(response.body, tc.message) {
			t.Errorf("GET %s: %d %s, want 400 with %q", tc.target, response.code, response.body, tc.message)
		}
	}
}

// TestSearchReleasesNextToLegacyRoute checks that GET /releases/search and the deprecated
// POST /releases/{version} live on the same server: the methods differ.
func TestSearchReleasesNextToLegacyRoute(t *testing.T) {
	reg := newReleaseSearchRegistry(t)
	endpoints.AddReleaseRoutes(reg, "")
	if response := releaseSearchGet(t, reg, "/releases/search?publishedBy=oauth2:corp:bob"); response.code != http.StatusOK || releaseNames(response.page) != "bravo@v2.0.0" {
		t.Errorf("GET: %d %s", response.code, response.body)
	}
	rec, _ := testutil.Do(t, reg.Mux, testutil.Call{Method: "POST", Target: "/releases/search"})
	if rec.Header().Get("Deprecation") != "true" {
		t.Errorf("POST /releases/search did not reach the deprecated route: %d %v", rec.Code, rec.Header())
	}
	// The unknown version is a plain 404: the storage path stays in the server log.
	if body := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusNotFound || body != `{"error":"not found"}` {
		t.Errorf("POST /releases/search: %d %s, want 404 without the storage path", rec.Code, body)
	}
}
