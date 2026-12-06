package e2e_test

import (
	"fmt"
	"gopkg.in/yaml.v3"
	"slices"
	"strings"
	"testing"
)

// spec: resource-removal/enabled-removal-excludes-an-optional-prerequisite
func TestRemoveFromExcludesStillRequiredCollectionMember(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()
	files := RegistryFiles([]Skill{{Name: "target", Description: "Target"}, {Name: "other", Description: "Other"}}, nil, nil)
	files["skills/parent/SKILL.md"] = "---\nname: parent\ndescription: Parent\nmetadata:\n  requires:\n    - name: target\n---\nParent resource.\n"
	files["collections/bundle/COLLECTION.yaml"] = "name: bundle\nversion: \"1.0\"\nresources:\n  - name: target\n  - name: other\n"
	url := env.CreateBareRepo("required-remove-from", files)
	env.WriteGlobalConfig("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	env.WriteRepoConfig(fmt.Sprintf("apiVersion: agent-marketplace/v4\nrequires:\n  expand: true\nsources:\n  tools: {git: '%s', ref: main}\nresources:\n  tools: {include: [skill/parent, skill/target, collection/bundle]}\n", url))
	env.AssertExitCode(env.RunAM("sync"), 0)
	for _, path := range []string{
		"/workspace/.factory/skills/parent/SKILL.md",
		"/workspace/.factory/skills/target/SKILL.md",
		"/workspace/.factory/skills/other/SKILL.md",
	} {
		env.AssertFileExists(path)
	}

	remove := env.RunAM("remove", "target", "--from", url)
	const warning = `skill "parent" requires skill "target", but it is not selected`
	if remove.ExitCode != 0 || !strings.Contains(remove.Combined, warning) {
		t.Fatalf("remove --from did not report the unmet prerequisite (exit %d):\n%s", remove.ExitCode, remove.Combined)
	}
	env.AssertFileAbsent("/workspace/.factory/skills/target")
	env.AssertFileExists("/workspace/.factory/skills/parent/SKILL.md")
	env.AssertFileExists("/workspace/.factory/skills/other/SKILL.md")
	cfgText := env.ReadFile("/workspace/.agents/config.yaml")
	var cfg struct {
		Resources map[string]struct {
			Include []string `yaml:"include"`
			Exclude []string `yaml:"exclude"`
		} `yaml:"resources"`
	}
	if err := yaml.Unmarshal([]byte(cfgText), &cfg); err != nil {
		t.Fatalf("decode removal config: %v\n%s", err, cfgText)
	}
	selection, ok := cfg.Resources["tools"]
	if !ok || !slices.Contains(selection.Exclude, "skill/target") ||
		!slices.Contains(selection.Include, "skill/parent") ||
		!slices.Contains(selection.Include, "collection/bundle") ||
		slices.Contains(selection.Include, "skill/target") {
		t.Fatalf("qualified required-resource removal did not preserve the intended selections and exclusion: %#v\n%s", selection, cfgText)
	}
}
