package watcher

import "time"

// Default debounce timings: react once a worktree has been quiet for
// DefaultQuiet, but never later than DefaultMaxWait after the first event
// of a burst, so constant editing is still checked on time.
const (
	DefaultQuiet   = 500 * time.Millisecond
	DefaultMaxWait = 2 * time.Second
)

// debouncer turns a stream of events into a single firing: it fires once
// events have stopped for quiet, or max after the first event of a burst,
// whichever comes first. It is not safe for concurrent use; each worktree
// goroutine owns one.
type debouncer struct {
	quiet, max time.Duration
	timer      *time.Timer
	first      time.Time // first event of the current burst; zero when idle
}

func newDebouncer(quiet, max time.Duration) *debouncer {
	t := time.NewTimer(time.Hour)
	t.Stop()
	return &debouncer{quiet: quiet, max: max, timer: t}
}

// Event records an event at now and (re)arms the timer.
func (d *debouncer) Event(now time.Time) {
	if d.first.IsZero() {
		d.first = now
	}
	deadline := now.Add(d.quiet)
	if limit := d.first.Add(d.max); deadline.After(limit) {
		deadline = limit
	}
	// Since Go 1.23, Reset on a fired or stopped timer leaves no stale
	// value in C.
	d.timer.Reset(max(deadline.Sub(now), 0))
}

// C fires when the current burst should be handled. Call Fired after
// receiving from it.
func (d *debouncer) C() <-chan time.Time { return d.timer.C }

// Fired ends the current burst.
func (d *debouncer) Fired() { d.first = time.Time{} }

// Stop disarms the timer.
func (d *debouncer) Stop() { d.timer.Stop() }
