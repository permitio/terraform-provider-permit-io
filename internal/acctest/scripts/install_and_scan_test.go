//go:build unix

package scripts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tarGz returns a gzipped tar archive holding one executable file, name, with content.
func tarGz(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	header := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestInstallToolInstallsOnlyTheArchiveThatMatchesItsChecksum(t *testing.T) {
	archive := tarGz(t, "tool", "#!/bin/sh\necho tool\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	url := server.URL + "/tool.tar.gz"

	dir := t.TempDir()
	got := run(t, "", "report-install-tool.sh", nil, url, sha256Hex(archive), "tool", dir)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if content := readOptional(t, filepath.Join(dir, "tool")); content != "#!/bin/sh\necho tool\n" {
		t.Errorf("installed %q, want the archive's tool", content)
	}

	wrong := t.TempDir()
	got = run(t, "", "report-install-tool.sh", nil, url, strings.Repeat("0", 64), "tool", wrong)
	if got.code != 1 {
		t.Fatalf("wrong checksum: exit %d, want 1", got.code)
	}
	if _, err := os.Stat(filepath.Join(wrong, "tool")); err == nil {
		t.Errorf("a binary from an archive with the wrong checksum was unpacked")
	}
}

func TestInstallToolExits2WhenItCannotInstall(t *testing.T) {
	archive := tarGz(t, "other", "unrelated\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	tests := map[string]struct {
		args []string
		want string
	}{
		"not found": {
			args: []string{server.URL + "/missing/tool.tar.gz", sha256Hex(archive), "tool"},
			want: "Could not download",
		},
		"binary not in the archive": {
			args: []string{server.URL + "/tool.tar.gz", sha256Hex(archive), "tool"},
			want: "is not in",
		},
		"checksum not a SHA-256": {
			args: []string{server.URL + "/tool.tar.gz", "not-hex", "tool"},
			want: "64 lowercase hex digits",
		},
		"usage": {args: []string{"only-one"}, want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			args := append(tt.args, dir)
			if len(tt.args) == 1 {
				args = tt.args
			}
			got := run(t, "", "report-install-tool.sh", nil, args...)
			if got.code != 2 {
				t.Fatalf("exit %d, want 2", got.code)
			}
			if tt.want != "" {
				assertContains(t, got.stdout, tt.want)
			}
		})
	}
}
