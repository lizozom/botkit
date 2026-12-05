package bot

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lizozom/botkit/schedule"
	"github.com/lizozom/botkit/store"
)

func newKVBot(t *testing.T) *Bot {
	t.Helper()
	kv, err := store.NewKV(filepath.Join(t.TempDir(), "kv.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kv.Close() })
	return &Bot{kv: kv}
}

// A wall-clock job fires once per period: a second fire in the same period
// (a restart) is a no-op, and a failed run leaves the period open.
func TestFireJobOncePerPeriod(t *testing.T) {
	b := newKVBot(t)
	ctx := context.Background()
	runs := 0
	fail := true
	j := scheduledJob{name: "audit", spec: schedule.WeeklyAt(time.Sunday, 9, "UTC"), fn: func(context.Context) error {
		runs++
		if fail {
			return errors.New("boom")
		}
		return nil
	}}

	if b.fireJob(ctx, j) {
		t.Fatal("a failed run must report failure")
	}
	fail = false
	if !b.fireJob(ctx, j) {
		t.Fatal("a successful run must report success")
	}
	if !b.fireJob(ctx, j) {
		t.Fatal("an already-done period counts as success")
	}
	if runs != 2 {
		t.Errorf("job ran %d times, want 2 (the failure, then one success)", runs)
	}
}

// Interval jobs carry no marker: every fire runs.
func TestFireJobIntervalAlwaysRuns(t *testing.T) {
	b := newKVBot(t)
	runs := 0
	j := scheduledJob{name: "sweep", spec: schedule.Every(time.Minute), fn: func(context.Context) error { runs++; return nil }}
	b.fireJob(context.Background(), j)
	b.fireJob(context.Background(), j)
	if runs != 2 {
		t.Errorf("interval job ran %d times, want 2", runs)
	}
}

func TestNextWaitCatchUp(t *testing.T) {
	ctx := context.Background()
	noop := func(context.Context) error { return nil }
	weekly := schedule.WeeklyAt(time.Sunday, 9, "UTC")
	// 2026-12-06 is a Sunday; the bot comes up 2 hours after the fire time.
	now := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	untilNext := weekly.UntilNext(now)

	t.Run("no catch-up window waits for the next period", func(t *testing.T) {
		b := newKVBot(t)
		j := scheduledJob{name: "audit", spec: weekly, fn: noop}
		if got := b.nextWait(ctx, j, now, false); got != untilNext {
			t.Errorf("wait = %v, want %v", got, untilNext)
		}
	})

	j := scheduledJob{name: "audit", spec: weekly.CatchUp(24 * time.Hour), fn: noop}

	t.Run("missed run inside the window fires right away", func(t *testing.T) {
		b := newKVBot(t)
		if got := b.nextWait(ctx, j, now, false); got != 0 {
			t.Errorf("wait = %v, want 0", got)
		}
	})
	t.Run("failed run is retried after a pause", func(t *testing.T) {
		b := newKVBot(t)
		if got := b.nextWait(ctx, j, now, true); got != catchUpRetry {
			t.Errorf("wait = %v, want %v", got, catchUpRetry)
		}
	})
	t.Run("a period that already ran owes nothing", func(t *testing.T) {
		b := newKVBot(t)
		if err := b.kv.Set(ctx, periodMarker(j, now), "1"); err != nil {
			t.Fatal(err)
		}
		if got := b.nextWait(ctx, j, now, false); got != untilNext {
			t.Errorf("wait = %v, want %v", got, untilNext)
		}
	})
	t.Run("outside the window waits for the next period", func(t *testing.T) {
		b := newKVBot(t)
		tuesday := now.AddDate(0, 0, 2)
		if got, want := b.nextWait(ctx, j, tuesday, false), weekly.UntilNext(tuesday); got != want {
			t.Errorf("wait = %v, want %v", got, want)
		}
	})
	t.Run("no KV means nothing is owed", func(t *testing.T) {
		b := &Bot{}
		if got := b.nextWait(ctx, j, now, false); got != untilNext {
			t.Errorf("wait = %v, want %v", got, untilNext)
		}
	})
}
