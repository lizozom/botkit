package schedule

import (
	"testing"
	"time"
)

func TestEvery(t *testing.T) {
	s := Every(5 * time.Minute)
	if got := s.UntilNext(time.Now()); got != 5*time.Minute {
		t.Errorf("Every UntilNext = %v, want 5m", got)
	}
	if s.IsDaily() {
		t.Error("Every is not daily")
	}
}

func TestEveryJitteredWithinBounds(t *testing.T) {
	s := EveryJittered(5*time.Minute, 2*time.Minute)
	min, max := s.intervalBounds()
	for i := 0; i < 200; i++ {
		d := s.UntilNext(time.Now())
		if d < min || d > max {
			t.Fatalf("jittered delay %v out of [%v,%v]", d, min, max)
		}
	}
}

func TestDailyAtToday(t *testing.T) {
	s := DailyAt(9, "Asia/Jerusalem")
	if !s.IsDaily() {
		t.Fatal("DailyAt should be daily")
	}
	// 07:00 local → next fire is 09:00 today (2h away).
	now := time.Date(2026, 7, 13, 7, 0, 0, 0, s.loc)
	if got := s.UntilNext(now); got != 2*time.Hour {
		t.Errorf("UntilNext at 07:00 = %v, want 2h", got)
	}
}

func TestDailyAtRollsToTomorrow(t *testing.T) {
	s := DailyAt(9, "Asia/Jerusalem")
	// 10:00 local, past 09:00 → next is 09:00 tomorrow (23h away).
	now := time.Date(2026, 7, 13, 10, 0, 0, 0, s.loc)
	if got := s.UntilNext(now); got != 23*time.Hour {
		t.Errorf("UntilNext at 10:00 = %v, want 23h", got)
	}
}

func TestDailyAtExactHourRolls(t *testing.T) {
	s := DailyAt(9, "UTC")
	now := time.Date(2026, 7, 13, 9, 0, 0, 0, time.UTC)
	// exactly 09:00 → not After → rolls to tomorrow (24h), never fires twice.
	if got := s.UntilNext(now); got != 24*time.Hour {
		t.Errorf("UntilNext at exactly 09:00 = %v, want 24h", got)
	}
}

func TestDateKey(t *testing.T) {
	s := DailyAt(9, "UTC")
	got := s.DateKey(time.Date(2026, 7, 13, 23, 30, 0, 0, time.UTC))
	if got != "2026-07-13" {
		t.Errorf("DateKey = %q, want 2026-07-13", got)
	}
}

func TestDailyAtBadTZFallsBackUTC(t *testing.T) {
	s := DailyAt(9, "Not/AZone")
	if s.loc != time.UTC {
		t.Errorf("bad tz should fall back to UTC, got %v", s.loc)
	}
}

func TestWeeklyAt(t *testing.T) {
	s := WeeklyAt(time.Sunday, 9, "Asia/Jerusalem")
	if !s.IsWallClock() || s.IsDaily() {
		t.Fatal("WeeklyAt should be wall-clock and not daily")
	}
	// 2026-12-06 is a Sunday.
	for _, tc := range []struct {
		name string
		now  time.Time
		want time.Duration
		key  string
	}{
		{"sunday before the hour", time.Date(2026, 12, 6, 7, 0, 0, 0, s.loc), 2 * time.Hour, "2026-11-29"},
		{"sunday exactly at the hour", time.Date(2026, 12, 6, 9, 0, 0, 0, s.loc), 7 * 24 * time.Hour, "2026-12-06"},
		{"sunday after the hour", time.Date(2026, 12, 6, 10, 0, 0, 0, s.loc), 7*24*time.Hour - time.Hour, "2026-12-06"},
		{"wednesday", time.Date(2026, 12, 9, 9, 0, 0, 0, s.loc), 4 * 24 * time.Hour, "2026-12-06"},
		{"saturday", time.Date(2026, 12, 12, 21, 0, 0, 0, s.loc), 12 * time.Hour, "2026-12-06"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.UntilNext(tc.now); got != tc.want {
				t.Errorf("UntilNext = %v, want %v", got, tc.want)
			}
			if got := s.PeriodKey(tc.now); got != tc.key {
				t.Errorf("PeriodKey = %q, want %q", got, tc.key)
			}
		})
	}
}

