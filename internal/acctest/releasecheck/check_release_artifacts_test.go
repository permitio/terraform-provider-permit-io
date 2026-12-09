//go:build linux

package releasecheck

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	project = "terraform-provider-permit-io"
	module  = "github.com/permitio/terraform-provider-permit-io"
	version = "1.0.0"
	tag     = "v" + version
	// errorPrefix starts every problem the script reports.
	errorPrefix = "::error title=Release artifacts::"
	// signer is the user ID of the key the test signs checksums with.
	signer = "Release check test <release-check@example.invalid>"
	// distPlaceholder in an argument or an expected line stands for the dist directory.
	distPlaceholder = "{dist}"
)

// platforms is every platform a release has a zip for, as the script lists them.
var platforms = []string{
	"darwin_amd64", "darwin_arm64",
	"freebsd_386", "freebsd_amd64", "freebsd_arm", "freebsd_arm64",
	"linux_386", "linux_amd64", "linux_arm", "linux_arm64",
	"windows_386", "windows_amd64", "windows_arm64",
}

// TestCheckReleaseArtifacts runs the release files check on dist directories made of
// stub binaries: once as GoReleaser writes one, and once for each problem the check
// must report. Each run must end with the exit code and report the problems wanted.
func TestCheckReleaseArtifacts(t *testing.T) {
	c := newChecker(t)
	manifest, err := os.ReadFile(filepath.Join(c.root, "terraform-registry-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	bins := buildStubs(t)
	newRelease := func() *release {
		r := &release{version: version, zips: map[string][]zipFile{},
			manifestSum: sha256Hex(manifest)}
		for _, platform := range platforms {
			r.setBinary(platform, bins.clean[platform])
		}
		return r
	}
	r := newRelease()
	sums, manifestName := r.sumsName(), r.manifestName()

	tests := []struct {
		name string
		// options go before the dist directory on the command line.
		options []string
		// change edits the release before it is written.
		change func(r *release)
		// sign signs the checksums file, as the publish job does.
		sign bool
		// after edits the written dist directory.
		after    func(t *testing.T, dist string)
		wantCode int
		want     []string
	}{
		{
			name:     "snapshot",
			wantCode: 0,
		},
		{
			name:     "tag",
			options:  []string{"-t", tag},
			wantCode: 0,
		},
		{
			name:     "signed",
			options:  []string{"-s", "-t", tag},
			sign:     true,
			wantCode: 0,
		},
		{
			name:     "missing zip",
			change:   func(r *release) { delete(r.zips, "windows_arm64") },
			wantCode: 1,
			want:     []string{errorPrefix + "Missing zips: " + r.zipName("windows_arm64")},
		},
		{
			name:     "unexpected zip",
			change:   func(r *release) { r.zips["linux_riscv64"] = r.zips["linux_amd64"] },
			wantCode: 1,
			want:     []string{errorPrefix + "Unexpected zips: " + r.zipName("linux_riscv64")},
		},
		{
			name:     "no checksums file",
			after:    func(t *testing.T, dist string) { remove(t, filepath.Join(dist, sums)) },
			wantCode: 1,
			want:     []string{errorPrefix + "Missing " + sums + "."},
		},
		{
			name: "checksum of another file",
			change: func(r *release) {
				r.extraSums = []string{sha256Hex(nil) + "  " + project + "_" + version + "_extra.json"}
			},
			wantCode: 1,
			want: []string{
				errorPrefix + sums + " does not list exactly the 13 zips and " + manifestName + ".",
			},
		},
		{
			name: "zip changed after its checksum",
			after: func(t *testing.T, dist string) {
				files := append(slices.Clone(r.zips["linux_arm"]),
					zipFile{name: "README.md", data: []byte("changed")})
				writeFile(t, filepath.Join(dist, r.zipName("linux_arm")), zipBytes(t, files))
			},
			wantCode: 1,
			want:     []string{errorPrefix + "A zip does not match " + sums + "."},
		},
		{
			name:     "another manifest",
			change:   func(r *release) { r.manifestSum = sha256Hex([]byte("{}")) },
			wantCode: 1,
			want: []string{
				errorPrefix + sums + " does not list terraform-registry-manifest.json as " +
					manifestName + ".",
			},
		},
		{
			name:     "no signature",
			options:  []string{"-s", "-t", tag},
			wantCode: 1,
			want:     []string{errorPrefix + "Missing " + sums + ".sig."},
		},
		{
			name:    "signature of another file",
			options: []string{"-s", "-t", tag},
			after: func(t *testing.T, dist string) {
				sign(t, c.gpgHome, filepath.Join(dist, "metadata.json"),
					filepath.Join(dist, sums+".sig"))
			},
			wantCode: 1,
			want:     []string{errorPrefix + sums + ".sig is not a good signature of " + sums + "."},
		},
		{
			name: "zip without the binary",
			change: func(r *release) {
				r.zips["darwin_arm64"] = []zipFile{
					{name: binaryName("darwin_arm64", "1.0.1"), data: bins.clean["darwin_arm64"]},
				}
			},
			wantCode: 1,
			want: []string{
				errorPrefix + r.zipName("darwin_arm64") + " does not hold exactly one binary, " +
					binaryName("darwin_arm64", version) + ".",
			},
		},
		{
			name: "zip with two binaries",
			change: func(r *release) {
				r.zips["windows_amd64"] = append(r.zips["windows_amd64"], zipFile{
					name: binaryName("windows_amd64", "1.0.1"), data: bins.clean["windows_amd64"],
				})
			},
			wantCode: 1,
			want: []string{
				errorPrefix + r.zipName("windows_amd64") + " does not hold exactly one binary, " +
					binaryName("windows_amd64", version) + ".",
			},
		},
		{
			name: "extra file in a zip",
			change: func(r *release) {
				r.zips["linux_arm64"] = append(r.zips["linux_arm64"],
					zipFile{name: "notes.txt", data: []byte("stray")})
			},
			wantCode: 1,
			want: []string{
				errorPrefix + r.zipName("linux_arm64") +
					" does not hold exactly its files: extra notes.txt, missing none.",
			},
		},
		{
			name: "zip without LICENSE",
			change: func(r *release) {
				r.zips["freebsd_386"] = without(r.zips["freebsd_386"], "LICENSE")
			},
			wantCode: 1,
			want: []string{
				errorPrefix + r.zipName("freebsd_386") +
					" does not hold exactly its files: extra none, missing LICENSE.",
			},
		},
		{
			name:     "binary of another module",
			change:   func(r *release) { r.setBinary("linux_amd64", bins.other) },
			wantCode: 1,
			want: []string{
				errorPrefix + "linux_amd64: the binary's build info does not name " + module + ".",
			},
		},
		{
			name:     "binary from a modified tree",
			change:   func(r *release) { r.setBinary("linux_amd64", bins.dirty) },
			wantCode: 1,
			want: []string{
				errorPrefix + "linux_amd64: the binary was built from a modified tree (" + tag +
					"+dirty).",
			},
		},
		{
			name:     "binary without version control information",
			change:   func(r *release) { r.setBinary("linux_amd64", bins.noVCS) },
			wantCode: 1,
			want: []string{
				errorPrefix + "linux_amd64: the binary was built from a modified tree ((devel)).",
			},
		},
		{
			name:    "binaries of another version",
			options: []string{"-t", "v1.0.1"},
			change: func(r *release) {
				r.version = "1.0.1"
				for _, platform := range platforms {
					r.setBinary(platform, bins.clean[platform])
				}
			},
			wantCode: 1,
			want: []string{
				errorPrefix + "darwin_amd64: the binary's module version is " + tag +
					", want v1.0.1.",
				errorPrefix + "windows_arm64: the binary's module version is " + tag +
					", want v1.0.1.",
			},
		},
		{
			name:     "binary of another architecture",
			change:   func(r *release) { r.setBinary("linux_arm", bins.clean["linux_amd64"]) },
			wantCode: 1,
			want:     []string{errorPrefix + "linux_arm: the binary is not built for linux/arm."},
		},
		{
			name:     "binary of another operating system",
			change:   func(r *release) { r.setBinary("freebsd_amd64", bins.clean["linux_amd64"]) },
			wantCode: 1,
			want: []string{
				errorPrefix + "freebsd_amd64: the binary is not built for freebsd/amd64.",
			},
		},
		{
			name:     "binary without a symbol table",
			change:   func(r *release) { r.setBinary("linux_amd64", bins.stripped) },
			wantCode: 1,
			want: []string{
				errorPrefix + "linux_amd64: the binary has no symbol table, which govulncheck " +
					"needs to tell called code from linked code; do not link it with -s.",
			},
		},
		{
			name:     "binaries of different versions",
			change:   func(r *release) { r.setBinary("linux_amd64", bins.next) },
			wantCode: 1,
			want: []string{
				errorPrefix + "The binaries have different module versions: " + tag + ", v1.0.1",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := newRelease()
			if test.change != nil {
				test.change(r)
			}
			dist := t.TempDir()
			r.write(t, dist)
			if test.sign {
				sign(t, c.gpgHome, filepath.Join(dist, r.sumsName()),
					filepath.Join(dist, r.sumsName()+".sig"))
			}
			if test.after != nil {
				test.after(t, dist)
			}
			args := append(slices.Clone(test.options), distPlaceholder)
			c.check(t, c.root, c.env, args, dist, test.wantCode, test.want)
		})
	}
}

// TestCheckReleaseArtifactsCannotRun checks that the release files check exits 2,
// and says why, when its command line or its environment is wrong.
func TestCheckReleaseArtifactsCannotRun(t *testing.T) {
	c := newChecker(t)
	usage := "usage: " + c.script + " [-s] [-t TAG] DIST_DIR"
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	// noJQ is a PATH on which the script finds go but not jq, the next tool it needs.
	noJQ := t.TempDir()
	if err := os.Symlink(goPath, filepath.Join(noJQ, "go")); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
		// dir is where the script runs; empty for the repository root.
		dir  string
		path string
		want []string
	}{
		{
			name: "unknown option",
			args: []string{"-x", distPlaceholder},
			want: []string{usage},
		},
		{
			name: "tag option without a tag",
			args: []string{"-t"},
			want: []string{usage},
		},
		{
			name: "no dist directory",
			want: []string{usage},
		},
		{
			name: "two dist directories",
			args: []string{distPlaceholder, distPlaceholder},
			want: []string{usage},
		},
		{
			name: "dist is not a directory",
			args: []string{distPlaceholder + "/missing"},
			want: []string{errorPrefix + distPlaceholder + "/missing is not a directory."},
		},
		{
			name: "tool missing",
			args: []string{distPlaceholder},
			path: noJQ,
			want: []string{errorPrefix + "jq is not installed."},
		},
		{
			name: "not run from the repository root",
			args: []string{distPlaceholder},
			dir:  t.TempDir(),
			want: []string{errorPrefix + "Run from the repository root."},
		},
		{
			name: "snapshot without metadata.json",
			args: []string{distPlaceholder},
			want: []string{errorPrefix + "No version in " + distPlaceholder + "/metadata.json."},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir, env := c.root, c.env
			if test.dir != "" {
				dir = test.dir
			}
			if test.path != "" {
				// The last value of a variable in Cmd.Env is the one used.
				env = append(slices.Clone(env), "PATH="+test.path)
			}
			c.check(t, dir, env, test.args, t.TempDir(), 2, test.want)
		})
	}
}

