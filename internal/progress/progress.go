package progress

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	interval  = 5 * time.Second
	threshold = 8 << 20
	barWidth  = 30
)

type Transfer struct {
	ctx            context.Context
	op, from, to   string
	name           string
	total          int64
	now            func() time.Time
	logger         *slog.Logger
	mu             sync.Mutex
	start, last    time.Time
	offset         int64
	seen           spans
	read, finished bool
}

// Enabled reports whether progress is written: only at the debug level.
func Enabled(ctx context.Context) bool {
	return slog.Default().Enabled(ctx, slog.LevelDebug)
}

// Start begins the transfer of name, total bytes (-1: unknown), from one side to the other
// (disk, s3, client). Its progress is written at the debug level every 5 s for a file of at
// least 8 MiB, then once at the end:
//
//	[disk:==========>                   :s3]  34%  930.0MiB/2.7GiB  33.9MiB/s  27s  ETA 53s
//
// It returns nil when the debug level is off: every method of a nil Transfer is a no-op.
func Start(ctx context.Context, op, from, to, name string, total int64) *Transfer {
	if !Enabled(ctx) {
		return nil
	}
	return start(ctx, slog.Default(), time.Now, op, from, to, name, total)
}

// start is Start with its logger and clock, for the tests.
func start(ctx context.Context, logger *slog.Logger, now func() time.Time, op, from, to, name string, total int64) *Transfer {
	t := now()
	return &Transfer{ctx: ctx, op: op, from: from, to: to, name: name, total: total,
		now: now, logger: logger, start: t, last: t}
}

// Write counts p as sent, so a Transfer can sit in an io.MultiWriter.
func (t *Transfer) Write(p []byte) (int, error) {
	if t != nil {
		t.mu.Lock()
		t.mark(t.seen.end(), int64(len(p)))
		t.mu.Unlock()
	}
	return len(p), nil
}

// mark records that n bytes at off were transferred, then writes a line if one is due.
// Bytes read twice (a retry, a checksum pass) count once. The caller holds t.mu.
func (t *Transfer) mark(off, n int64) {
	if n <= 0 {
		return
	}
	if !t.read {
		t.read = true
		t.start, t.last = t.now(), t.now()
	}
	t.seen.add(off, off+n)
	if now := t.now(); now.Sub(t.last) >= interval && t.total >= threshold {
		t.last = now
		t.logger.DebugContext(t.ctx, t.line(now), "op", t.op, "file", t.name)
	}
}

// Done writes the last line of the transfer: its size, duration and rate, or where it stopped
// on err. A transfer that sent nothing and did not fail writes nothing (a HEAD, a 304).
func (t *Transfer) Done(err error) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished || (!t.read && err == nil) {
		return
	}
	t.finished = true
	attrs := []any{"op", t.op, "file", t.name}
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	t.logger.DebugContext(t.ctx, t.lineDone(t.now(), err), attrs...)
}

// done is the number of bytes transferred, starting from offset.
func (t *Transfer) done() int64 {
	d := t.offset + t.seen.total()
	if t.total >= 0 {
		d = min(d, t.total)
	}
	return d
}

// line is a progress line: bar, percentage, bytes, rate, elapsed time and remaining time.
func (t *Transfer) line(now time.Time) string {
	elapsed := now.Sub(t.start)
	done := t.done()
	rate := rateOf(t.seen.total(), elapsed)
	var b strings.Builder
	b.WriteString(t.bar(done))
	if t.total > 0 {
		fmt.Fprintf(&b, " %3d%%  %s/%s", done*100/t.total, Size(done), Size(t.total))
	} else {
		fmt.Fprintf(&b, "   ?%%  %s", Size(done))
	}
	fmt.Fprintf(&b, "  %s/s  %s", Size(int64(rate)), Duration(elapsed))
	if t.total > 0 && rate > 0 {
		fmt.Fprintf(&b, "  ETA %s", Duration(time.Duration(float64(t.total-done)/rate*float64(time.Second))))
	}
	return b.String()
}

// lineDone is the last line: what was transferred and how fast, or where it stopped.
func (t *Transfer) lineDone(now time.Time, err error) string {
	elapsed := now.Sub(t.start)
	done := t.done()
	var b strings.Builder
	b.WriteString(t.bar(done))
	if t.total > 0 {
		_, _ = fmt.Fprintf(&b, " %3d%%", done*100/t.total)
		if t.offset > 0 {
			_, _ = fmt.Fprintf(&b, " (from %d%%)", t.offset*100/t.total)
		}
	}
	if err != nil {
		_, _ = fmt.Fprintf(&b, "  aborted at %s", Size(done))
		if t.total > 0 {
			_, _ = fmt.Fprintf(&b, "/%s", Size(t.total))
		}
		_, _ = fmt.Fprintf(&b, " after %s", Duration(elapsed))
		return b.String()
	}
	sent := t.seen.total()
	_, _ = fmt.Fprintf(&b, "  %s in %s (%s/s)", Size(sent), Duration(elapsed), Size(int64(rateOf(sent, elapsed))))
	return b.String()
}

