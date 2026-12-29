package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newCheckedApp is a small app with these files beside its go.mod.
func newCheckedApp(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files["go.mod"] = "module app\n\ngo 1.24\n"
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const (
	goodCode    = "package app\n\n// Two is 2.\nfunc Two() int { return 2 }\n"
	goodTest    = "package app\n\nimport \"testing\"\n\nfunc TestTwo(t *testing.T) {\n\tif Two() != 2 {\n\t\tt.Error(\"Two is wrong\")\n\t}\n}\n"
	unformatted = "package app\nfunc  Two() int { return 2 }\n"
)

// noisyTest has a log like an app's, and one subtest of two that fails.
const noisyTest = `package app

import (
	"fmt"
	"testing"
)

func TestAll(t *testing.T) {
	fmt.Println("log of good, before")
	t.Run("good", func(t *testing.T) { fmt.Println("log of good") })
	t.Run("bad", func(t *testing.T) {
		fmt.Println("log of bad")
		t.Error("bad is wrong")
	})
	t.Error("all is wrong\\nwith a second line")
}

func TestGood(t *testing.T) { fmt.Println("log of good, alone") }

func TestPanics(t *testing.T) { panic("nobody expected this") }
`

// These run the real go command on a real app.
func TestCheckApp(t *testing.T) {
	for name, test := range map[string]struct {
		files  map[string]string
		wrong  string   // what the error names, or "" when all is well
		prints []string // what is shown
		hides  string
	}{
		"all is well": {
			files:  map[string]string{"app.go": goodCode, "app_test.go": goodTest},
			prints: []string{"ok    format: 2 files", "ok    go vet", "ok    tests: 1 packages"},
		},
		"not formatted": {
			files:  map[string]string{"app.go": unformatted, "app_test.go": goodTest},
			wrong:  "this is wrong: format",
			prints: []string{"FAIL  format", "gofmt -w app.go", "ok    tests"},
		},
		"suspicious": {
			files: map[string]string{"app.go": goodCode, "app_test.go": goodTest,
				"lock/lock.go": "package lock\n\nimport \"sync\"\n\n// Copy copies a lock.\nfunc Copy(lock sync.Mutex) { _ = 1 }\n"},
			wrong:  "this is wrong: go vet",
			prints: []string{"ok    format", "FAIL  go vet", "passes lock by value"},
		},
		"a test fails": {
			files: map[string]string{"app.go": strings.Replace(goodCode, "return 2", "return 3", 1), "app_test.go": goodTest,
				"fine/fine.go": strings.Replace(goodCode, "app", "fine", 1), "fine/fine_test.go": strings.Replace(goodTest, "app", "fine", 1)},
			wrong:  "this is wrong: tests",
			prints: []string{"ok    go vet", "FAIL  tests", "Two is wrong"},
			hides:  "app/fine",
		},
		"one of many tests fails": {
			files: map[string]string{"app.go": goodCode, "app_test.go": noisyTest},
			wrong: "this is wrong: tests",
			prints: []string{"app TestAll/bad", "log of bad", "bad is wrong", "app TestAll\n", "all is wrong",
				"with a second line", "app TestPanics", "nobody expected this"},
			hides: "log of good",
		},
		"no tests": {
			files:  map[string]string{"app.go": goodCode},
			wrong:  "this is wrong: tests",
			prints: []string{"there are no tests"},
		},
		"it doesn't build": {
			files:  map[string]string{"app.go": "package app\n\nfunc Two() int { return two }\n", "app_test.go": goodTest},
			wrong:  "this is wrong: go vet, tests",
			prints: []string{"undefined: two"},
		},
		"not Go": {
			files:  map[string]string{"app.go": goodCode, "app_test.go": goodTest, "broken/broken.go": "package broken\n\nfunc {\n"},
			wrong:  "format",
			prints: []string{filepath.Join("broken", "broken.go") + ":3:"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := newCheckedApp(t, test.files)
			var output bytes.Buffer
			err := checkApp(root, runGoWithOutput(root), &output)
			if test.wrong == "" && err != nil {
				t.Fatalf("%v\n%s", err, output.String())
			}
			if test.wrong != "" && (err == nil || !strings.Contains(err.Error(), test.wrong)) {
				t.Errorf("got the error %v, want %q", err, test.wrong)
			}
			for _, text := range test.prints {
				if !strings.Contains(output.String(), text) {
					t.Errorf("%q was not shown in:\n%s", text, output.String())
				}
			}
			if test.hides != "" && strings.Contains(output.String(), test.hides) {
				t.Errorf("%q was shown in:\n%s", test.hides, output.String())
			}
		})
	}
}

func TestCheckFormatSkipsWhatIsNotTheApps(t *testing.T) {
	root := newCheckedApp(t, map[string]string{"app.go": goodCode, "vendor/x/x.go": unformatted, "tmp/x.go": unformatted,
		".cache/x.go": unformatted, "node_modules/x/x.go": unformatted, "testdata/x.go": unformatted})
	if summary, err := checkFormat(root); err != nil || summary != "1 files" {
		t.Errorf("got %q, %v", summary, err)
	}
}

func TestCheckShowsAnErrorWithoutOutput(t *testing.T) {
	root := newCheckedApp(t, map[string]string{"app.go": goodCode})
	var output bytes.Buffer
	silent := func(...string) (string, error) { return "", errors.New("go was not found") }
	if err := checkApp(root, silent, &output); err == nil || !strings.Contains(output.String(), "go was not found") {
		t.Errorf("got %v and %q", err, output.String())
	}
	if err := checkApp(t.TempDir(), silent, &output); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Errorf("outside an app: %v", err)
	}
}