// Across a daylight-saving change the job keeps its hour on the clock, so the
// gap between two fires is not a whole number of days.
func TestWeeklyAtKeepsClockHourAcrossDST(t *testing.T) {
	s := WeeklyAt(time.Sunday, 9, "Asia/Jerusalem")
	// Israel moves the clock forward on Friday 2026-03-27.
	now := time.Date(2026, 3, 22, 9, 0, 0, 0, s.loc)
	if got, want := s.UntilNext(now), 7*24*time.Hour-time.Hour; got != want {
		t.Errorf("UntilNext across spring-forward = %v, want %v", got, want)
	}
}

func TestWeeklyAtBadInputFallsBack(t *testing.T) {
	s := WeeklyAt(time.Weekday(9), 30, "Not/AZone")
	if s.weekday != time.Sunday || s.hour != 23 || s.loc != time.UTC {
		t.Errorf("got weekday=%v hour=%d loc=%v, want Sunday 23 UTC", s.weekday, s.hour, s.loc)
	}
}

func TestHourlyAt(t *testing.T) {
	s := HourlyAt(15)
	if !s.IsWallClock() {
		t.Fatal("HourlyAt should be wall-clock")
	}
	for _, tc := range []struct {
		name string
		now  time.Time
		want time.Duration
		key  string
	}{
		{"before the minute", time.Date(2026, 7, 13, 10, 5, 0, 0, time.UTC), 10 * time.Minute, "2026-07-13T09:15Z"},
		{"exactly at the minute", time.Date(2026, 7, 13, 10, 15, 0, 0, time.UTC), time.Hour, "2026-07-13T10:15Z"},
		{"after the minute", time.Date(2026, 7, 13, 10, 40, 0, 0, time.UTC), 35 * time.Minute, "2026-07-13T10:15Z"},
		{"rolls over midnight", time.Date(2026, 7, 13, 23, 50, 0, 0, time.UTC), 25 * time.Minute, "2026-07-13T23:15Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.loc = time.UTC // the machine's zone in production; pinned here
			if got := s.UntilNext(tc.now); got != tc.want {
				t.Errorf("UntilNext = %v, want %v", got, tc.want)
			}
			if got := s.PeriodKey(tc.now); got != tc.key {
				t.Errorf("PeriodKey = %q, want %q", got, tc.key)
			}
		})
	}
	if got := HourlyAt(75).minute; got != 59 {
		t.Errorf("minute 75 should clamp to 59, got %d", got)
	}
}

// At the moment a daily job fires, its period key is that day's date — the
// same marker older versions wrote, so an upgrade can't re-fire today's run.
func TestDailyPeriodKey(t *testing.T) {
	s := DailyAt(9, "UTC")
	if got := s.PeriodKey(time.Date(2026, 7, 13, 9, 0, 1, 0, time.UTC)); got != "2026-07-13" {
		t.Errorf("after the hour: PeriodKey = %q, want 2026-07-13", got)
	}
	if got := s.PeriodKey(time.Date(2026, 7, 13, 8, 0, 0, 0, time.UTC)); got != "2026-07-12" {
		t.Errorf("before the hour: PeriodKey = %q, want 2026-07-12 (yesterday's run)", got)
	}
	if got := Every(time.Minute).PeriodKey(time.Now()); got != "" {
		t.Errorf("interval spec: PeriodKey = %q, want empty", got)
	}
}

func TestCatchUp(t *testing.T) {
	if got := DailyAt(9, "UTC").CatchUpWindow(); got != 0 {
		t.Errorf("default catch-up window = %v, want 0", got)
	}
	if got := DailyAt(9, "UTC").CatchUp(6 * time.Hour).CatchUpWindow(); got != 6*time.Hour {
		t.Errorf("catch-up window = %v, want 6h", got)
	}
	if got := Every(time.Hour).CatchUp(time.Hour).CatchUpWindow(); got != 0 {
		t.Errorf("interval specs have no catch-up, got %v", got)
	}
}