// checker runs the script.
type checker struct {
	bash   string
	script string
	// root is the repository root, which holds the script and the registry manifest
	// that the script reads from its working directory.
	root string
	// gpgHome holds the key the test signs checksums with.
	gpgHome string
	env     []string
}

func newChecker(t *testing.T) *checker {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "terraform-registry-manifest.json")); err != nil {
		t.Fatalf("repository root: %v", err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	gpgHome := newGPGHome(t)
	return &checker{
		bash:    bash,
		script:  filepath.Join(root, ".github", "scripts", "check-release-artifacts.sh"),
		root:    root,
		gpgHome: gpgHome,
		env:     append(os.Environ(), "GNUPGHOME="+gpgHome),
	}
}

// check runs the script in dir with args, in which distPlaceholder stands for dist,
// and fails the test unless the script exits with wantCode and prints every line in
// want, distPlaceholder again standing for dist. A run that finds problems must end
// by counting them, and a passing run must report none.
func (c *checker) check(t *testing.T, dir string, env, args []string, dist string,
	wantCode int, want []string) {
	t.Helper()
	args = slices.Clone(args)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], distPlaceholder, dist)
	}
	cmd := exec.Command(c.bash, append([]string{c.script}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	code := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("run %s: %v", c.script, err)
	}

	if code != wantCode {
		t.Errorf("exit code %d, want %d", code, wantCode)
	}
	lines := strings.Split(string(output), "\n")
	for _, line := range want {
		line = strings.ReplaceAll(line, distPlaceholder, dist)
		if !slices.Contains(lines, line) {
			t.Errorf("no output line %q", line)
		}
	}
	switch wantCode {
	case 0:
		if bytes.Contains(output, []byte(errorPrefix)) {
			t.Errorf("a passing check reports a problem")
		}
	case 1:
		count := regexp.MustCompile(
			`(?m)^[0-9]+ problems with the release files in ` + regexp.QuoteMeta(dist) + `\.$`)
		if !count.Match(output) {
			t.Errorf("no line counting the problems")
		}
	}
	if t.Failed() {
		t.Logf("check-release-artifacts.sh %s:\n%s", strings.Join(args, " "), output)
	}
}

