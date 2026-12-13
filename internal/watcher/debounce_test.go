package watcher

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestDebouncerQuiet(t *testing.T) {
	gittest.Slow(t)
	d := newDebouncer(50*time.Millisecond, 400*time.Millisecond)
	defer d.Stop()
	start := time.Now()
	d.Event(start)
	select {
	case <-d.C():
		if el := time.Since(start); el < 40*time.Millisecond || el > 300*time.Millisecond {
			t.Errorf("fired after %s, want about 50ms", el)
		}
		d.Fired()
	case <-time.After(time.Second):
		t.Fatal("never fired")
	}
	select {
	case <-d.C():
		t.Fatal("fired again with no new events")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestDebouncerQuietResets(t *testing.T) {
	gittest.Slow(t)
	d := newDebouncer(80*time.Millisecond, 2*time.Second)
	defer d.Stop()
	start := time.Now()
	for i := 0; i < 5; i++ { // events every 30ms keep postponing the firing
		d.Event(time.Now())
		time.Sleep(30 * time.Millisecond)
	}
	<-d.C()
	if el := time.Since(start); el < 150*time.Millisecond {
		t.Errorf("fired after %s, before events went quiet", el)
	}
}

// TestDebouncerMaxWait: constant events still fire by max after the first.
func TestDebouncerMaxWait(t *testing.T) {
	gittest.Slow(t)
	d := newDebouncer(100*time.Millisecond, 300*time.Millisecond)
	defer d.Stop()
	stop := make(chan struct{})
	events := make(chan time.Time)
	go func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				close(events)
				return
			case now := <-tick.C:
				events <- now
			}
		}
	}()

	start := time.Now()
	d.Event(start)
	var fires []time.Duration
	deadline := time.After(1100 * time.Millisecond)
loop:
	for {
		select {
		case now := <-events:
			d.Event(now)
		case <-d.C():
			fires = append(fires, time.Since(start))
			d.Fired()
		case <-deadline:
			break loop
		}
	}
	close(stop)
	for range events {
	}

	if len(fires) < 2 {
		t.Fatalf("fired %d times in 1.1s of constant events, want at least 2: %v", len(fires), fires)
	}
	if fires[0] > 600*time.Millisecond {
		t.Errorf("first firing after %s, want about 300ms (max wait)", fires[0])
	}
}

func TestIgnoredPaths(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, ".gitignore", "node_modules/\nbuild/\n*.log\n")
	r.Write(r.Dir, "node_modules/x/index.js", "x\n")
	r.Write(r.Dir, "src/build/out.o", "x\n")
	r.Write(r.Dir, "tracked.log", "x\n")
	r.Run(r.Dir, "add", "-f", ".gitignore", "tracked.log")
	r.Run(r.Dir, "commit", "-q", "-m", "ignore rules")

	got, err := ignoredPaths(context.Background(), r.Git(), r.Dir, []string{
		"node_modules", "node_modules/x/index.js", "src", "src/build", "debug.log",
		"a dir/new file.log", "tracked.log", "README.md", "gone/deleted.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"node_modules": true, "node_modules/x/index.js": true, "src/build": true,
		"debug.log": true, "a dir/new file.log": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ignored = %v, want %v", got, want)
	}

	none, err := ignoredPaths(context.Background(), r.Git(), r.Dir, []string{"src", "README.md"})
	if err != nil || len(none) != 0 {
		t.Fatalf("nothing ignored: got %v, err %v", none, err)
	}
	if empty, err := ignoredPaths(context.Background(), r.Git(), r.Dir, nil); err != nil || len(empty) != 0 {
		t.Fatalf("no paths: got %v, err %v", empty, err)
	}
}

func TestIgnoredPathsBatches(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, ".gitignore", "*.tmp\n")
	r.Commit(r.Dir, "ignore")
	var rels []string
	for i := 0; i < ignoreBatch*2+5; i++ {
		ext := ".go"
		if i%2 == 0 {
			ext = ".tmp"
		}
		rels = append(rels, "f"+string(rune('a'+i%26))+"/"+strconv.Itoa(i)+ext)
	}
	got, err := ignoredPaths(context.Background(), r.Git(), r.Dir, rels)
	if err != nil {
		t.Fatal(err)
	}
	if want := ignoreBatch + 3; len(got) != want {
		t.Fatalf("got %d ignored paths across batches, want %d", len(got), want)
	}
}
