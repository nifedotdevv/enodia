package watcher

import (
	"errors"
	"reflect"
	"testing"
)

func TestOutbox(t *testing.T) {
	o := newOutbox()
	a := Agent{ID: "/a", Name: "a"}
	b := Agent{ID: "/b", Name: "b"}
	put := func(kind ResultKind, ag Agent, changes ...string) {
		r := Result{Kind: kind, Agent: ag}
		for _, c := range changes {
			r.Changes = append(r.Changes, FileChange{Kind: Modified, Path: c})
		}
		if kind == ResultError {
			r.Err = errors.New("boom")
		}
		o.put(r)
	}
	put(ResultUpdated, a, "1")
	put(ResultUpdated, b, "1")
	put(ResultError, a)
	put(ResultUpdated, a, "2") // replaces a's first update and moves behind b's
	put(ResultChecked, Agent{})
	put(ResultChecked, Agent{}) // replaces the first check
	put(ResultRemoved, b)       // replaces b's update

	var got []string
	for {
		r, ok := o.pop()
		if !ok {
			break
		}
		s := string(r.Kind) + " " + r.Agent.Name
		if len(r.Changes) > 0 {
			s += " " + r.Changes[0].Path
		}
		got = append(got, s)
	}
	want := []string{"error a", "updated a 2", "checked ", "removed b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
	if o.len() != 0 {
		t.Fatalf("%d results left", o.len())
	}
}
