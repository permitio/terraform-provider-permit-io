package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The mutant runs and coverage runs are gremlins 0.7.0's go test command lines.
func TestMutantTestRun(t *testing.T) {
	tests := []struct {
		args      []string
		wantPkg   string
		wantFlags []string
		wantOK    bool
	}{
		{
			args:    []string{"test", "-count=1", "-timeout", "5m2s", "-failfast", "m/pkg"},
			wantPkg: "m/pkg", wantOK: true,
		},
		{
			args: []string{"test", "-count=1", "-tags", "e2e", "-timeout", "5m2s", "-failfast",
				"-cpu", "2", "m/pkg"},
			wantPkg: "m/pkg", wantFlags: []string{"-tags", "e2e"}, wantOK: true,
		},
		{args: []string{"test", "-count=1", "-timeout", "5m2s", "-failfast", "./..."}},
		{args: []string{"test", "-count=1", "-cover", "-coverprofile", "/w/coverage", "./..."}},
		{
			args: []string{"test", "-count=1", "-tags", "e2e", "-coverpkg", "./...", "-cover",
				"-coverprofile", "/w/coverage", "./..."},
		},
		{args: []string{"test", "m/pkg"}},
		{args: []string{"test", "-failfast"}},
		{args: []string{"mod", "download"}},
		{args: []string{"test"}},
		{},
	}
	for _, tt := range tests {
		pkg, flags, ok := mutantTestRun(tt.args)
		if pkg != tt.wantPkg || !slices.Equal(flags, tt.wantFlags) || ok != tt.wantOK {
			t.Errorf("%q: got %q %q %v", tt.args, pkg, flags, ok)
		}
	}
}

func TestParseGoShimArgs(t *testing.T) {
	realGo := filepath.Join(t.TempDir(), "go")
	opts, err := parseGoShimArgs(
		[]string{"-real-go=" + realGo, "-log=/w/events.log", "--", "test", "-v"},
		&bytes.Buffer{})
	if err != nil || opts.realGo != realGo || opts.logPath != "/w/events.log" ||
		strings.Join(opts.args, " ") != "test -v" {
		t.Errorf("got %+v, %v", opts, err)
	}
	for _, args := range [][]string{{"--", "env"}, {"-real-go=go", "--", "env"}, {"-nope"}} {
		if _, err := parseGoShimArgs(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}
