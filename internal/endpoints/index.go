package endpoints

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/schema"
)

// ProductIndex is index.json: the product card and the versions published with a release.json.
type ProductIndex struct {
	APIVersion  string            `json:"apiVersion"`
	Product     string            `json:"product"`
	DisplayName string            `json:"displayName"`
	Description string            `json:"description"`
	License     string            `json:"license"`
	Owners      []Owner           `json:"owners"`
	Links       []Link            `json:"links"`
	Keywords    []string          `json:"keywords"`
	Labels      map[string]string `json:"labels"`
	Install     string            `json:"install"`
	// Latest is the version publish?latest=true designated last, null if none.
	Latest    *string        `json:"latest"`
	UpdatedAt string         `json:"updatedAt"`
	Versions  []IndexVersion `json:"versions"`
}

// IndexVersion is one version of a ProductIndex.
type IndexVersion struct {
	Version         string  `json:"version"`
	Tag             *string `json:"tag"`
	PublishedAt     string  `json:"publishedAt"`
	Prerelease      bool    `json:"prerelease"`
	SecurityUpdates bool    `json:"securityUpdates"`
	Deprecated      any     `json:"deprecated"`
	// PublishedBy, LastUpdatedBy, DeletedAt and DeletedBy are copied from release.json.
	PublishedBy   string  `json:"publishedBy"`
	LastUpdatedBy *string `json:"lastUpdatedBy"`
	DeletedAt     *string `json:"deletedAt"`
	DeletedBy     *string `json:"deletedBy"`
}

// ProductSummary is one product of GET /products.
type ProductSummary struct {
	Product     string  `json:"product"`
	DisplayName string  `json:"displayName"`
	Description string  `json:"description"`
	Latest      *string `json:"latest"`
	UpdatedAt   string  `json:"updatedAt"`
}

// BuildIndex describes product from the disk: every published version that has a release.json,
// and the card (registry.yaml) of the latest version, else of the last one published.
// It answers ErrNotFound for a product with no such version.
func BuildIndex(ctx context.Context, l core.Layout, product string) (*ProductIndex, error) {
	if reservedProduct(product) {
		return nil, core.ErrNotFound
	}
	dir, err := l.ProductKey(product)
	if err != nil {
		return nil, err
	}
	entries, err := l.Store().List(ctx, dir)
	if err != nil {
		return nil, err
	}
	var docs []ReleaseDocument
	for _, e := range entries {
		if !e.IsDir || !core.ValidName(e.Name) || strings.HasPrefix(e.Name, ".") {
			continue
		}
		raw, err := l.Store().Get(ctx, path.Join(dir, e.Name, releaseFile))
		if errors.Is(err, storage.ErrNotExist) {
			continue // published before release.json existed
		}
		if err != nil {
			return nil, err
		}
		var d ReleaseDocument
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		d.Version = e.Name // the directory is the truth, as for every route
		docs = append(docs, d)
	}

	if len(docs) == 0 {
		return nil, core.ErrNotFound
	}
	slices.SortStableFunc(docs, func(a, b ReleaseDocument) int { return compareVersions(b, a) })

	idx := &ProductIndex{
		APIVersion: APIVersion,
		Product:    product,
		Owners:     []Owner{},
		Links:      []Link{},
		Keywords:   []string{},
		Labels:     map[string]string{},
		Versions:   make([]IndexVersion, 0, len(docs)),
	}
	if latest, err := LatestVersion(l, product); err == nil {
		idx.Latest = &latest
	}
	cardFrom := &docs[0]
	for i := range docs {
		d := &docs[i]
		idx.Versions = append(idx.Versions, IndexVersion{
			Version: d.Version, Tag: d.Tag, PublishedAt: d.PublishedAt,
			Prerelease: d.Prerelease, SecurityUpdates: d.SecurityUpdates, Deprecated: d.Deprecated,
			PublishedBy: d.PublishedBy, LastUpdatedBy: d.LastUpdatedBy, DeletedAt: d.DeletedAt, DeletedBy: d.DeletedBy,
		})
		idx.UpdatedAt = max(idx.UpdatedAt, d.PublishedAt)
		if d.PublishedAt > cardFrom.PublishedAt {
			cardFrom = d
		}
	}
	if idx.Latest != nil {
		for i := range docs {
			if docs[i].Version == *idx.Latest {
				cardFrom = &docs[i]
			}
		}
	}

	idx.DisplayName = cardFrom.DisplayName
	card, err := readProductFile(ctx, l.Store(), path.Join(dir, cardFrom.Version, productFile))
	if err == nil && card != nil {
		idx.Description, idx.License, idx.Install = card.Description, card.License, card.Install
		if card.Owners != nil {
			idx.Owners = card.Owners
		}
		if card.Links != nil {
			idx.Links = card.Links
		}
		if card.Keywords != nil {
			idx.Keywords = card.Keywords
		}
		if card.Labels != nil {
			idx.Labels = card.Labels
		}
	}
	return idx, nil
}

