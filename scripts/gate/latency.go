package main

import (
	"cmp"
	"math"
	"slices"
)

// Latency sums up hook call times, in milliseconds.
type Latency struct {
	Calls   int     `json:"calls"`
	P50     float64 `json:"p50_ms"`
	P99     float64 `json:"p99_ms"`
	Max     float64 `json:"max_ms"`
	Over10  int     `json:"over_10ms"`  // the plan's target for p99
	Over50  int     `json:"over_50ms"`  // the PRD's budget
	Over200 int     `json:"over_200ms"` // where the hook gives up and fails open
	// Slowest: the five slowest calls, slowest first.
	Slowest []HookTime `json:"slowest"`
	// Ms: every call's time, in the order the calls started, so a batch
	// can pool them.
	Ms []float64 `json:"ms"`
}

// quantile is the q-th quantile of sorted values, nearest rank.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

// latency sums up hook times.
func latency(times []HookTime) Latency {
	l := Latency{Calls: len(times)}
	ms := make([]float64, len(times))
	for i, t := range times {
		ms[i] = t.Ms
		if t.Ms > 10 {
			l.Over10++
		}
		if t.Ms > 50 {
			l.Over50++
		}
		if t.Ms > 200 {
			l.Over200++
		}
	}
	l.Ms = slices.Clone(ms)
	slices.Sort(ms)
	l.P50, l.P99 = quantile(ms, 0.5), quantile(ms, 0.99)
	if len(ms) > 0 {
		l.Max = ms[len(ms)-1]
	}
	slowest := slices.Clone(times)
	slices.SortStableFunc(slowest, func(a, b HookTime) int { return cmp.Compare(b.Ms, a.Ms) })
	l.Slowest = slowest[:min(5, len(slowest))]
	return l
}

// pooled sums up the calls of several runs' latencies.
func pooled(ls []*Latency) Latency {
	var times []HookTime
	for _, l := range ls {
		if l == nil {
			continue
		}
		for _, ms := range l.Ms {
			times = append(times, HookTime{Ms: ms})
		}
	}
	p := latency(times)
	p.Slowest, p.Ms = nil, nil
	for _, l := range ls {
		if l != nil {
			p.Slowest = append(p.Slowest, l.Slowest...)
		}
	}
	slices.SortStableFunc(p.Slowest, func(a, b HookTime) int { return cmp.Compare(b.Ms, a.Ms) })
	p.Slowest = p.Slowest[:min(5, len(p.Slowest))]
	return p
}