// zipFile is one file in a release zip.
type zipFile struct {
	name string
	data []byte
}

// release is a dist directory as GoReleaser writes it, before it is written.
type release struct {
	// version is the version in the file names, without the v.
	version string
	// zips holds each zip's files by the part of the zip's name after the version.
	zips map[string][]zipFile
	// manifestSum is the registry manifest's checksum in the checksums file.
	manifestSum string
	// extraSums are more lines for the checksums file.
	extraSums []string
}

func (r *release) zipName(platform string) string {
	return project + "_" + r.version + "_" + platform + ".zip"
}

func (r *release) sumsName() string {
	return project + "_" + r.version + "_SHA256SUMS"
}

func (r *release) manifestName() string {
	return project + "_" + r.version + "_manifest.json"
}

// binaryName is the name GoReleaser gives the provider binary in a zip.
func binaryName(platform, version string) string {
	name := project + "_v" + version
	if strings.HasPrefix(platform, "windows_") {
		name += ".exe"
	}
	return name
}

// docFiles are the files GoReleaser puts beside the binary in each zip: the script's
// DOCS.
func docFiles() []zipFile {
	return []zipFile{
		{name: "CHANGELOG.md", data: []byte("changelog")},
		{name: "LICENSE", data: []byte("license")},
		{name: "README.md", data: []byte("readme")},
	}
}