// writeIndex rewrites <product>/index.json from the disk, atomically.
func writeIndex(ctx context.Context, l core.Layout, product string) error {
	idx, err := BuildIndex(ctx, l, product)
	if err != nil {
		return err
	}
	data, err := encodeDocument(idx)
	if err != nil {
		return err
	}
	dir, _ := l.ProductKey(product)
	return putBytes(ctx, l.Store(), path.Join(dir, indexFile), data)
}

// ReadIndex returns <product>/index.json while it still matches the disk: the same versions
// with a release.json, and the same latest version. When the file is missing, invalid or
// stale, it rebuilds the index with BuildIndex, without writing it: publish owns index.json.
// A published version never changes, so the card cannot change without the versions or the
// latest version changing too.
//
// On an object store, the answer is cached (see core.ReadCache) and index.json is trusted as
// written: only this server writes the bucket, and checking it would cost a List and a Stat
// per version at each read. The returned index is shared: callers must not modify it.
func ReadIndex(ctx context.Context, l core.Layout, product string) (*ProductIndex, error) {
	if reservedProduct(product) {
		return nil, core.ErrNotFound
	}
	v, err := l.Cache().Get("index/"+product, func() (any, error) {
		return readIndex(ctx, l, product)
	})
	if err != nil {
		return nil, err
	}
	return v.(*ProductIndex), nil
}

// readIndex is ReadIndex without its cache.
func readIndex(ctx context.Context, l core.Layout, product string) (*ProductIndex, error) {
	dir, err := l.ProductKey(product)
	if err != nil {
		return nil, err
	}
	raw, err := l.Store().Get(ctx, path.Join(dir, indexFile))
	if err != nil {
		return BuildIndex(ctx, l, product)
	}
	var idx ProductIndex
	if json.Unmarshal(raw, &idx) != nil || idx.APIVersion != APIVersion || idx.Product != product || len(idx.Versions) == 0 {
		return BuildIndex(ctx, l, product)
	}
	if !l.Store().Caps().AtomicRename {
		return &idx, nil
	}
	fresh, err := indexMatchesDisk(l, dir, product, &idx)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return BuildIndex(ctx, l, product)
	}
	return &idx, nil
}

// indexMatchesDisk reports whether idx lists exactly the versions of the product directory dir
// that have a release.json, and the latest version LatestVersion gives. It reads no release.json:
// one ReadDir, one stat per version and the small <product>/release.json.
func indexMatchesDisk(l core.Layout, dir, product string, idx *ProductIndex) (bool, error) {
	listed := make(map[string]bool, len(idx.Versions))
	for _, v := range idx.Versions {
		listed[v.Version] = true
	}
	ctx := context.TODO()
	if len(listed) != len(idx.Versions) {
		return false, nil
	}
	entries, err := l.Store().List(ctx, dir)
	if err != nil {
		return false, err
	}
	found := 0
	for _, e := range entries {
		if !e.IsDir || !core.ValidName(e.Name) || strings.HasPrefix(e.Name, ".") {
			continue
		}
		ok, err := storage.Exists(ctx, l.Store(), path.Join(dir, e.Name, releaseFile))
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if !listed[e.Name] {
			return false, nil
		}
		found++
	}
	if found != len(listed) {
		return false, nil
	}
	latest, err := LatestVersion(l, product)
	if err != nil {
		return idx.Latest == nil, nil
	}
	return idx.Latest != nil && *idx.Latest == latest, nil
}

// productNames lists the product directories of the store, by name; cached on an object store.
func productNames(ctx context.Context, l core.Layout) ([]string, error) {
	v, err := l.Cache().Get("products", func() (any, error) {
		names := []string{}
		entries, err := l.Store().List(ctx, l.BinariesKey())
		if errors.Is(err, storage.ErrNotExist) {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir && core.ValidName(e.Name) && !strings.HasPrefix(e.Name, ".") {
				names = append(names, e.Name)
			}
		}
		return names, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]string), nil
}

// ListProducts summarises every product that has a version with a release.json, by name.
func ListProducts(ctx context.Context, l core.Layout) ([]ProductSummary, error) {
	out := []ProductSummary{}
	names, err := productNames(ctx, l)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		idx, err := ReadIndex(ctx, l, name)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ProductSummary{
			Product: idx.Product, DisplayName: idx.DisplayName, Description: idx.Description,
			Latest: idx.Latest, UpdatedAt: idx.UpdatedAt,
		})
	}
	return out, nil
}

// ReadReleaseDocument returns the release.json of <product>/<version> ("latest" allowed) as is.
func ReadReleaseDocument(ctx context.Context, l core.Layout, product, version string) (json.RawMessage, error) {
	if !core.ValidName(product) {
		return nil, core.ErrNotFound
	}
	version, err := resolveVersion(l, product, version)
	if err != nil {
		return nil, err
	}
	dir, err := l.VersionKey(product, version)
	if err != nil {
		return nil, err
	}
	raw, err := l.Store().Get(ctx, path.Join(dir, releaseFile))
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, core.Errorf(http.StatusInternalServerError, "%s/%s/%s is not valid JSON", product, version, releaseFile)
	}
	return raw, nil
}

