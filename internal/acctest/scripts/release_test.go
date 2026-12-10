//go:build unix

package scripts

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// makeZip writes a zip archive at path holding the named entries with their content.
func makeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackBinariesPutsEachBinaryUnderItsArchiveName(t *testing.T) {
	work := t.TempDir()
	zipPath := filepath.Join(work, "terraform-provider-permit-io_1.0.0_linux_amd64.zip")
	makeZip(t, zipPath, map[string]string{
		"terraform-provider-permit-io_v1.0.0": "binary\n",
		"LICENSE":                             "license\n",
	})

	got := run(t, work, "release-unpack-binaries.sh", nil, zipPath)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	unpacked := filepath.Join(work, "bin", "terraform-provider-permit-io_1.0.0_linux_amd64",
		"terraform-provider-permit-io_v1.0.0")
	if content := readOptional(t, unpacked); content != "binary\n" {
		t.Errorf("unpacked %q, want the binary", content)
	}
	if _, err := os.Stat(filepath.Join(work, "bin", "terraform-provider-permit-io_1.0.0_linux_amd64",
		"LICENSE")); err == nil {
		t.Errorf("LICENSE was unpacked; only the binary is wanted")
	}
}

func TestUnpackBinariesFailsOnAnArchiveWithoutTheBinary(t *testing.T) {
	work := t.TempDir()
	zipPath := filepath.Join(work, "terraform-provider-permit-io_1.0.0_linux_amd64.zip")
	makeZip(t, zipPath, map[string]string{"LICENSE": "license\n"})

	got := run(t, work, "release-unpack-binaries.sh", nil, zipPath)
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stderr, "does not hold terraform-provider-permit-io_v*")
}

func TestUnpackBinariesNeedsAnArchive(t *testing.T) {
	got := run(t, t.TempDir(), "release-unpack-binaries.sh", nil)
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
}

func TestCompareChecksumsPassesWhenTheScannedBuildIsTheReleasedBuild(t *testing.T) {
	dir := t.TempDir()
	sums := writeFile(t, dir, "SHA256SUMS", "abc  one.zip\n")
	checked := filepath.Join(dir, "checked")
	got := run(t, "", "release-compare-checksums.sh", map[string]string{
		"CHECKED_SUMS": "abc  one.zip",
	}, sums, checked)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
}

func TestCompareChecksumsFailsWhenTheBuildsDiffer(t *testing.T) {
	dir := t.TempDir()
	sums := writeFile(t, dir, "SHA256SUMS", "def  one.zip\n")
	got := run(t, "", "release-compare-checksums.sh", map[string]string{
		"CHECKED_SUMS": "abc  one.zip",
	}, sums, filepath.Join(dir, "checked"))
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout, "The signed build differs from the build that was scanned.")
}

func TestCompareChecksumsFailsWithoutAScannedChecksum(t *testing.T) {
	dir := t.TempDir()
	sums := writeFile(t, dir, "SHA256SUMS", "abc  one.zip\n")
	got := run(t, "", "release-compare-checksums.sh", map[string]string{
		"CHECKED_SUMS": "",
	}, sums, filepath.Join(dir, "checked"))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout, "passed on no checksums")
}
