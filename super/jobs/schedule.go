package jobs

import (
	"fmt"
	"time"
)

// Schedule is when a job runs. Next is the first time after after, or the zero
// time when there is none. A cron expression from github.com/robfig/cron
// (cron.ParseStandard) is a Schedule too.
type Schedule interface {
	Next(after time.Time) time.Time
}

// ClockTime is a Schedule that runs at a time of day: see Daily, Weekly and
// Monthly.
type ClockTime struct {
	hour, minute int
	location     *time.Location
	runsOn       func(year int, month time.Month, day int) bool
}

// Daily runs every day at clock, such as "03:00".
//
// The time is the server's local time. Servers often run in UTC, so choose the
// time zone with In:
//
//	jobs.Daily("03:00").In(copenhagen)
//
// The job runs once a day also when the clocks change. A clock that isn't a
// time panics when the app starts.
func Daily(clock string) ClockTime {
	return at(clock, func(int, time.Month, int) bool { return true })
}

// Weekly runs every week on weekday at clock. See Daily for the time zone.
func Weekly(weekday time.Weekday, clock string) ClockTime {
	return at(clock, func(year int, month time.Month, day int) bool {
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Weekday() == weekday
	})
}

// Monthly runs every month on day at clock. In a month that is too short it
// runs on the last day, so 31 is always the last one. See Daily for the time
// zone.
func Monthly(day int, clock string) ClockTime {
	if day < 1 || day > 31 {
		panic(fmt.Sprintf("jobs: Monthly: %d is not a day of the month", day))
	}
	return at(clock, func(year int, month time.Month, today int) bool {
		lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		return today == min(day, lastDay)
	})
}

func at(clock string, runsOn func(int, time.Month, int) bool) ClockTime {
	parsed, err := time.Parse("15:04", clock)
	if err != nil {
		panic(fmt.Sprintf("jobs: %q is not a time of day, write it as \"03:00\"", clock))
	}
	return ClockTime{hour: parsed.Hour(), minute: parsed.Minute(), location: time.Local, runsOn: runsOn}
}

// In is the same time of day in location.
func (clock ClockTime) In(location *time.Location) ClockTime {
	clock.location = location
	return clock
}

// Next is the first time after after that the clock shows.
func (clock ClockTime) Next(after time.Time) time.Time {
	year, month, day := after.In(clock.location).Date()
	for offset := 0; ; offset++ {
		date := time.Date(year, month, day+offset, 0, 0, 0, 0, time.UTC)
		if !clock.runsOn(date.Date()) {
			continue
		}
		next := time.Date(date.Year(), date.Month(), date.Day(), clock.hour, clock.minute, 0, 0, clock.location)
		if next.After(after) {
			return next
		}
	}
}