// bar is [from:=====>      :to], filled by done out of total; empty when total is unknown.
func (t *Transfer) bar(done int64) string {
	fill := 0
	if t.total > 0 {
		fill = int(done * barWidth / t.total)
	}
	var b strings.Builder
	b.WriteString("[" + t.from + ":")
	switch {
	case fill >= barWidth:
		b.WriteString(strings.Repeat("=", barWidth))
	case fill > 0:
		b.WriteString(strings.Repeat("=", fill-1) + ">" + strings.Repeat(" ", barWidth-fill))
	default:
		b.WriteString(strings.Repeat(" ", barWidth))
	}
	b.WriteString(":" + t.to + "]")
	return b.String()
}

// rateOf is n bytes over d, in bytes per second.
func rateOf(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) / d.Seconds()
}

// Size formats n bytes in binary units: 512B, 8.0KiB, 930.0MiB, 2.7GiB.
func Size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(n)/float64(div), "KMGTP"[exp])
}

// Duration rounds d to the second, or to the millisecond under a second.
func Duration(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}

// Reader returns r counting into t what is read from it; r itself when t is nil. The result
// keeps io.Seeker and io.ReaderAt when r has them: the S3 SDK and http.ServeContent need them.
// Before the first read, a Seek sets where the transfer starts (a download resumed with Range).
func Reader(t *Transfer, r io.Reader) io.Reader {
	if t == nil {
		return r
	}
	c := &counter{r: r, t: t}
	s, isSeeker := r.(io.Seeker)
	ra, isReaderAt := r.(io.ReaderAt)
	switch {
	case isSeeker && isReaderAt:
		return &seekReaderAt{seekCounter{c, s}, ra}
	case isSeeker:
		return &seekCounter{c, s}
	case isReaderAt:
		return &readerAt{c, ra}
	}
	return c
}

type counter struct {
	r   io.Reader
	t   *Transfer
	pos int64
}

// Read reads from the underlying reader and counts the bytes at their position.
func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.t.mu.Lock()
	c.t.mark(c.pos, int64(n))
	c.t.mu.Unlock()
	c.pos += int64(n)
	return n, err
}

type seekCounter struct {
	*counter
	s io.Seeker
}

// Seek moves the underlying reader; before the first read, it also sets the start offset.
func (c *seekCounter) Seek(offset int64, whence int) (int64, error) {
	pos, err := c.s.Seek(offset, whence)
	if err != nil {
		return pos, err
	}
	c.pos = pos
	c.t.mu.Lock()
	if !c.t.read {
		c.t.offset = pos
	}
	c.t.mu.Unlock()
	return pos, nil
}

type readerAt struct {
	*counter
	ra io.ReaderAt
}

// ReadAt reads at off from the underlying reader and counts the bytes there.
func (c *readerAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.ra.ReadAt(p, off)
	c.t.mu.Lock()
	c.t.mark(off, int64(n))
	c.t.mu.Unlock()
	return n, err
}

type seekReaderAt struct {
	seekCounter
	ra io.ReaderAt
}

// ReadAt reads at off from the underlying reader and counts the bytes there.
func (c *seekReaderAt) ReadAt(p []byte, off int64) (int, error) {
	return (&readerAt{c.counter, c.ra}).ReadAt(p, off)
}

type spans [][2]int64

// add merges [from, to) into s, a sorted set of disjoint byte ranges.
func (s *spans) add(from, to int64) {
	if last := len(*s) - 1; last >= 0 && from >= (*s)[last][0] && from <= (*s)[last][1] {
		(*s)[last][1] = max(to, (*s)[last][1])
		return
	}
	out := (*s)[:0:0]
	for _, sp := range *s {
		switch {
		case sp[1] < from || sp[0] > to:
			out = append(out, sp)
		default:
			from, to = min(from, sp[0]), max(to, sp[1])
		}
	}
	out = append(out, [2]int64{from, to})
	for i := len(out) - 1; i > 0 && out[i][0] < out[i-1][0]; i-- {
		out[i], out[i-1] = out[i-1], out[i]
	}
	*s = out
}

// total is the number of bytes s covers.
func (s spans) total() int64 {
	var n int64
	for _, sp := range s {
		n += sp[1] - sp[0]
	}
	return n
}

// end is the end of the last range, where a sequential write continues.
func (s spans) end() int64 {
	if len(s) == 0 {
		return 0
	}
	return s[len(s)-1][1]
}
