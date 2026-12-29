package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeGo stands in for the go command: it writes go.mod like go get does.
type fakeGo struct {
	root     string
	replace  string
	failOn   string
	version  string
	going    string // the folder of Going, with or without skills
	commands []string
}

func (fake *fakeGo) run(args ...string) (string, error) {
	command := strings.Join(args, " ")
	switch {
	case args[0] == "list" && strings.Contains(command, ".Replace"):
		return fake.replace, nil
	case args[0] == "list" && strings.Contains(command, ".Dir"):
		return fake.version + "\n" + fake.going, nil
	case args[0] == "list":
		return fake.version, nil
	}
	fake.commands = append(fake.commands, command)
	if args[0] == "get" {
		fake.version = "v2"
		os.WriteFile(filepath.Join(fake.root, "go.mod"), []byte("new"), 0o644)
		os.WriteFile(filepath.Join(fake.root, "go.sum"), []byte("new"), 0o644)
	}
	if fake.failOn == args[0] {
		return "", errors.New("failed")
	}
	return "", nil
}

func newFakeApp(t *testing.T) *fakeGo {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, artPackage), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &fakeGo{root: root, version: "v1", going: t.TempDir()}
}

// makeFolder makes a folder under root.
func makeFolder(t *testing.T, root, folder string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, folder), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateArt(t *testing.T) {
	fake := newFakeApp(t)
	var output bytes.Buffer
	if err := updateArt(fake.root, "upgrade", fake.run, &output); err != nil {
		t.Fatal(err)
	}
	want := []string{"get " + goingModule + "@upgrade", "mod tidy", "install " + artPackage}
	if !slices.Equal(fake.commands, want) {
		t.Errorf("ran %q, want %q", fake.commands, want)
	}
	if !strings.Contains(output.String(), "from v1 to v2") {
		t.Errorf("printed %q", output.String())
	}
}

func TestUpdateArtPutsGoModBackWhenItFails(t *testing.T) {
	for _, step := range []string{"get", "mod", "install"} {
		fake := newFakeApp(t)
		fake.failOn = step
		if err := updateArt(fake.root, "upgrade", fake.run, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: want an error", step)
		}
		if content, _ := os.ReadFile(filepath.Join(fake.root, "go.mod")); string(content) != "old" {
			t.Errorf("%s: go.mod is %q", step, content)
		}
		if _, err := os.Stat(filepath.Join(fake.root, "go.sum")); err == nil {
			t.Errorf("%s: the new go.sum was kept", step)
		}
	}
}

func TestUpdateArtStopsBeforeChangingAnything(t *testing.T) {
	replaced := newFakeApp(t)
	replaced.replace = "../going_internal"
	elsewhere := &fakeGo{root: t.TempDir()}
	for name, fake := range map[string]*fakeGo{"replaced": replaced, "not an app": elsewhere} {
		if err := updateArt(fake.root, "upgrade", fake.run, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if len(fake.commands) > 0 {
			t.Errorf("%s: ran %q", name, fake.commands)
		}
	}
}

func TestUpdateArtUpdatesTheSkillsWithTheNewArt(t *testing.T) {
	runsSkills := "run " + artPackage + " skills:update"
	for name, test := range map[string]struct {
		goingSkill, appSkill string
		runs                 bool
		prints               string
	}{
		"both have the skill":      {"db", "db", true, "from v1 to v2"},
		"an app without any":       {"db", "", false, "art skills:update puts them in the app"},
		"an app with only its own": {"db", "own", false, "art skills:update puts them in the app"},
		"a Going without any":      {"", "db", false, "from v1 to v2"},
		"neither has any":          {"", "", false, "from v1 to v2"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeApp(t)
			if test.goingSkill != "" {
				makeFolder(t, fake.going, filepath.Join(goingSkills, test.goingSkill))
			}
			if test.appSkill != "" {
				makeFolder(t, fake.root, filepath.Join(appSkills, test.appSkill))
			}
			var output bytes.Buffer
			if err := updateArt(fake.root, "upgrade", fake.run, &output); err != nil {
				t.Fatal(err)
			}
			// It is the last command, after the new art is installed.
			if last := fake.commands[len(fake.commands)-1]; (last == runsSkills) != test.runs {
				t.Errorf("ran %q", fake.commands)
			}
			if !strings.Contains(output.String(), test.prints) {
				t.Errorf("printed %q", output.String())
			}
			if strings.Contains(strings.Join(fake.commands, " "), "--force") {
				t.Error("art update may never force the skills")
			}
		})
	}
}

// A general skill changed in the app stops the skills, not the new Going.
func TestUpdateArtKeepsTheNewGoingWhenTheSkillsStop(t *testing.T) {
	fake := newFakeApp(t)
	makeFolder(t, fake.going, filepath.Join(goingSkills, "db"))
	makeFolder(t, fake.root, filepath.Join(appSkills, "db"))
	fake.failOn = "run"
	var output bytes.Buffer
	if err := updateArt(fake.root, "upgrade", fake.run, &output); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(fake.root, "go.mod")); string(content) != "new" {
		t.Errorf("go.mod is %q", content)
	}
	if !strings.Contains(output.String(), "the general skills are not") {
		t.Errorf("printed %q", output.String())
	}
}
