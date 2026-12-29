package commands

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// skillsApp is an app and the folder of the Going version it builds on.
type skillsApp struct {
	t           *testing.T
	root, going string
}

func newSkillsApp(t *testing.T) skillsApp {
	t.Helper()
	app := skillsApp{t: t, root: t.TempDir(), going: t.TempDir()}
	app.write(filepath.Join(app.root, "go.mod"), "module app\n")
	return app
}

func (app skillsApp) write(path, content string) {
	app.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		app.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		app.t.Fatal(err)
	}
}

// release makes these the skills of the app's Going version.
func (app skillsApp) release(files map[string]string) {
	app.t.Helper()
	if err := os.RemoveAll(filepath.Join(app.going, goingSkills)); err != nil {
		app.t.Fatal(err)
	}
	for name, content := range files {
		app.write(filepath.Join(app.going, goingSkills, name), content)
	}
}

func (app skillsApp) run(args ...string) (string, error) { return "v1\n" + app.going, nil }

func (app skillsApp) update(force bool) (string, error) {
	var output bytes.Buffer
	err := updateSkills(app.root, force, app.run, &output)
	return output.String(), err
}

func (app skillsApp) mustUpdate(force bool) string {
	app.t.Helper()
	output, err := app.update(force)
	if err != nil {
		app.t.Fatal(err)
	}
	return output
}

// files is every file in the app by path, and where each link points.
func (app skillsApp) files() map[string]string {
	app.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(app.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, _ := filepath.Rel(app.root, path)
		if entry.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			files[filepath.ToSlash(name)] = "-> " + filepath.ToSlash(target)
			return err
		}
		content, err := os.ReadFile(path)
		files[filepath.ToSlash(name)] = string(content)
		return err
	})
	if err != nil {
		app.t.Fatal(err)
	}
	return files
}

