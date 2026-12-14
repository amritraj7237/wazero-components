package host

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/amritraj7237/wazero-components/types"
)

type clockPollable struct{ readyAt time.Time }

func addClockImports(entries Imports, version string, origin time.Time) {
	wall := "wasi:clocks/wall-clock" + version
	mono := "wasi:clocks/monotonic-clock" + version
	poll := "wasi:io/poll" + version
	entries[wall+"now"] = func(context.Context, []any) (any, error) {
		now := time.Now()
		return types.Record{"seconds": uint64(max(0, now.Unix())), "nanoseconds": uint32(now.Nanosecond())}, nil
	}
	entries[wall+"resolution"] = func(context.Context, []any) (any, error) {
		return types.Record{"seconds": uint64(0), "nanoseconds": uint32(1)}, nil
	}
	entries[mono+"now"] = func(context.Context, []any) (any, error) { return uint64(time.Since(origin)), nil }
	entries[mono+"resolution"] = func(context.Context, []any) (any, error) { return uint64(1), nil }
	entries[mono+"subscribe-duration"] = subscribeClock(time.Now)
	entries[mono+"subscribe-instant"] = subscribeClock(func() time.Time { return origin })
	entries[poll+"[method]pollable.ready"] = func(_ context.Context, args []any) (any, error) {
		p, err := getClockPollable(args)
		if err != nil {
			return nil, err
		}
		return !time.Now().Before(p.readyAt), nil
	}
	entries[poll+"[method]pollable.block"] = func(ctx context.Context, args []any) (any, error) {
		p, err := getClockPollable(args)
		if err != nil {
			return nil, err
		}
		return nil, waitClock(ctx, p.readyAt)
	}
	entries[poll+"poll"] = pollClocks
}

func subscribeClock(base func() time.Time) Func {
	return func(_ context.Context, args []any) (any, error) {
		if len(args) != 1 {
			return nil, fmt.Errorf("clock subscription expects one timestamp")
		}
		n, ok := args[0].(uint64)
		if !ok {
			return nil, fmt.Errorf("clock subscription expects a u64 timestamp")
		}
		ready := base().Add(time.Duration(min(n, uint64(math.MaxInt64))))
		return NewResource(clockPollable{readyAt: ready}, nil), nil
	}
}

func getClockPollable(args []any) (clockPollable, error) {
	if len(args) != 1 {
		return clockPollable{}, fmt.Errorf("pollable method expects one handle")
	}
	handle, ok := args[0].(*Resource)
	if !ok {
		return clockPollable{}, fmt.Errorf("expected a pollable handle")
	}
	value, err := handle.Value()
	if err != nil {
		return clockPollable{}, err
	}
	p, ok := value.(clockPollable)
	if !ok {
		return clockPollable{}, fmt.Errorf("expected a clock pollable")
	}
	return p, nil
}

func waitClock(ctx context.Context, when time.Time) error {
	until := time.Until(when)
	if until <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(until)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func pollClocks(ctx context.Context, args []any) (any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("poll expects a list of pollables")
	}
	input, ok := args[0].([]any)
	if !ok || len(input) == 0 {
		return nil, fmt.Errorf("poll requires at least one pollable")
	}
	deadlines := make([]time.Time, len(input))
	var first time.Time
	for i, value := range input {
		p, err := getClockPollable([]any{value})
		if err != nil {
			return nil, err
		}
		deadlines[i] = p.readyAt
		if first.IsZero() || p.readyAt.Before(first) {
			first = p.readyAt
		}
	}
	if err := waitClock(ctx, first); err != nil {
		return nil, err
	}
	now := time.Now()
	result := make([]uint32, 0, len(deadlines))
	for i, when := range deadlines {
		if !now.Before(when) {
			result = append(result, uint32(i))
		}
	}
	return result, nil
}
