package cli

import (
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/nivekalara237/local-registry/internal/webapp"
)

// uiNotBundled is the reason a binary without the interface serves the API only.
const uiNotBundled = "this binary holds no web interface"

// bundledWebApp returns the web interface of this binary, if any; tests replace it.
var bundledWebApp = webapp.Bundled

// validateUI checks the ui.* and cors.* settings, decides whether the web interface starts,
// and fills the derived values: its public URL, the API URL it is given, the CORS origins.
// A binary without the interface never fails for it: it serves the API only.
func validateUI(a *arguments) error {
	u := &a.ui
	if u.port < 1 || u.port > 65535 {
		return usagef("ui.port %d is out of range 1-65535", u.port)
	}
	for i, origin := range a.corsOrigins {
		o, err := checkOrigin(origin)
		if err != nil {
			return usagef("cors.allowed-origins: %v", err)
		}
		a.corsOrigins[i] = o
	}

	basePath, err := cleanBasePath(u.basePath)
	if err != nil {
		return usagef("ui.base-path: %v", err)
	}
	u.basePath = basePath
	if u.publicURL != "" {
		o, err := checkOrigin(u.publicURL)
		if err != nil {
			return usagef("ui.public-url: %v", err)
		}
		u.publicURL = o
	}
	if u.apiURL != "" {
		p, err := url.Parse(u.apiURL)
		if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" ||
			p.User != nil || p.RawQuery != "" || p.Fragment != "" {
			return usagef("ui.api-url %q must be an http or https URL with no user, query or fragment, such as https://registry.example.com", u.apiURL)
		}
		u.apiURL = strings.TrimRight(u.apiURL, "/")
	}

	_, bundled := bundledWebApp()
	switch {
	case !bundled:
		u.reason = uiNotBundled
	case u.disabled:
		u.reason = "disabled by --disable-ui"
	case !u.enable:
		u.reason = "disabled by ui.enable: false"
	default:
		u.active = true
		u.reason = "embedded in this binary"
	}
	if !u.active {
		return nil
	}

	if u.port == a.port {
		return usagef("ui.port %d is the port of the API: choose another one", u.port)
	}
	scheme := "http"
	if a.tlsCert != "" {
		scheme = "https"
	}
	if u.publicURL == "" {
		u.publicURL = scheme + "://" + net.JoinHostPort(browserHost(u.host), strconv.Itoa(u.port))
	}
	if u.apiURL == "" {
		u.apiURL = a.publicURL
	}
	if u.apiURL == "" {
		u.apiURL = scheme + "://" + net.JoinHostPort(browserHost(a.addr), strconv.Itoa(a.port))
	}
	if a.corsOrigins == nil {
		a.corsOrigins = []string{u.publicURL} // the interface reads the API from another port
	}
	return nil
}

// basePathSegment is one segment of ui.base-path: the characters of a URL path that need no escaping.
var basePathSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// cleanBasePath returns p as /a/b, without a trailing slash, or "" for the root: "ui", "/ui"
// and "/ui/" are the same base path. It must be the base the interface was built with
// (VITE_BASE_PATH).
func cleanBasePath(p string) (string, error) {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return "", nil
	}
	for segment := range strings.SplitSeq(trimmed, "/") {
		if segment == "." || segment == ".." || !basePathSegment.MatchString(segment) {
			return "", fmt.Errorf("%q must be a path such as /registry: segments of letters, digits, . _ ~ - (neither . nor .. alone)", p)
		}
	}
	return "/" + trimmed, nil
}

// checkOrigin returns origin without a trailing slash, or an error if it is not a browser
// origin: http or https, a host, nothing after it. "*" is refused: the origins are explicit.
func checkOrigin(origin string) (string, error) {
	o := strings.TrimSuffix(origin, "/")
	p, err := url.Parse(o)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" ||
		p.User != nil || p.Path != "" || p.RawQuery != "" || p.Fragment != "" || strings.HasSuffix(o, "?") {
		return "", fmt.Errorf("%q must be an origin such as https://ui.example.com: http or https, a host and an optional port, nothing after", origin)
	}
	return o, nil
}

// browserHost is the host a browser on this machine uses for a listening address: a
// wildcard address is not one it can reach.
func browserHost(addr string) string {
	switch addr {
	case "", "0.0.0.0", "::", "[::]":
		return "localhost"
	}
	return addr
}

// displayBasePath shows the root as "/" rather than an empty value.
func displayBasePath(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

// webAppFiles returns the interface to serve, when it starts.
func webAppFiles() fs.FS {
	files, _ := bundledWebApp()
	return files
}
