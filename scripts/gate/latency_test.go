package main

import (
	"slices"
	"testing"
)

func TestLatency(t *testing.T) {
	var times []HookTime
	for i := 1; i <= 100; i++ {
		times = append(times, HookTime{Name: "PreToolUse:Read", Ms: float64(i)})
	}
	times = append(times, HookTime{Name: "PreToolUse:Edit", Ms: 250})
	l := latency(times)
	if l.Calls != 101 || l.P50 != 51 || l.P99 != 100 || l.Max != 250 || l.Over10 != 91 || l.Over50 != 51 || l.Over200 != 1 ||
		len(l.Slowest) != 5 || l.Slowest[0].Ms != 250 || l.Slowest[1].Ms != 100 || len(l.Ms) != 101 || l.Ms[100] != 250 {
		t.Errorf("latency %+v", l)
	}
	a, b := latency([]HookTime{{Ms: 1}, {Ms: 3}}), latency([]HookTime{{Ms: 2}, {Ms: 90}})
	p := pooled([]*Latency{&a, nil, &b})
	if p.Calls != 4 || p.P50 != 2 || p.Max != 90 || p.Over50 != 1 || p.Ms != nil ||
		!slices.EqualFunc(p.Slowest, []HookTime{{Ms: 90}, {Ms: 3}, {Ms: 2}, {Ms: 1}}, func(x, y HookTime) bool { return x.Ms == y.Ms }) {
		t.Errorf("pooled %+v", p)
	}
}
