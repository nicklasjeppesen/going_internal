package commands

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"

	"github.com/spf13/cobra"
)

const (
	// goingSkills is where the general skills are in this module.
	goingSkills = "skills"
	// appSkills is where an app has its skills, the general ones and its own.
	appSkills = ".agents/skills"
	// claudeSkills has a link to each skill in appSkills.
	claudeSkills = ".claude/skills"
	// skillsRecord is what the general skills looked like when they were
	// written, so a change made in the app is noticed. It is committed.
	skillsRecord = ".agents/going-skills.json"
)

// SkillsUpdateCmd puts the general skills of the app's Going version in the app.
var SkillsUpdateCmd = newSkillsUpdateCmd()

func newSkillsUpdateCmd() *cobra.Command {
	var force bool
	command := &cobra.Command{
		GroupID: groups.ProjectGroup.ID,
		Use:     "skills:update",
		Short:   "Update the general skills to the app's Going version - ex. skills:update --force",
		Long: `Put the general skills in .agents/skills, with links from .claude/skills. They
come from the version of Going in the app's go.mod: run art update first to get
newer ones.

The app's own skills, with other names, are never touched. When a general skill
was changed in the app nothing is written, and the files are listed: move the
changes to a skill of the app's own, and use --force to replace the files.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return updateSkills(".", force, runGo(".", cmd.ErrOrStderr()), cmd.OutOrStdout())
		},
	}
	command.Flags().BoolVar(&force, "force", false, "replace general skills that were changed in the app")
	return command
}

// skillFiles is the content of files by their path under appSkills, with
// slashes: "writing-going-apps/SKILL.md".
type skillFiles map[string][]byte

// skillsPlan is what an update does, by path.
type skillsPlan struct {
	write   []string // new or newer
	remove  []string // no longer in Going, and as Going wrote them
	kept    []string // no longer in Going, but changed in the app: now its own
	changed []string // changed in the app, so writing them loses something
}

func updateSkills(root string, force bool, run goTool, output io.Writer) error {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return errors.New("there is no go.mod here: run art skills:update from the app's root")
	}
	version, folder, err := goingFolder(run)
	if err != nil {
		return err
	}
	skills, err := readSkills(filepath.Join(folder, goingSkills))
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(skills) == 0 {
		return fmt.Errorf("Going %s has no skills: run art update first", version)
	}
	if err != nil {
		return err
	}
	record, err := readSkillsRecord(root)
	if err != nil {
		return err
	}
	plan, err := planSkills(root, skills, record)
	if err != nil {
		return err
	}
	if len(plan.changed) > 0 && !force {
		return fmt.Errorf("these general skills were changed in the app, so nothing was written:\n  %s\n"+
			"Move the changes to a skill of the app's own, and run art skills:update --force to replace the files",
			strings.Join(plan.changed, "\n  "))
	}

	if err := applySkills(root, plan, skills); err != nil {
		return err
	}
	if err := writeSkillsRecord(root, skills); err != nil {
		return err
	}
	notes, err := linkSkills(root, skills, plan.remove)
	if err != nil {
		return err
	}

	for _, name := range plan.write {
		fmt.Fprintf(output, "  wrote    %s\n", name)
	}
	for _, name := range plan.remove {
		fmt.Fprintf(output, "  removed  %s\n", name)
	}
	for _, name := range plan.kept {
		fmt.Fprintf(output, "  kept     %s: it is no longer in Going, but was changed in the app\n", name)
	}
	for _, note := range notes {
		fmt.Fprintf(output, "  note     %s\n", note)
	}
	if len(plan.write)+len(plan.remove) == 0 {
		fmt.Fprintf(output, "The general skills are already those of Going %s.\n", version)
		return nil
	}
	fmt.Fprintf(output, "The general skills are now those of Going %s. See what changed with git diff, and commit .agents and .claude.\n", version)
	return nil
}

// goingFolder is the version of Going the app builds on and the folder it is
// in, also with a local replace or a vendor folder.
func goingFolder(run goTool) (version, folder string, err error) {
	list := []string{"list", "-mod=readonly", "-m", "-f", "{{.Version}}\n{{.Dir}}", goingModule}
	answer, err := run(list...)
	if err != nil {
		return "", "", err
	}
	version, folder, _ = strings.Cut(answer, "\n")
	if folder != "" {
		return version, folder, nil
	}
	// It is in go.mod, but not on this computer yet.
	if _, err := run("mod", "download", goingModule); err != nil {
		return "", "", err
	}
	if answer, err = run(list...); err != nil {
		return "", "", err
	}
	if version, folder, _ = strings.Cut(answer, "\n"); folder == "" {
		return "", "", fmt.Errorf("could not find the folder of Going %s", version)
	}
	return version, folder, nil
}

// readSkills reads the files of every skill in folder. Files beside the skills'
// folders are not part of one.
func readSkills(folder string) (skillFiles, error) {
	skills := skillFiles{}
	source := os.DirFS(folder)
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || !strings.Contains(name, "/") {
			return err
		}
		skills[name], err = fs.ReadFile(source, name)
		return err
	})
	return skills, err
}

func planSkills(root string, skills skillFiles, record map[string]string) (skillsPlan, error) {
	var plan skillsPlan
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		current, err := os.ReadFile(appSkill(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			plan.write = append(plan.write, name)
			continue
		}
		if err != nil {
			return plan, err
		}
		if fingerprint(current) == fingerprint(skills[name]) {
			continue
		}
		plan.write = append(plan.write, name)
		if fingerprint(current) != record[name] {
			plan.changed = append(plan.changed, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(record)) {
		if _, still := skills[name]; still {
			continue
		}
		current, err := os.ReadFile(appSkill(root, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return plan, err
		case fingerprint(current) == record[name]:
			plan.remove = append(plan.remove, name)
		default:
			plan.kept = append(plan.kept, name)
		}
	}
	return plan, nil
}

func applySkills(root string, plan skillsPlan, skills skillFiles) error {
	for _, name := range plan.write {
		target, content := appSkill(root, name), skills[name]
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		// A module's files have lost their mode, so a script is known by its first line.
		mode := fs.FileMode(0o644)
		if bytes.HasPrefix(content, []byte("#!")) {
			mode = 0o755
		}
		if err := os.WriteFile(target, content, mode); err != nil {
			return err
		}
		if err := os.Chmod(target, mode); err != nil {
			return err
		}
	}
	for _, name := range plan.remove {
		if err := os.Remove(appSkill(root, name)); err != nil {
			return err
		}
		// Folders that are empty now go too; one with other files in it stays.
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			if os.Remove(appSkill(root, folder)) != nil {
				break
			}
		}
	}
	return nil
}

// linkSkills links each skill from claudeSkills, and removes the links to the
// skills that are gone. What is there and isn't a link is left alone.
func linkSkills(root string, skills skillFiles, removed []string) (notes []string, err error) {
	if err := os.MkdirAll(filepath.Join(root, claudeSkills), 0o755); err != nil {
		return nil, err
	}
	for _, skill := range skillNames(slices.Collect(maps.Keys(skills))) {
		link := filepath.Join(root, claudeSkills, skill)
		info, err := os.Lstat(link)
		if err == nil {
			if info.Mode()&fs.ModeSymlink == 0 {
				notes = append(notes, fmt.Sprintf("%s/%s is not a link to %s, so it was not updated", claudeSkills, skill, appSkills))
			}
			continue
		}
		if err := os.Symlink(filepath.Join("..", "..", filepath.FromSlash(appSkills), skill), link); err != nil {
			notes = append(notes, fmt.Sprintf("%s/%s could not be made: %v", claudeSkills, skill, err))
		}
	}
	for _, skill := range skillNames(removed) {
		link := filepath.Join(root, claudeSkills, skill)
		info, err := os.Lstat(link)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		if _, err := os.Stat(link); errors.Is(err, fs.ErrNotExist) {
			if err := os.Remove(link); err != nil {
				return notes, err
			}
		}
	}
	return notes, nil
}

// skillNames are the skills that have the files, sorted.
func skillNames(files []string) []string {
	var names []string
	for _, file := range files {
		name, _, _ := strings.Cut(file, "/")
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func appSkill(root, name string) string {
	return filepath.Join(root, filepath.FromSlash(appSkills), filepath.FromSlash(name))
}

// fingerprint tells whether two files are the same, also when git has given
// one of them Windows line endings.
func fingerprint(content []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// readSkillsRecord is empty for an app that has never run skills:update.
func readSkillsRecord(root string) (map[string]string, error) {
	content, err := os.ReadFile(filepath.Join(root, skillsRecord))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record := map[string]string{}
	if err := json.Unmarshal(content, &record); err != nil {
		return nil, fmt.Errorf("%s can't be read: %w", skillsRecord, err)
	}
	for name := range record {
		if !fs.ValidPath(name) || !strings.Contains(name, "/") {
			return nil, fmt.Errorf("%s names %q, which is not a file in a skill", skillsRecord, name)
		}
	}
	return record, nil
}

func writeSkillsRecord(root string, skills skillFiles) error {
	record := make(map[string]string, len(skills))
	for name, content := range skills {
		record[name] = fingerprint(content)
	}
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, skillsRecord), append(content, '\n'), 0o644)
}
