//go:build !webapp

package webapp_test

import (
	"testing"

	"github.com/nivekalara237/local-registry/internal/webapp"
)

// TestBundled: without the webapp build tag, the binary holds no interface.
func TestBundled(t *testing.T) {
	if files, ok := webapp.Bundled(); ok || files != nil {
		t.Fatalf("Bundled() = %v, %v without the webapp tag", files, ok)
	}
}
