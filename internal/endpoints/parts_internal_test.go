package endpoints

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionStateDuringCompletion(t *testing.T) {
	state := newSessionRegistry().state("id")
	if err := state.beginPart(1); err != nil {
		t.Fatal(err)
	}
	if err := state.beginCompletion(); err == nil || !strings.Contains(err.Error(), "part 1 is being uploaded") {
		t.Fatalf("completion while part 1 is received = %v", err)
	}
	state.endPart(1)
	if err := state.beginCompletion(); err != nil {
		t.Fatal(err)
	}
	// While completing: no part, no second completion, no abort.
	if err := state.beginPart(2); err == nil || !strings.Contains(err.Error(), "being completed") {
		t.Fatalf("part during the completion = %v", err)
	}
	if err := state.beginCompletion(); err == nil {
		t.Fatal("second completion accepted")
	}
	if !state.isCompleting() {
		t.Fatal("not completing")
	}
	state.endCompletion() // a failed completion reopens the session
	if err := state.beginPart(2); err != nil {
		t.Fatalf("part after a failed completion = %v", err)
	}
}

func TestSessionRegistryForgets(t *testing.T) {
	registry := newSessionRegistry()
	first := registry.state("id")
	if registry.state("id") != first {
		t.Fatal("state not kept")
	}
	registry.forget("id")
	if registry.state("id") == first {
		t.Fatal("state not forgotten")
	}
}

func TestPartHelpers(t *testing.T) {
	session := &uploadSession{FileSize: 250, PartSize: 100, PartsCount: 3}
	for number, want := range map[int][2]int64{1: {0, 100}, 2: {100, 100}, 3: {200, 50}} {
		if offset, size := session.partBounds(number); offset != want[0] || size != want[1] {
			t.Errorf("partBounds(%d) = %d, %d", number, offset, size)
		}
	}
	if got := partSizeFor(1<<20, 64<<10); got != 64<<10 {
		t.Errorf("small file: part %d", got)
	}
	if got := partSizeFor(100<<30, 64<<20); got != 64<<20 {
		t.Errorf("100 GiB in parts of 64 MiB: part %d", got)
	}
	if got := partSizeFor(1<<40, 64<<20); got != 105<<20 { // 1 TiB / 10000 = 104.9 MiB, rounded up
		t.Errorf("1 TiB: part %d", got)
	}
	numbers := make([]int, 60)
	for i := range numbers {
		numbers[i] = i + 1
	}
	if got := formatPartNumbers(numbers); !strings.HasSuffix(got, "49, 50 and 10 more") {
		t.Errorf("formatPartNumbers = %q", got)
	}
	if missing := missingParts(session, []uploadedPart{{Number: 2}}); len(missing) != 2 || missing[0] != 1 || missing[1] != 3 {
		t.Errorf("missingParts = %v", missing)
	}
	if !validSha256(strings.Repeat("ab", 32)) || validSha256("ab") || validSha256(strings.Repeat("zz", 32)) {
		t.Error("validSha256")
	}
}

func TestUploadedPartsIgnoresBrokenMarkers(t *testing.T) {
	dir := t.TempDir()
	parts := filepath.Join(dir, sessionPartsName)
	if err := os.MkdirAll(filepath.Join(parts, "7"), 0o755); err != nil { // a directory, not a marker
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"2":        strings.Repeat("ab", 32) + " 100\n",
		"1":        strings.Repeat("cd", 32) + " 100\n",
		"3":        "garbage",
		".tmp-123": "being written",
	} {
		if err := os.WriteFile(filepath.Join(parts, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := uploadedParts(dir)
	if err != nil || len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 || got[1].Size != 100 {
		t.Fatalf("uploadedParts = %+v, %v", got, err)
	}
	if _, err := uploadedParts(filepath.Join(dir, "none")); err == nil {
		t.Fatal("uploadedParts of a missing session")
	}
}
