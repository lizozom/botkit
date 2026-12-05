// Package schedule describes when a bot's timed jobs (OnSchedule) fire. It is
// pure timing math — the run loop, overlap guard, connected-gating, and
// once-per-period idempotency live in package bot. See ../SPEC.md §6.2.
//
// Interval kinds count from each start of the process:
//   - Every(d)              — fixed interval.
//   - EveryJittered(d, j)   — interval ± up-to-j random jitter (avoids
//     machine-regular timing; part of the anti-abuse posture).
//
// Wall-clock kinds fire at a time on the clock, so a restart can't push them
// back. Combined with bot's KV marker, each fires once per period even across
// restarts:
//   - HourlyAt(minute)             — once per hour at :minute.
//   - DailyAt(hour, tz)            — once per calendar day at hour:00 in tz.
//   - WeeklyAt(weekday, hour, tz)  — once per week on weekday at hour:00 in tz.
//
// A wall-clock spec can also make up a run it missed — see Spec.CatchUp.
package schedule

import (
	"math/rand/v2"
	"time"
)

type kind int

const (
	kindInterval kind = iota
	kindDaily
	kindHourly
	kindWeekly
)

// Spec is an opaque schedule. Build one with Every / EveryJittered / HourlyAt /
// DailyAt / WeeklyAt.
type Spec struct {
	kind    kind
	every   time.Duration
	jitter  time.Duration
	minute  int
	hour    int
	weekday time.Weekday
	loc     *time.Location
	catchUp time.Duration
}

// Every fires on a fixed interval.
func Every(d time.Duration) Spec { return Spec{kind: kindInterval, every: d} }

// EveryJittered fires every d, ± a random amount up to jitter.
func EveryJittered(d, jitter time.Duration) Spec {
	return Spec{kind: kindInterval, every: d, jitter: jitter}
}

// HourlyAt fires once per hour at the given minute (0-59; out-of-range values
// are clamped) on the machine's clock.
func HourlyAt(minute int) Spec {
	return Spec{kind: kindHourly, minute: clamp(minute, 0, 59), loc: time.Local}
}

// DailyAt fires once per day at hour:00 in the named IANA timezone (e.g.
// "Asia/Jerusalem"). An unknown tz falls back to UTC.
func DailyAt(hour int, tz string) Spec {
	return Spec{kind: kindDaily, hour: clamp(hour, 0, 23), loc: loadLoc(tz)}
}

// WeeklyAt fires once per week, on weekday at hour:00 in the named IANA
// timezone. An unknown tz falls back to UTC; an out-of-range weekday falls
// back to Sunday.
func WeeklyAt(weekday time.Weekday, hour int, tz string) Spec {
	if weekday < time.Sunday || weekday > time.Saturday {
		weekday = time.Sunday
	}
	return Spec{kind: kindWeekly, weekday: weekday, hour: clamp(hour, 0, 23), loc: loadLoc(tz)}
}

// CatchUp returns a copy of a wall-clock spec that makes up a missed run: if
// the bot was offline at the fire time, or the run failed, the job still runs
// as long as no more than window has passed since that fire time. A failed run
// is retried inside the window. Without CatchUp a missed run waits for the
// next period. It needs the bot's KV marker, and does nothing on interval
// specs.
//
// A job that has never run is also "missed": with CatchUp it runs as soon as
// the bot first connects, if the last fire time is inside the window.
func (s Spec) CatchUp(window time.Duration) Spec {
	if s.kind != kindInterval && window > 0 {
		s.catchUp = window
	}
	return s
}

// CatchUpWindow is the window set by CatchUp (0 = no catch-up).
func (s Spec) CatchUpWindow() time.Duration { return s.catchUp }

// UntilNext returns the delay from now until the next fire.
func (s Spec) UntilNext(now time.Time) time.Duration {
	if s.kind != kindInterval {
		return s.step(s.Prev(now)).Sub(now)
	}
	d := s.every
	if s.jitter > 0 {
		// uniform in [-jitter, +jitter]
		d += time.Duration(rand.Int64N(int64(2*s.jitter)+1)) - s.jitter
	}
	if d < 0 {
		d = 0
	}
	return d
}

// Prev returns the latest scheduled fire time at or before t, for a wall-clock
// spec. For an interval spec it returns the zero time.
func (s Spec) Prev(t time.Time) time.Time {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	n := t.In(loc)
	switch s.kind {
	case kindHourly:
		p := time.Date(n.Year(), n.Month(), n.Day(), n.Hour(), s.minute, 0, 0, loc)
		if p.After(n) {
			p = p.Add(-time.Hour)
		}
		return p
	case kindDaily:
		p := time.Date(n.Year(), n.Month(), n.Day(), s.hour, 0, 0, 0, loc)
		if p.After(n) {
			p = p.AddDate(0, 0, -1)
		}
		return p
	case kindWeekly:
		back := (int(n.Weekday()) - int(s.weekday) + 7) % 7
		p := time.Date(n.Year(), n.Month(), n.Day()-back, s.hour, 0, 0, 0, loc)
		if p.After(n) {
			p = p.AddDate(0, 0, -7)
		}
		return p
	}
	return time.Time{}
}

// step moves a fire time one period forward. Days are added on the calendar,
// so the hour on the clock survives a daylight-saving change.
func (s Spec) step(p time.Time) time.Time {
	switch s.kind {
	case kindHourly:
		return p.Add(time.Hour)
	case kindWeekly:
		return p.AddDate(0, 0, 7)
	}
	return p.AddDate(0, 0, 1)
}

// IsWallClock reports whether this spec fires at a time on the clock (hourly,
// daily, weekly) rather than on an interval — these need idempotency.
func (s Spec) IsWallClock() bool { return s.kind != kindInterval }

// PeriodKey is the idempotency key of the period t falls in: the fire time
// that opened it. Two moments share a key exactly when no fire time lies
// between them. It is "YYYY-MM-DD" in the spec's tz for daily and weekly
// specs, "YYYY-MM-DDTHH:MMZ" (UTC) for hourly ones, and "" for interval specs.
func (s Spec) PeriodKey(t time.Time) string {
	switch s.kind {
	case kindInterval:
		return ""
	case kindHourly:
		return s.Prev(t).UTC().Format("2006-01-02T15:04Z")
	}
	return s.Prev(t).Format("2006-01-02")
}

// IsDaily reports whether this is a once-per-day schedule.
func (s Spec) IsDaily() bool { return s.kind == kindDaily }

// DateKey is the calendar date of t ("YYYY-MM-DD" in the spec's tz).
//
// Deprecated: use PeriodKey, which works for every wall-clock kind.
func (s Spec) DateKey(t time.Time) string {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02")
}

// interval bounds, exported for tests.
func (s Spec) intervalBounds() (min, max time.Duration) {
	return s.every - s.jitter, s.every + s.jitter
}

func loadLoc(tz string) *time.Location {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