func TestUpdateSkillsInANewApp(t *testing.T) {
	app := newSkillsApp(t)
	app.release(map[string]string{"db/SKILL.md": "one", "db/scripts/docs.sh": "#!/bin/sh\n", "README.md": "not a skill"})
	app.mustUpdate(false)

	files := app.files()
	if files[".agents/skills/db/SKILL.md"] != "one" || files[".claude/skills/db"] != "-> ../../.agents/skills/db" {
		t.Errorf("got %v", files)
	}
	if _, copied := files[".agents/skills/README.md"]; copied {
		t.Error("a file that is not in a skill was copied")
	}
	if content, err := os.ReadFile(filepath.Join(app.root, ".claude/skills/db/SKILL.md")); err != nil || string(content) != "one" {
		t.Errorf("the link does not lead to the skill: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(app.root, ".agents/skills/db/scripts/docs.sh")); info.Mode().Perm()&0o100 == 0 {
		t.Error("the script can't be run")
	}

	if output := app.mustUpdate(false); !strings.Contains(output, "already") {
		t.Errorf("the second time it printed %q", output)
	}
	if !maps.Equal(app.files(), files) {
		t.Error("the second time changed something")
	}
}

func TestUpdateSkillsReplacesAndRemoves(t *testing.T) {
	app := newSkillsApp(t)
	app.release(map[string]string{"db/SKILL.md": "one", "old/SKILL.md": "old", "mine/SKILL.md": "general"})
	app.mustUpdate(false)
	app.write(filepath.Join(app.root, appSkills, "own/SKILL.md"), "the app's own")
	app.write(filepath.Join(app.root, appSkills, "mine/SKILL.md"), "changed in the app")

	app.release(map[string]string{"db/SKILL.md": "two"})
	app.mustUpdate(false)
	files := app.files()
	delete(files, skillsRecord)
	want := map[string]string{
		"go.mod":                       "module app\n",
		".agents/skills/db/SKILL.md":   "two",
		".agents/skills/own/SKILL.md":  "the app's own",
		".agents/skills/mine/SKILL.md": "changed in the app",
		".claude/skills/db":            "-> ../../.agents/skills/db",
		".claude/skills/mine":          "-> ../../.agents/skills/mine",
	}
	if !maps.Equal(files, want) {
		t.Errorf("got  %v\nwant %v", files, want)
	}
	if _, err := os.Stat(filepath.Join(app.root, appSkills, "old")); err == nil {
		t.Error("the folder of the removed skill is still there")
	}
}

func TestUpdateSkillsStopsAtAChangeMadeInTheApp(t *testing.T) {
	recorded := newSkillsApp(t)
	recorded.release(map[string]string{"db/SKILL.md": "one", "web/SKILL.md": "one"})
	recorded.mustUpdate(false)
	recorded.write(filepath.Join(recorded.root, appSkills, "db/SKILL.md"), "changed in the app")

	// An app from before skills:update has no record of what Going wrote.
	unrecorded := newSkillsApp(t)
	unrecorded.write(filepath.Join(unrecorded.root, appSkills, "db/SKILL.md"), "changed in the app")

	for name, app := range map[string]skillsApp{"recorded": recorded, "unrecorded": unrecorded} {
		t.Run(name, func(t *testing.T) {
			app.release(map[string]string{"db/SKILL.md": "two", "web/SKILL.md": "two"})
			before := app.files()
			_, err := app.update(false)
			if err == nil || !strings.Contains(err.Error(), "db/SKILL.md") || strings.Contains(err.Error(), "web/SKILL.md") {
				t.Errorf("got the error %v, want one about db/SKILL.md only", err)
			}
			if !maps.Equal(app.files(), before) {
				t.Error("something was written")
			}

			app.mustUpdate(true)
			if files := app.files(); files[".agents/skills/db/SKILL.md"] != "two" || files[".agents/skills/web/SKILL.md"] != "two" {
				t.Errorf("--force gave %v", files)
			}
		})
	}
}

func TestUpdateSkillsAcceptsWindowsLineEndings(t *testing.T) {
	app := newSkillsApp(t)
	app.release(map[string]string{"db/SKILL.md": "a\nb\n"})
	app.mustUpdate(false)
	app.write(filepath.Join(app.root, appSkills, "db/SKILL.md"), "a\r\nb\r\n")
	app.release(map[string]string{"db/SKILL.md": "a\nc\n"})
	app.mustUpdate(false)
}

func TestUpdateSkillsLeavesAFolderThatIsNotALink(t *testing.T) {
	app := newSkillsApp(t)
	app.write(filepath.Join(app.root, claudeSkills, "db/SKILL.md"), "the app's")
	app.release(map[string]string{"db/SKILL.md": "one"})
	if output := app.mustUpdate(false); !strings.Contains(output, "is not a link") {
		t.Errorf("printed %q", output)
	}
	if got := app.files()[".claude/skills/db/SKILL.md"]; got != "the app's" {
		t.Errorf("it became %q", got)
	}
}

func TestUpdateSkillsWithoutSkills(t *testing.T) {
	older := newSkillsApp(t)
	if _, err := older.update(false); err == nil || !strings.Contains(err.Error(), "art update") {
		t.Errorf("an older Going gave the error %v", err)
	}
	elsewhere := skillsApp{t: t, root: t.TempDir(), going: older.going}
	if _, err := elsewhere.update(false); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Errorf("outside an app gave the error %v", err)
	}
	outside := newSkillsApp(t)
	outside.release(map[string]string{"db/SKILL.md": "one"})
	outside.write(filepath.Join(outside.root, skillsRecord), `{"../../go.mod": "x"}`)
	if _, err := outside.update(true); err == nil {
		t.Error("a record that names a file outside the skills was accepted")
	}
}

func TestGoingFolderDownloadsAVersionThatIsMissing(t *testing.T) {
	var commands []string
	version, folder, err := goingFolder(func(args ...string) (string, error) {
		commands = append(commands, args[0])
		if args[0] == "list" && !slices.Contains(commands, "mod") {
			return "v1", nil // go list leaves the folder empty, and runGo trims the line
		}
		return "v1\n/going", nil
	})
	if err != nil || version != "v1" || folder != "/going" || !slices.Equal(commands, []string{"list", "mod", "list"}) {
		t.Errorf("got %q, %q, %v after %q", version, folder, err, commands)
	}
	if _, _, err := goingFolder(func(...string) (string, error) { return "", errors.New("failed") }); err == nil {
		t.Error("a failing go command gave no error")
	}
}

// The skills go to every app, so they are complete and about none of them.
func TestTheGeneralSkills(t *testing.T) {
	skills, err := readSkills(filepath.Join("..", "..", "..", goingSkills))
	if err != nil {
		t.Fatal(err)
	}
	names := skillNames(slices.Collect(maps.Keys(skills)))
	if len(names) == 0 {
		t.Fatal("there are no skills")
	}
	for _, name := range names {
		start := "---\nname: " + name + "\ndescription: "
		if !strings.HasPrefix(string(skills[name+"/SKILL.md"]), start) {
			t.Errorf("%s/SKILL.md does not start with %q", name, start)
		}
	}
	for name, content := range skills {
		// going-installer replaces myapp with the new app's name in every file,
		// which would look like a change made in the app.
		for _, unwanted := range []string{"/Users/", "/home/", "myapp"} {
			if strings.Contains(string(content), unwanted) {
				t.Errorf("%s has %q in it", name, unwanted)
			}
		}
	}
}
