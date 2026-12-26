package endpoints

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nivekalara237/local-registry/internal/core"
)

// ReleaseSearchPath is the route of the versions published by one caller.
const ReleaseSearchPath = "/releases/search"

// releaseSearchParams are the parameters GET /releases/search accepts; any other is a 400.
var releaseSearchParams = []string{"publishedBy", "sort", "limit", "cursor"}

// ReleaseQuery is the answer of GET /releases/search: one page of versions.
type ReleaseQuery struct {
	APIVersion string `json:"apiVersion"`
	// Cursor is the token of the next page, null on the last one.
	Cursor *string            `json:"next"`
	Total  int64              `json:"total"`
	Limit  int                `json:"limit"`
	Items  []ReleaseQueryItem `json:"items"`
}

// ReleaseQueryItem is one published version of a ReleaseQuery.
type ReleaseQueryItem struct {
	Product     string `json:"product"`
	DisplayName string `json:"displayName"`
	Version     string `json:"version"`
	PublishedAt string `json:"publishedAt"`
	PublishedBy string `json:"publishedBy"`
	Prerelease  bool   `json:"prerelease"`
	// Deprecated is false, true or a message, as in index.json.
	Deprecated any `json:"deprecated"`
}

// searchReleases answers GET /releases/search: the versions whose publishedBy is exactly the
// publishedBy parameter, read from the index.json of every product (cached, no release.json
// read). Deleted versions, and the versions of an index.json written before publishedBy was
// copied into it, are left out. Sorted by publishedAt (newest first by default), then by
// product and version, and paginated with a cursor as GET /products/search.
func searchReleases(r *http.Request, l core.Layout) (*ReleaseQuery, error) {
	query := r.URL.Query()
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if !slices.Contains(releaseSearchParams, name) {
			return nil, core.Errorf(http.StatusBadRequest, "unknown parameter %q: use %s", name, strings.Join(releaseSearchParams, ", "))
		}
	}
	publishedBy, sort, limit, err := releaseSearchValues(query)
	if err != nil {
		return nil, err
	}
	fingerprint := queryFingerprint(query)
	var after *searchCursor
	if token := query.Get("cursor"); token != "" {
		if after, err = decodeCursor(token, fingerprint); err != nil {
			return nil, err
		}
	}

	names, err := productNames(r.Context(), l)
	if err != nil {
		return nil, err
	}
	items := []ReleaseQueryItem{}
	for _, name := range names {
		index, err := ReadIndex(r.Context(), l, name)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, v := range index.Versions {
			if v.PublishedBy != publishedBy || v.DeletedAt != nil {
				continue
			}
			items = append(items, ReleaseQueryItem{
				Product: index.Product, DisplayName: index.DisplayName, Version: v.Version,
				PublishedAt: v.PublishedAt, PublishedBy: v.PublishedBy, Prerelease: v.Prerelease, Deprecated: v.Deprecated,
			})
		}
	}

	out := &ReleaseQuery{APIVersion: APIVersion, Total: int64(len(items)), Limit: limit}
	out.Items, out.Cursor = paginateReleases(items, strings.HasPrefix(sort, "-"), limit, after, fingerprint)
	return out, nil
}

// releaseSearchValues checks the parameters of GET /releases/search and reports all the
// invalid ones in a single 400. sort defaults to -publishedAt, limit to defaultLimit.
func releaseSearchValues(query url.Values) (publishedBy, sort string, limit int, err error) {
	var problems []string
	publishedBy = query.Get("publishedBy")
	if publishedBy == "" {
		problems = append(problems, "publishedBy is required: the exact publishedBy of the versions, such as basic:alice")
	}
	sort = query.Get("sort")
	if sort == "" {
		sort = "-publishedAt"
	}
	if strings.TrimPrefix(sort, "-") != "publishedAt" {
		problems = append(problems, "sort must be publishedAt or -publishedAt")
	}
	limit = defaultLimit
	if text := query.Get("limit"); text != "" {
		if limit, err = strconv.Atoi(text); err != nil || limit < 1 || limit > maxLimit {
			problems = append(problems, fmt.Sprintf("limit must be between 1 and %d", maxLimit))
		}
	}
	if len(problems) > 0 {
		return "", "", 0, core.Errorf(http.StatusBadRequest, "%s", strings.Join(problems, "; "))
	}
	return publishedBy, sort, limit, nil
}

// paginateReleases sorts items by publishedAt (descending when desc), then by product and
// version, a total order, and returns the limit items that follow the cursor, with the cursor
// of the next page (nil on the last page). As in paginate, the cursor holds the last item
// sent, not a position.
func paginateReleases(items []ReleaseQueryItem, desc bool, limit int, after *searchCursor, fingerprint string) ([]ReleaseQueryItem, *string) {
	compare := func(aPublishedAt, aProduct, aVersion, bPublishedAt, bProduct, bVersion string) int {
		c := strings.Compare(aPublishedAt, bPublishedAt)
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		if c = strings.Compare(aProduct, bProduct); c != 0 {
			return c
		}
		return strings.Compare(aVersion, bVersion)
	}
	slices.SortFunc(items, func(a, b ReleaseQueryItem) int {
		return compare(a.PublishedAt, a.Product, a.Version, b.PublishedAt, b.Product, b.Version)
	})

	start := 0
	if after != nil {
		i, found := slices.BinarySearchFunc(items, *after, func(it ReleaseQueryItem, c searchCursor) int {
			return compare(it.PublishedAt, it.Product, it.Version, c.Key, c.Product, c.Version)
		})
		if found {
			i++
		}
		start = i
	}

	end := min(start+limit, len(items))
	if end == len(items) {
		return items[start:end], nil
	}
	last := items[end-1]
	next := encodeCursor(searchCursor{Key: last.PublishedAt, Product: last.Product, Version: last.Version, Query: fingerprint})
	return items[start:end], &next
}

// setNextLink sets the Link header of the next page, when there is one.
func setNextLink(w http.ResponseWriter, r *http.Request, cursor *string) {
	if cursor == nil {
		return
	}
	query := r.URL.Query()
	query.Set("cursor", *cursor)
	w.Header().Set("Link", fmt.Sprintf("<%s?%s>; rel=\"next\"", r.URL.Path, query.Encode()))
}
