package commands

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"

	"github.com/spf13/cobra"
)

// CheckCmd runs everything that must be green before a change is done.
var CheckCmd = &cobra.Command{
	GroupID: groups.ProjectGroup.ID,
	Use:     "check",
	Short:   "Check the format, go vet and every test - ex. check",
	Long: `Check that every Go file is formatted, and run go vet and every test. All three
run, also when one fails, and only what is wrong is shown. Nothing is changed.

It ends with an error when something is wrong, so a script can stop there.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		return checkApp(".", runGoWithOutput("."), cmd.OutOrStdout())
	},
}

// skippedFolders have no Go code of the app's own. Folders that start with a
// dot are skipped too.
var skippedFolders = []string{"vendor", "node_modules", "testdata", "tmp"}

// check is one thing that must be green. run returns a few words about what was
// checked, or an error with everything that is wrong.
type check struct {
	name string
	run  func() (string, error)
}

// checkAnswer is what came out of a check.
type checkAnswer struct {
	summary string
	err     error
}

// runGoWithOutput is the go command in root. What it printed, errors too, is
// returned also when it fails.
func runGoWithOutput(root string) goTool {
	return func(args ...string) (string, error) {
		command := exec.Command("go", args...)
		command.Dir = root
		output, err := command.CombinedOutput()
		return strings.TrimRight(string(output), " \r\n"), err
	}
}

func checkApp(root string, run goTool, output io.Writer) error {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return errors.New("there is no go.mod here: run art check from the app's root")
	}
	checks := []check{
		{"format", func() (string, error) { return checkFormat(root) }},
		{"go vet", func() (string, error) { return checkVet(run) }},
		{"tests", func() (string, error) { return checkTests(run) }},
	}

	answers := make([]checkAnswer, len(checks))
	var running sync.WaitGroup
	for index, check := range checks {
		running.Go(func() {
			answers[index].summary, answers[index].err = check.run()
		})
	}
	running.Wait()

	var failed []string
	for index, check := range checks {
		if answer := answers[index]; answer.err != nil {
			failed = append(failed, check.name)
			fmt.Fprintf(output, "FAIL  %s\n%s\n", check.name, indent(answer.err.Error()))
		} else {
			fmt.Fprintf(output, "ok    %s: %s\n", check.name, answer.summary)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("not done yet, this is wrong: %s", strings.Join(failed, ", "))
	}
	return nil
}

func indent(text string) string {
	return "      " + strings.ReplaceAll(text, "\n", "\n      ")
}

// checkFormat does what gofmt -l does, without needing gofmt on the PATH.
func checkFormat(root string) (string, error) {
	var count int
	var unformatted, problems []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || slices.Contains(skippedFolders, name)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || filepath.Ext(name) != ".go" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		count++
		shown, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		formatted, err := format.Source(content)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%v", shown, err))
		} else if !bytes.Equal(formatted, content) {
			unformatted = append(unformatted, shown)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(unformatted) > 0 {
		problems = append(problems, "not formatted, fix with: gofmt -w "+strings.Join(unformatted, " "))
	}
	if len(problems) > 0 {
		return "", errors.New(strings.Join(problems, "\n"))
	}
	return fmt.Sprintf("%d files", count), nil
}

func checkVet(run goTool) (string, error) {
	if output, err := run("vet", "./..."); err != nil {
		return "", withOutput(err, output)
	}
	return "nothing suspicious", nil
}

func checkTests(run goTool) (string, error) {
	output, err := run("test", "-json", "./...")
	report := readTests(output)
	if err != nil {
		return "", withOutput(err, report.wrong())
	}
	if report.passed == 0 {
		return "", errors.New("there are no tests, so nothing says that the app works")
	}
	return fmt.Sprintf("%d packages", report.passed), nil
}

// withOutput is what a command printed, or its error when it printed nothing.
func withOutput(err error, output string) error {
	if output == "" {
		return err
	}
	return errors.New(output)
}
