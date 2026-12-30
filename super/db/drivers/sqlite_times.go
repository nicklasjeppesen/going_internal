package drivers

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// The SQLite driver reads a TIMESTAMP by trying one format after the other, and
// every miss makes an error. Each row of every model has created_at and
// updated_at, so those two are read as the text they are, and made into times
// here. A + in front of a column does that: SQLite then gives the value without
// the type its column is declared with. Sorting by the column still uses its index.

// systemColumns are the last columns of every model's query.
var systemColumns = []string{"id", "created_at", "updated_at"}

func endsWithSystemColumns(columns []string) bool {
	return len(columns) >= 3 && slices.Equal(columns[len(columns)-3:], systemColumns)
}

func timesAsText(columns []string) []string {
	columns = slices.Clone(columns)
	columns[len(columns)-2], columns[len(columns)-1] = "+created_at", "+updated_at"
	return columns
}

// otherTimes are the tables where a time was something else than a text that
// can be read, such as a number. They are left to the driver.
var otherTimes sync.Map // sqliteQuery with the table as sql → struct{}

// readSystemTimes makes the last two of a row's values into times. It is false
// when one of them isn't a time as text.
func (parent *SQLite) readSystemTimes(values []any) bool {
	for _, value := range values[len(values)-2:] {
		read := value.(*any)
		switch text := (*read).(type) {
		case nil:
		case string:
			moment, ok := quickTime(text)
			if !ok {
				var err error
				if moment, err = parent.ParseTime_(text); err != nil {
					return false
				}
			}
			*read = moment
		default:
			return false
		}
	}
	return true
}

// quickTime reads the two ways a time in UTC is written: "2006-01-02 15:04:05"
// by CURRENT_TIMESTAMP, and with a fraction and "+00:00" after it by Going.
func quickTime(text string) (moment time.Time, ok bool) {
	text = strings.TrimSuffix(text, "+00:00")
	if len(text) < 19 || text[4] != '-' || text[7] != '-' || text[10] != ' ' || text[13] != ':' || text[16] != ':' {
		return moment, false
	}
	year, month, day := digits(text[:4]), digits(text[5:7]), digits(text[8:10])
	hour, minute, second := digits(text[11:13]), digits(text[14:16]), digits(text[17:19])
	nanoseconds := 0
	if fraction := text[19:]; fraction != "" {
		if fraction[0] != '.' || len(fraction) < 2 || len(fraction) > 10 {
			return moment, false
		}
		nanoseconds = digits(fraction[1:])
		for range 10 - len(fraction) {
			nanoseconds *= 10
		}
	}
	if year < 0 || month < 1 || month > 12 || day < 1 || hour < 0 || hour > 23 || minute < 0 || minute > 59 ||
		second < 0 || second > 59 || nanoseconds < 0 {
		return moment, false
	}
	moment = time.Date(year, time.Month(month), day, hour, minute, second, nanoseconds, time.UTC)
	return moment, moment.Day() == day // the 31st of a shorter month is in the next one
}

// digits is the number text is, or a negative number when it isn't one.
func digits(text string) int {
	number := 0
	for index := range len(text) {
		if text[index] < '0' || text[index] > '9' {
			return -1
		}
		number = number*10 + int(text[index]-'0')
	}
	return number
}
