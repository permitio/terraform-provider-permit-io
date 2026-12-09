package workflowfacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// root is the repository root, relative to this package.
const root = "../../.."

// scriptRef matches a reference to a script under .github/scripts.
var scriptRef = regexp.MustCompile(`\.github/scripts/([A-Za-z0-9_.-]+\.sh)`)

// scripts returns the base names of the scripts under .github/scripts.
func scripts(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".github", "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sh") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// readFiles returns the content of every file under dir whose name ends in suffix,
// keyed by path.
func readFiles(t *testing.T, dir, suffix string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, suffix) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestEveryScriptHasAGoTestThatRunsIt(t *testing.T) {
	tests := readFiles(t, filepath.Join(root, "internal"), "_test.go")
	for _, name := range scripts(t) {
		found := false
		for _, content := range tests {
			if strings.Contains(content, name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s has no Go test that runs it", name)
		}
	}
}

func TestEveryScriptAWorkflowRunsExists(t *testing.T) {
	present := map[string]bool{}
	for _, name := range scripts(t) {
		present[name] = true
	}
	for path, content := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml") {
		for _, match := range scriptRef.FindAllStringSubmatch(content, -1) {
			if !present[match[1]] {
				t.Errorf("%s runs .github/scripts/%s, which does not exist", path, match[1])
			}
		}
	}
}