// AddProductRoutes registers the read-only routes of the local-registry/v1 standard on reg:
//
//	GET /products                        every product, with its latest version
//	GET /products/search 				 products by many criteria
//	GET /releases/search?publishedBy=    versions published by one caller
//	GET /{product}/index                 index.json of a product
//	GET /{product}/releases/{version}    release.json of a version ("latest" allowed)
func AddProductRoutes(reg *core.Registry) {
	l := reg.Layout
	reg.AddRouteE("/products", "GET", func(ctx context.Context, s ...string) (any, error) {
		return ListProducts(ctx, l)
	})
	reg.AddRouteE("/{product}/index", "GET", func(ctx context.Context, pvs ...string) (any, error) {
		return ReadIndex(ctx, l, pvs[0])
	})
	reg.AddRouteE("/{product}/releases/{version}", "GET", func(ctx context.Context, pvs ...string) (any, error) {
		return ReadReleaseDocument(ctx, l, pvs[0], pvs[1])
	})

	reg.Mux.HandleFunc("GET /products/search", func(w http.ResponseWriter, req *http.Request) {

		searchEntry := newSearchProduct(req, reg)
		p, err := searchEntry.parseQuery()
		if err != nil {
			core.WriteError(w, req, err)
			return
		}

		if p.Cursor != nil {
			q := req.URL.Query()
			q.Set("cursor", *p.Cursor)
			linkHeader := strings.Builder{}
			_, _ = fmt.Fprintf(&linkHeader, "<%s?%s>; rel=\"next\"", req.URL.Path, q.Encode())
			w.Header().Set("Link", linkHeader.String())
		}

		core.WriteJSON(w, http.StatusOK, p)
	})

	reg.Mux.HandleFunc("GET "+ReleaseSearchPath, func(w http.ResponseWriter, r *http.Request) {
		page, err := searchReleases(r, l)
		if err != nil {
			core.WriteError(w, r, err)
			return
		}
		setNextLink(w, r, page.Cursor)
		core.WriteJSON(w, http.StatusOK, page)
	})
}

// AddProductSchemaRoutes fetch product card schema specification
// GET /registry/json-schema
func AddProductSchemaRoutes(reg *core.Registry) {
	// l := reg.Layout
	reg.AddRouteE("/registry/json-schema", "GET", func(ctx context.Context, s ...string) (any, error) {
		schemaJson := schema.RegistrySchemaJson
		if len(schemaJson) == 0 {
			return nil, errors.New("registry.schema.json not found")
		}
		raw := json.RawMessage(schemaJson)
		if !json.Valid(raw) {
			return nil, errors.New("the registry.schema.json is invalid")
		}
		return raw, nil
	})
}

var semverRe = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

type semver struct {
	core [3]uint64
	pre  []string
}

func parseSemver(v string) (semver, bool) {
	m := semverRe.FindStringSubmatch(v)
	if m == nil {
		return semver{}, false
	}
	var s semver
	for i := range 3 {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return semver{}, false
		}
		s.core[i] = n
	}
	if m[4] != "" {
		s.pre = strings.Split(m[4], ".")
	}
	return s, true
}

// isPrerelease reports a semver pre-release version, such as 1.5.0-rc.1.
func isPrerelease(version string) bool {
	s, ok := parseSemver(version)
	return ok && len(s.pre) > 0
}

// compareSemver orders by semver precedence: 1.0.0-alpha < 1.0.0-alpha.1 < 1.0.0-beta < 1.0.0.
func compareSemver(a, b semver) int {
	if c := slices.Compare(a.core[:], b.core[:]); c != 0 {
		return c
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := range min(len(a.pre), len(b.pre)) {
		x, y := a.pre[i], b.pre[i]
		nx, errx := strconv.ParseUint(x, 10, 64)
		ny, erry := strconv.ParseUint(y, 10, 64)
		var c int
		switch {
		case errx == nil && erry == nil:
			c = cmp.Compare(nx, ny)
		case errx == nil:
			c = -1 // numeric identifiers sort first
		case erry == nil:
			c = 1
		default:
			c = strings.Compare(x, y)
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a.pre), len(b.pre))
}

// compareVersions orders semver versions by precedence, after every other version, which
// are ordered by publication date.
func compareVersions(a, b ReleaseDocument) int {
	sa, oka := parseSemver(a.Version)
	sb, okb := parseSemver(b.Version)
	switch {
	case oka && okb:
		if c := compareSemver(sa, sb); c != 0 {
			return c
		}
	case oka:
		return 1
	case okb:
		return -1
	}
	return cmp.Compare(a.PublishedAt, b.PublishedAt)
}
