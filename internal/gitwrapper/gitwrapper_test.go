package gitwrapper

import (
	"slices"
	"testing"
)

func TestRewriteArgs(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"fetch", []string{"fetch", "--depth=1", "repository", "refs/heads/main"}, []string{"fetch", "--depth=1", "--end-of-options", "repository", "refs/heads/main"}},
		{"remote add", []string{"remote", "add", "origin", "repository"}, []string{"remote", "add", "--", "origin", "repository"}},
		{"status", []string{"status", "--porcelain"}, []string{"status", "--porcelain"}},
		{"submodule update", []string{"submodule", "update", "--init", "--recursive"}, []string{"submodule", "update", "--init", "--recursive"}},
		{"option-like ref", []string{"fetch", "--depth=1", "repository", "-"}, nil},
		{"unknown fetch shape", []string{"fetch", "repository", "main"}, nil},
		{"global option", []string{"-C", "directory", "fetch", "--depth=1", "repository", "main"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rewriteArgs(tc.in)
			if tc.want == nil {
				if err == nil {
					t.Fatal("expected Git invocation to be rejected")
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}