// setBinary makes the binary and the documentation files the platform's zip.
func (r *release) setBinary(platform string, binary []byte) {
	files := []zipFile{{name: binaryName(platform, r.version), data: binary}}
	r.zips[platform] = append(files, docFiles()...)
}

// without returns files minus the one named name.
func without(files []zipFile, name string) []zipFile {
	var kept []zipFile
	for _, file := range files {
		if file.name != name {
			kept = append(kept, file)
		}
	}
	return kept
}

// write writes the zips, the checksums file and metadata.json to dist.
func (r *release) write(t *testing.T, dist string) {
	t.Helper()
	var sums []string
	for platform, files := range r.zips {
		data := zipBytes(t, files)
		writeFile(t, filepath.Join(dist, r.zipName(platform)), data)
		sums = append(sums, sha256Hex(data)+"  "+r.zipName(platform))
	}
	sums = append(sums, r.manifestSum+"  "+r.manifestName())
	sums = append(sums, r.extraSums...)
	slices.Sort(sums)
	writeFile(t, filepath.Join(dist, r.sumsName()), []byte(strings.Join(sums, "\n")+"\n"))
	metadata := `{"project_name":"` + project + `","version":"` + r.version + `"}`
	writeFile(t, filepath.Join(dist, "metadata.json"), []byte(metadata))
}

