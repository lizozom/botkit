package bot

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/lizozom/botkit/schedule"
)

type scheduledJob struct {
	name string
	spec schedule.Spec
	fn   func(context.Context) error
}

// catchUpRetry is how long a job with a catch-up window waits before trying
// again after a failed run.
const catchUpRetry = 15 * time.Minute

// OnSchedule registers a named timed job. Register as many as needed; each runs
// on its own goroutine, started once the bot first connects. Guarantees:
// sequential per job (a run never overlaps its own next tick), jittered +
// staggered starts, and — for the wall-clock kinds (HourlyAt, DailyAt,
// WeeklyAt) — fires at most once per period even across restarts (via the KV
// marker). A spec with CatchUp also makes up a run that was missed or failed.
func (b *Bot) OnSchedule(name string, spec schedule.Spec, fn func(context.Context) error) {
	b.jobs = append(b.jobs, scheduledJob{name: name, spec: spec, fn: fn})
}

// startJobs launches every registered job. Called once, on first connect.
func (b *Bot) startJobs(ctx context.Context) {
	for i, j := range b.jobs {
		// Stagger starts so N jobs don't fire in one burst at boot.
		stagger := time.Duration(i)*5*time.Second + time.Duration(rand.Int64N(5000))*time.Millisecond
		go b.runJob(ctx, j, stagger)
	}
}

func (b *Bot) runJob(ctx context.Context, j scheduledJob, stagger time.Duration) {
	if !sleepCtx(ctx, stagger) {
		return
	}
	failed := false
	for {
		if !sleepCtx(ctx, b.nextWait(ctx, j, time.Now(), failed)) {
			return
		}
		failed = !b.fireJob(ctx, j)
	}
}

// nextWait is how long a job sleeps before its next run: normally until the
// spec's next fire time. A job that owes a catch-up run goes right away — or,
// when its last run just failed, after catchUpRetry.
func (b *Bot) nextWait(ctx context.Context, j scheduledJob, now time.Time, lastFailed bool) time.Duration {
	wait := j.spec.UntilNext(now)
	if !b.owesCatchUp(ctx, j, now) {
		return wait
	}
	if !lastFailed {
		return 0
	}
	if catchUpRetry < wait {
		return catchUpRetry
	}
	return wait
}

// owesCatchUp reports whether the job's latest fire time passed without a
// successful run and is still inside the spec's catch-up window. Without a KV
// there is no record of what ran, so nothing is ever owed.
func (b *Bot) owesCatchUp(ctx context.Context, j scheduledJob, now time.Time) bool {
	window := j.spec.CatchUpWindow()
	if window <= 0 || b.kv == nil || now.Sub(j.spec.Prev(now)) > window {
		return false
	}
	_, done, err := b.kv.Get(ctx, periodMarker(j, now))
	return err == nil && !done
}

func periodMarker(j scheduledJob, now time.Time) string {
	return "sched:" + j.name + ":" + j.spec.PeriodKey(now)
}

// fireJob runs a job once and reports whether it succeeded (or had already run
// this period). Because runJob is a sequential loop (fire, then wait for the
// next tick), a slow run can never overlap the next one. Wall-clock jobs are
// guarded by a per-period KV marker so a restart doesn't re-fire.
func (b *Bot) fireJob(ctx context.Context, j scheduledJob) bool {
	var marker string
	if j.spec.IsWallClock() && b.kv != nil {
		marker = periodMarker(j, time.Now())
		if _, done, _ := b.kv.Get(ctx, marker); done {
			return true // already fired this period
		}
	}
	if err := j.fn(ctx); err != nil {
		slog.Error("botkit: scheduled job error",
			slog.String("job", j.name), slog.String("err", err.Error()))
		return false // don't mark done on failure — let it retry
	}
	if marker != "" {
		_ = b.kv.Set(ctx, marker, "1")
	}
	return true
}

// sleepCtx waits d, returning true if it elapsed and false if ctx was cancelled.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
