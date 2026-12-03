package progress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// clock is a fake time that moves only when told.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// newTransfer is a Transfer writing to a buffer, on a fake clock.
func newTransfer(total int64) (*Transfer, *clock, *bytes.Buffer) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := &clock{t: time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)}
	return start(context.Background(), logger, c.now, "upload", "disk", "s3", "p/1.0/a.iso", total), c, &buf
}

func lines(buf *bytes.Buffer) []string {
	return strings.Split(strings.TrimSpace(buf.String()), "\n")
}

func TestSizeAndDuration(t *testing.T) {
	for n, want := range map[int64]string{0: "0B", 1023: "1023B", 1024: "1.0KiB", 8 << 20: "8.0MiB", 2918598656: "2.7GiB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
	if got := Duration(1500 * time.Microsecond); got != "2ms" {
		t.Errorf("Duration = %q", got)
	}
	if got := Duration(83*time.Second + 400*time.Millisecond); got != "1m23s" {
		t.Errorf("Duration = %q", got)
	}
}

func TestTransferLines(t *testing.T) {
	const total = 100 << 20
	tr, c, buf := newTransfer(total)
	chunk := make([]byte, 10<<20)
	for range 3 { // 30 MiB in 3 s: no line yet
		_, _ = tr.Write(chunk)
		c.advance(time.Second)
	}
	if buf.Len() != 0 {
		t.Fatalf("a line before 5 s: %s", buf)
	}
	c.advance(2 * time.Second) // 5 s since the first byte
	_, _ = tr.Write(chunk)
	got := lines(buf)
	if len(got) != 1 {
		t.Fatalf("lines = %q", got)
	}
	want := `msg="[disk:===========>                  :s3]  40%  40.0MiB/100.0MiB  8.0MiB/s  5s  ETA 8s"`
	if !strings.Contains(got[0], want) || !strings.Contains(got[0], "level=DEBUG") ||
		!strings.Contains(got[0], "op=upload") || !strings.Contains(got[0], "file=p/1.0/a.iso") {
		t.Fatalf("line = %s\nwant %s", got[0], want)
	}
	for range 6 {
		_, _ = tr.Write(chunk)
	}
	c.advance(time.Second)
	tr.Done(nil)
	tr.Done(nil) // once only
	got = lines(buf)
	if len(got) != 2 || !strings.Contains(got[1], `[disk:==============================:s3] 100%  100.0MiB in 6s (16.7MiB/s)`) {
		t.Fatalf("last line = %q", got)
	}
}

func TestTransferAbortedAndSmall(t *testing.T) {
	tr, c, buf := newTransfer(1 << 20) // under the threshold: the last line only
	_, _ = tr.Write(make([]byte, 256<<10))
	c.advance(10 * time.Second)
	_, _ = tr.Write(make([]byte, 256<<10))
	tr.Done(errors.New("client gone"))
	got := lines(buf)
	if len(got) != 1 || !strings.Contains(got[0], "50%  aborted at 512.0KiB/1.0MiB after 10s") ||
		!strings.Contains(got[0], `error="client gone"`) {
		t.Fatalf("lines = %q", got)
	}

	// Nothing sent, no error (a HEAD, a 304): no line.
	tr, _, buf = newTransfer(1 << 20)
	tr.Done(nil)
	if buf.Len() != 0 {
		t.Fatalf("line for an empty transfer: %s", buf)
	}

	// Unknown size: no percentage.
	tr, _, buf = newTransfer(-1)
	_, _ = tr.Write([]byte("abc"))
	tr.Done(nil)
	if got := lines(buf); !strings.Contains(got[0], "[disk:                              :s3]  3B in") {
		t.Fatalf("unknown size = %q", got)
	}
}

func TestNilTransfer(t *testing.T) {
	var tr *Transfer
	if n, err := tr.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	tr.Done(errors.New("ignored"))
	r := strings.NewReader("abc")
	if Reader(nil, r) != r {
		t.Fatal("Reader(nil) wraps")
	}
	// The default logger writes from the info level.
	if Start(context.Background(), "upload", "client", "disk", "f", 10) != nil {
		t.Fatal("Start at the info level")
	}
}

func TestReaderKeepsInterfaces(t *testing.T) {
	tr, _, _ := newTransfer(6)
	if _, ok := Reader(tr, strings.NewReader("abcdef")).(interface {
		io.Seeker
		io.ReaderAt
	}); !ok {
		t.Fatal("Seeker and ReaderAt lost")
	}
	if _, ok := Reader(tr, io.NopCloser(nil)).(io.Seeker); ok {
		t.Fatal("Seeker made up")
	}
	if _, ok := Reader(tr, struct{ io.ReadSeeker }{strings.NewReader("a")}).(io.ReaderAt); ok {
		t.Fatal("ReaderAt made up")
	}
	if _, ok := Reader(tr, struct {
		io.Reader
		io.ReaderAt
	}{strings.NewReader("a"), strings.NewReader("a")}).(io.ReaderAt); !ok {
		t.Fatal("ReaderAt lost")
	}
}

func TestReaderCountsEachByteOnce(t *testing.T) {
	tr, _, _ := newTransfer(6)
	r := Reader(tr, strings.NewReader("abcdef")).(interface {
		io.ReadSeeker
		io.ReaderAt
	})
	// A checksum pass, then the send: the same bytes twice.
	if _, err := io.ReadAll(r); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(r); err != nil {
		t.Fatal(err)
	}
	// Parts read out of order, one twice.
	p := make([]byte, 2)
	_, _ = r.ReadAt(p, 4)
	_, _ = r.ReadAt(p, 0)
	_, _ = r.ReadAt(p, 4)
	if got := tr.done(); got != 6 {
		t.Fatalf("done = %d, want 6", got)
	}
}

func TestReaderSeekSetsOffset(t *testing.T) {
	tr, _, buf := newTransfer(10)
	r := Reader(tr, strings.NewReader("0123456789")).(io.ReadSeeker)
	// As http.ServeContent does for "Range: bytes=6-": find the size, rewind, seek to the range.
	_, _ = r.Seek(0, io.SeekEnd)
	_, _ = r.Seek(0, io.SeekStart)
	_, _ = r.Seek(6, io.SeekStart)
	if b, _ := io.ReadAll(r); string(b) != "6789" {
		t.Fatalf("read %q", b)
	}
	tr.Done(nil)
	if got := lines(buf); !strings.Contains(got[0], "100% (from 60%)  4B in") {
		t.Fatalf("line = %q", got)
	}
}

func TestReaderSeekError(t *testing.T) {
	tr, _, _ := newTransfer(10)
	r := Reader(tr, strings.NewReader("0123456789")).(io.Seeker)
	if _, err := r.Seek(-1, io.SeekStart); err == nil {
		t.Fatal("Seek before the start")
	}
	if tr.offset != 0 {
		t.Fatalf("a failed Seek moved the offset to %d", tr.offset)
	}
}

func TestSpans(t *testing.T) {
	var s spans
	s.add(10, 20)
	s.add(0, 5)
	s.add(30, 40)
	s.add(5, 10) // joins the first two
	s.add(15, 35)
	if len(s) != 1 || s[0] != [2]int64{0, 40} || s.total() != 40 || s.end() != 40 {
		t.Fatalf("spans = %v", s)
	}
}