// stubs are stand-ins for provider binaries: empty programs built as the provider
// module in a git repository, so their build info names the module, takes its
// version from the tag and records whether the tree was clean, as a release
// build's does.
type stubs struct {
	// clean holds each platform's binary, built at the tag from a clean tree.
	clean map[string][]byte
	// The rest are built for linux_amd64.
	dirty    []byte // at the tag, from a tree with an untracked file
	noVCS    []byte // without version control information
	stripped []byte // at the tag, linked without a symbol table (-s)
	next     []byte // at the next tag, v1.0.1
	other    []byte // of another module
}

func buildStubs(t *testing.T) *stubs {
	t.Helper()
	repo := t.TempDir()
	writeStubModule(t, repo, module)
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "stub")
	git(t, repo, "tag", tag)

	s := &stubs{clean: map[string][]byte{}}
	for _, platform := range platforms {
		s.clean[platform] = goBuild(t, repo, platform, "-buildvcs=true")
	}
	s.noVCS = goBuild(t, repo, "linux_amd64", "-buildvcs=false")
	s.stripped = goBuild(t, repo, "linux_amd64", "-buildvcs=true", "-ldflags=-s")
	untracked := filepath.Join(repo, "untracked.txt")
	writeFile(t, untracked, nil)
	s.dirty = goBuild(t, repo, "linux_amd64", "-buildvcs=true")
	remove(t, untracked)
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "next")
	git(t, repo, "tag", "v1.0.1")
	s.next = goBuild(t, repo, "linux_amd64", "-buildvcs=true")

	other := t.TempDir()
	writeStubModule(t, other, "example.com/other")
	s.other = goBuild(t, other, "linux_amd64", "-buildvcs=false")
	return s
}

func writeStubModule(t *testing.T, dir, path string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "go.mod"), []byte("module "+path+"\n\ngo 1.24\n"))
	writeFile(t, filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"))
}

// goBuild builds the module in dir for the platform without cgo, as GoReleaser
// builds the provider, and returns the binary.
func goBuild(t *testing.T, dir, platform string, flags ...string) []byte {
	t.Helper()
	goos, goarch, _ := strings.Cut(platform, "_")
	out := filepath.Join(t.TempDir(), "stub")
	args := append([]string{"build", "-trimpath", "-o", out}, flags...)
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build a stub for %s: %v\n%s", platform, err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// git runs git in dir without the user's or the system's git configuration.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Release check test", "GIT_AUTHOR_EMAIL=release-check@example.invalid",
		"GIT_COMMITTER_NAME=Release check test",
		"GIT_COMMITTER_EMAIL=release-check@example.invalid")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
}

// newGPGHome makes a GnuPG home holding a signing key without a passphrase.
func newGPGHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	// gpg needs to search its home, so the owner gets x as well as rw.
	if err := os.Chmod(home, 0o700); err != nil { //nolint:gosec // G302
		t.Fatal(err)
	}
	gpg(t, home, "--quick-generate-key", signer, "ed25519", "sign", "never")
	t.Cleanup(func() {
		// Generating the key started a gpg-agent for this home.
		cmd := exec.Command("gpgconf", "--kill", "gpg-agent")
		cmd.Env = append(os.Environ(), "GNUPGHOME="+home)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("stop the gpg-agent: %v\n%s", err, output)
		}
	})
	return home
}

// sign writes a detached signature of file to sig with the key in home.
func sign(t *testing.T, home, file, sig string) {
	t.Helper()
	gpg(t, home, "--local-user", signer, "--output", sig, "--detach-sign", file)
}

func gpg(t *testing.T, home string, args ...string) {
	t.Helper()
	batch := []string{"--batch", "--pinentry-mode", "loopback", "--passphrase", ""}
	cmd := exec.Command("gpg", append(batch, args...)...)
	cmd.Env = append(os.Environ(), "GNUPGHOME="+home)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg %s: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func zipBytes(t *testing.T, files []zipFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		fw, err := w.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
