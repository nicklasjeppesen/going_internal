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
	commands []string
}

func (fake *fakeGo) run(args ...string) (string, error) {
	command := strings.Join(args, " ")
	switch {
	case args[0] == "list" && strings.Contains(command, ".Replace"):
		return fake.replace, nil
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
	return &fakeGo{root: root, version: "v1"}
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
