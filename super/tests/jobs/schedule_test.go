package jobs

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/jobs"
)

func copenhagen(t *testing.T) *time.Location {
	location, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func TestNext(t *testing.T) {
	location := copenhagen(t)
	for name, test := range map[string]struct {
		schedule ClockTime
		after    string
		want     []string // the following times
	}{
		"later today":     {Daily("03:00"), "2026-12-28 01:00", []string{"2026-12-28 03:00", "2026-12-29 03:00"}},
		"at the time":     {Daily("03:00"), "2026-12-28 03:00", []string{"2026-12-29 03:00"}},
		"new year":        {Daily("03:30"), "2026-12-31 04:00", []string{"2027-01-01 03:30"}},
		"midnight":        {Daily("00:00"), "2026-12-28 23:59", []string{"2026-12-29 00:00", "2026-12-30 00:00"}},
		"same weekday":    {Weekly(time.Monday, "07:15"), "2026-12-28 07:00", []string{"2026-12-28 07:15", "2027-01-04 07:15"}},
		"next weekday":    {Weekly(time.Sunday, "07:15"), "2026-12-28 07:00", []string{"2027-01-03 07:15"}},
		"monthly":         {Monthly(1, "06:00"), "2026-12-28 07:00", []string{"2027-01-01 06:00", "2027-02-01 06:00"}},
		"last of a month": {Monthly(31, "06:00"), "2027-01-31 07:00", []string{"2027-02-28 06:00", "2027-03-31 06:00", "2027-04-30 06:00"}},
		"leap year":       {Monthly(30, "06:00"), "2028-02-01 07:00", []string{"2028-02-29 06:00", "2028-03-30 06:00"}},
		// The clocks go from 02:00 to 03:00, and from 03:00 back to 02:00.
		"to summer time": {Daily("03:00"), "2027-03-27 04:00", []string{"2027-03-28 03:00", "2027-03-29 03:00"}},
		"to winter time": {Daily("03:00"), "2027-10-30 04:00", []string{"2027-10-31 03:00", "2027-11-01 03:00"}},
	} {
		next, err := time.ParseInLocation("2006-01-02 15:04", test.after, location)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range test.want {
			next = test.schedule.In(location).Next(next)
			if got := next.Format("2006-01-02 15:04"); got != want {
				t.Errorf("%s: next = %s, want %s", name, got, want)
				break
			}
		}
	}
}

// 02:30 is skipped or happens twice when the clocks change. The job still runs
// once on that day.
func TestOnceADayWhenTheClocksChange(t *testing.T) {
	location := copenhagen(t)
	for _, start := range []time.Time{time.Date(2027, 3, 26, 12, 0, 0, 0, location), time.Date(2027, 10, 29, 12, 0, 0, 0, location)} {
		days := map[int]int{}
		next := start
		for range 4 {
			next = Daily("02:30").In(location).Next(next)
			days[next.YearDay()]++
		}
		if len(days) != 4 {
			t.Errorf("from %s: days = %v, want 4 different ones", start, days)
		}
	}
}

func TestInUsesTheTimeZone(t *testing.T) {
	after := time.Date(2026, 7, 1, 0, 30, 0, 0, time.UTC) // 02:30 in Copenhagen
	if got := Daily("03:00").In(copenhagen(t)).Next(after).UTC(); !got.Equal(time.Date(2026, 7, 1, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("next = %s", got)
	}
}

func TestATimeThatIsNotOnePanics(t *testing.T) {
	for name, make := range map[string]func(){
		"25:00":  func() { Daily("25:00") },
		"3":      func() { Daily("3") },
		"empty":  func() { Weekly(time.Monday, "") },
		"day 0":  func() { Monthly(0, "03:00") },
		"day 32": func() { Monthly(32, "03:00") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: want a panic", name)
				}
			}()
			make()
		}()
	}
}

// soon is a Schedule that runs a number of times, shortly after each other.
type soon struct{ left atomic.Int32 }

func (schedule *soon) Next(after time.Time) time.Time {
	if schedule.left.Add(-1) < 0 {
		return time.Time{}
	}
	return after.Add(shortInterval)
}

func TestJobRunsAtTheTimesOfItsSchedule(t *testing.T) {
	scheduler := New()
	defer scheduler.Stop()
	schedule := &soon{}
	schedule.left.Store(3)
	var runs atomic.Int32
	if err := scheduler.CreateJob(Job{Title: "times", At: schedule, Runner: func(Job) { runs.Add(1) }}); err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 2*time.Second, func() bool { return runs.Load() == 3 }) {
		t.Fatalf("runs = %d, want 3", runs.Load())
	}
	time.Sleep(3 * shortInterval)
	if runs.Load() != 3 {
		t.Errorf("runs = %d after the last time", runs.Load())
	}
}

func TestStopDoesNotWaitForTheNextTime(t *testing.T) {
	scheduler := New()
	if err := scheduler.CreateJob(Job{Title: "night", At: Daily("03:00"), Runner: func(Job) {}}); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { scheduler.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop waits for the job's next time")
	}
}

func TestJobsThatCannotRunAreErrors(t *testing.T) {
	scheduler := New()
	defer scheduler.Stop()
	runner := func(Job) {}
	for name, job := range map[string]Job{
		"no time":           {Runner: runner},
		"negative interval": {Interval: -1, Runner: runner},
		"both":              {Interval: time.Hour, At: Daily("03:00"), Runner: runner},
		"no runner":         {Interval: time.Hour},
	} {
		if err := scheduler.CreateJob(job); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// lockedBuffer can be written from the job and read by the test.
type lockedBuffer struct {
	sync.Mutex
	bytes.Buffer
}

func (buffer *lockedBuffer) Write(line []byte) (int, error) {
	buffer.Lock()
	defer buffer.Unlock()
	return buffer.Buffer.Write(line)
}

func (buffer *lockedBuffer) text() string {
	buffer.Lock()
	defer buffer.Unlock()
	return buffer.Buffer.String()
}

func TestPanicInAJobIsLoggedAndTheJobRunsAgain(t *testing.T) {
	logged := &lockedBuffer{}
	before := slog.Default()
	defer slog.SetDefault(before)
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))

	scheduler := New()
	var runs atomic.Int32
	err := scheduler.CreateJob(Job{Title: "broken", Interval: shortInterval, Runner: func(Job) {
		runs.Add(1)
		panic("boom")
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 2*time.Second, func() bool { return runs.Load() >= 2 }) {
		t.Errorf("runs = %d, want the job to run again", runs.Load())
	}
	scheduler.Stop()
	if got := logged.text(); !strings.Contains(got, "job=broken") || !strings.Contains(got, "error=boom") || !strings.Contains(got, "schedule_test.go") {
		t.Errorf("logged = %s", got)
	}
}
