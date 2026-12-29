package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"

	"github.com/spf13/cobra"
)

const (
	goingModule = "github.com/nicklasjeppesen/going_internal"
	// artPackage is where an app has its art, under its root.
	artPackage = "./cmd/cli/art"
)

// goTool runs the go command and returns what it printed.
type goTool func(args ...string) (string, error)

// UpdateCmd updates Going in the app and installs art again.
var UpdateCmd = &cobra.Command{
	GroupID: groups.ProjectGroup.ID,
	Use:     "update [version]",
	Short:   "Update Going, art and the general skills - ex. update or update v0.1.24",
	Long: `Update Going in the app's go.mod, to the newest version or the one given, and
install art again, so it has that version's commands. An app that has the
general skills gets those of that version too, as with skills:update. One that was
changed in the app is never replaced here.

The app itself runs on the new version too, so build and test it afterwards. The
app's own files are not changed, apart from go.mod and go.sum.`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		version := "upgrade" // the newest, but never older than the one in go.mod
		if len(args) == 1 {
			version = args[0]
		}
		return updateArt(".", version, runGo(".", cmd.ErrOrStderr()), cmd.OutOrStdout())
	},
}

// runGo is the real go command, run in root. Its progress and errors go to
// messages.
func runGo(root string, messages io.Writer) goTool {
	return func(args ...string) (string, error) {
		var output bytes.Buffer
		command := exec.Command("go", args...)
		command.Dir, command.Stdout, command.Stderr = root, &output, messages
		if err := command.Run(); err != nil {
			return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
		}
		return strings.TrimRight(output.String(), " \r\n"), nil
	}
}

func updateArt(root, version string, run goTool, output io.Writer) (err error) {
	for _, needed := range []string{"go.mod", artPackage} {
		if _, err := os.Stat(filepath.Join(root, needed)); err != nil {
			return fmt.Errorf("there is no %s here: run art update from the app's root", needed)
		}
	}

	replaced, err := run("list", "-m", "-f", "{{if .Replace}}{{.Replace.Path}}{{end}}", goingModule)
	if err != nil {
		return err
	}
	if replaced != "" {
		return fmt.Errorf("go.mod replaces Going with %s, so another version would not be used: remove the replace first", replaced)
	}
	before, err := goingVersion(run)
	if err != nil {
		return err
	}

	restore, err := keepFiles(filepath.Join(root, "go.mod"), filepath.Join(root, "go.sum"))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, restore())
		}
	}()

	for _, args := range [][]string{
		{"get", goingModule + "@" + version},
		{"mod", "tidy"},
		{"install", artPackage},
	} {
		if _, err := run(args...); err != nil {
			return fmt.Errorf("art was not updated, and go.mod is as before: %w", err)
		}
	}

	after, err := goingVersion(run)
	if err != nil {
		return err
	}
	if after == before {
		fmt.Fprintf(output, "Going is still %s, and art is installed again from this app.\n", after)
	} else {
		fmt.Fprintf(output, "Going and art went from %s to %s.\n", before, after)
		fmt.Fprintln(output, "The app runs on the new version too: check it with go build ./... and go test ./..., and commit go.mod and go.sum.")
	}
	updateSkillsToo(root, run, output)
	return nil
}

// updateSkillsToo gives an app that has skills those of the version it has just
// got. Going is updated by now and stays so: what goes wrong here is only told.
func updateSkillsToo(root string, run goTool, output io.Writer) {
	version, folder, err := goingFolder(run)
	if err != nil {
		fmt.Fprintf(output, "The skills were not updated: %v\n", err)
		return
	}
	skills, err := os.ReadDir(filepath.Join(folder, goingSkills))
	if err != nil {
		return // a version from before the skills came with Going
	}
	inApp := func(skill os.DirEntry) bool {
		_, err := os.Stat(appSkill(root, skill.Name()))
		return err == nil
	}
	if !slices.ContainsFunc(skills, inApp) {
		fmt.Fprintf(output, "Going %s comes with skills for coding agents: art skills:update puts them in the app.\n", version)
		return
	}
	// The art that runs now is the old one, so the new one does it.
	answer, err := run("run", artPackage, SkillsUpdateCmd.Name())
	if err != nil {
		fmt.Fprintln(output, "Going is updated, but the general skills are not: see why above, and run art skills:update afterwards.")
		return
	}
	fmt.Fprintln(output, answer)
}

func goingVersion(run goTool) (string, error) {
	return run("list", "-m", "-f", "{{.Version}}", goingModule)
}

// keepFiles remembers the files and returns a function that puts them back. A
// file that isn't there is removed again.
func keepFiles(paths ...string) (restore func() error, err error) {
	contents := map[string][]byte{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			contents[path] = content
		}
	}
	return func() error {
		var failed error
		for _, path := range paths {
			content, existed := contents[path]
			if existed {
				failed = errors.Join(failed, os.WriteFile(path, content, 0o644))
			} else if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				failed = errors.Join(failed, err)
			}
		}
		return failed
	}, nil
}
