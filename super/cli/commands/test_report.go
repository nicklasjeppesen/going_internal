package commands

import (
	"encoding/json"
	"strings"
)

// testEvent is a line of go test -json (go doc test2json).
type testEvent struct {
	Action, Package, Test, Output string
	FailedBuild                   string
}

// testName is a test in a package. The package itself has no test.
type testName struct{ pkg, test string }

// testReport is what go test told, sorted by the test it is about, so an app's
// log from the tests that passed can be left out.
type testReport struct {
	passed int // packages
	loose  []string
	lines  map[testName][]string
	failed []testName
}

// frames start the lines go test writes around a test's own output.
var frames = []string{"=== ", "--- ", "PASS", "FAIL", "ok  \t", "exit status "}

func readTests(output string) testReport {
	report := testReport{lines: map[testName][]string{}}
	for line := range strings.Lines(output) {
		var event testEvent
		if json.Unmarshal([]byte(line), &event) != nil {
			report.loose = append(report.loose, strings.TrimRight(line, "\r\n"))
			continue
		}
		name := testName{event.Package, event.Test}
		text := strings.TrimRight(event.Output, "\r\n")
		switch event.Action {
		case "build-output":
			report.loose = append(report.loose, text)
		case "output":
			if !isFrame(text) {
				report.lines[name] = append(report.lines[name], text)
			}
		case "pass":
			if event.Test == "" {
				report.passed++
			}
		case "fail":
			if event.FailedBuild == "" { // or the reason is in build-output
				report.failed = append(report.failed, name)
			}
		}
	}
	return report
}

func isFrame(line string) bool {
	line = strings.TrimLeft(line, " ")
	for _, frame := range frames {
		if strings.HasPrefix(line, frame) {
			return true
		}
	}
	return line == ""
}

// wrong is what is needed to fix the tests: what doesn't build, and the output
// of each test that failed. A test (or a package) with a failed test inside it
// only shows its own errors, not the log of the others.
func (report testReport) wrong() string {
	shown := append([]string(nil), report.loose...)
	for _, name := range report.failed {
		lines := report.lines[name]
		if report.failedInside(name) {
			lines = errorLines(lines)
		}
		if len(lines) == 0 {
			continue
		}
		shown = append(shown, strings.TrimSpace(name.pkg+" "+name.test))
		for _, line := range lines {
			shown = append(shown, "  "+line)
		}
	}
	return strings.Join(shown, "\n")
}

func (report testReport) failedInside(name testName) bool {
	for _, other := range report.failed {
		if other.pkg == name.pkg && other != name && (name.test == "" || strings.HasPrefix(other.test, name.test+"/")) {
			return true
		}
	}
	return false
}

// errorLines are the lines from t.Error and the like, with the lines that
// belong to them.
func errorLines(lines []string) []string {
	var errors []string
	inError := false
	for _, line := range lines {
		file, _, found := strings.Cut(strings.TrimLeft(line, " "), ":")
		if found && strings.HasSuffix(file, "_test.go") {
			inError = true
		} else if !strings.HasPrefix(line, "        ") {
			inError = false
		}
		if inError {
			errors = append(errors, line)
		}
	}
	return errors
}
