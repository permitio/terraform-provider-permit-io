package workflowfacts

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// dependabotUpdate is the part of an update entry of .github/dependabot.yml the checks
// read.
type dependabotUpdate struct {
	Ecosystem   string   `yaml:"package-ecosystem"`
	Directory   string   `yaml:"directory"`
	Directories []string `yaml:"directories"`
}

// paths returns the entry's directories, from directory or directories, each as an
// absolute path from the repository root.
func (u dependabotUpdate) paths() []string {
	var paths []string
	for _, directory := range append([]string{u.Directory}, u.Directories...) {
		if directory != "" {
			paths = append(paths, path.Clean("/"+directory))
		}
	}
	return paths
}

func dependabotUpdates(t *testing.T, content string) []dependabotUpdate {
	t.Helper()
	var config struct {
		Updates []dependabotUpdate `yaml:"updates"`
	}
	if err := yaml.Unmarshal([]byte(content), &config); err != nil {
		t.Fatalf("dependabot.yml: %v", err)
	}
	return config.Updates
}

// refusedUpdates returns the update entries whose pull requests GitHub refuses: it accepts
// a Dependabot change to a file under .github only from the github-actions ecosystem, and
// the run fails with "dependency_file_not_supported".
func refusedUpdates(t *testing.T, content string) []string {
	t.Helper()
	var problems []string
	for _, update := range dependabotUpdates(t, content) {
		if update.Ecosystem == "github-actions" {
			continue
		}
		for _, directory := range update.paths() {
			if strings.HasPrefix(directory+"/", "/.github/") {
				problems = append(problems, fmt.Sprintf(
					"dependabot.yml: the %s entry updates %s; GitHub refuses its pull requests, "+
						"so move the package files out of .github", update.Ecosystem, directory))
			}
		}
	}
	return problems
}

func TestDependabotUpdatesNoPackageFilesUnderGitHub(t *testing.T) {
	for _, problem := range refusedUpdates(t, readRepoFile(t, ".github/dependabot.yml")) {
		t.Error(problem)
	}
}

func TestDependabotUpdatesTheSlackScriptsPackages(t *testing.T) {
	var directories []string
	for _, update := range dependabotUpdates(t, readRepoFile(t, ".github/dependabot.yml")) {
		if update.Ecosystem == "npm" {
			directories = append(directories, update.paths()...)
		}
	}
	if len(directories) == 0 {
		t.Fatal("dependabot.yml has no npm entry")
	}
	for _, directory := range directories {
		manifest := filepath.Join(root, filepath.FromSlash(directory), "package.json")
		if _, err := os.Stat(manifest); err != nil {
			t.Errorf("dependabot.yml: the npm entry updates %s: %v", directory, err)
		}
	}
}

func TestRefusedUpdatesPlanted(t *testing.T) {
	const refused = "GitHub refuses its pull requests"
	cases := map[string]struct {
		entry string
		want  string
	}{
		"npm at the root": {
			entry: "{package-ecosystem: npm, directory: /}",
		},
		"npm in a directory whose name starts like .github": {
			entry: "{package-ecosystem: npm, directory: /.github-tools}",
		},
		"github-actions under .github": {
			entry: "{package-ecosystem: github-actions, directory: /.github/actions/setup}",
		},
		"npm under .github": {
			entry: "{package-ecosystem: npm, directory: /.github/scripts}",
			want:  "the npm entry updates /.github/scripts; " + refused,
		},
		"npm in .github itself, without a leading slash": {
			entry: "{package-ecosystem: npm, directory: .github/}",
			want:  "the npm entry updates /.github; " + refused,
		},
		"one of several directories under .github": {
			entry: "{package-ecosystem: pip, directories: [/, /.github/tools]}",
			want:  "the pip entry updates /.github/tools; " + refused,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			checkPlanted(t, refusedUpdates(t, "updates:\n  - "+tc.entry+"\n"), tc.want)
		})
	}
}
