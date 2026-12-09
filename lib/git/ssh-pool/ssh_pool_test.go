package ssh_pool

import (
	"context"
	"testing"

	"github.com/kluctl/kluctl/lib/git/auth"
	"golang.org/x/crypto/ssh"
)

func TestBuildPoolKey(t *testing.T) {
	build := func(t *testing.T, addr, user, fingerprint string) poolKey {
		t.Helper()
		key, err := buildPoolKey(t.Context(), addr, auth.AuthMethodAndCA{
			BuildSSHClientConfig: func(context.Context) (*ssh.ClientConfig, error) {
				return &ssh.ClientConfig{User: user}, nil
			},
			Hash: func() ([]byte, error) { return []byte(fingerprint), nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		return key
	}

	base := build(t, "git.example:22", "git", "key1")
	for _, tc := range []struct {
		name, addr, user, fingerprint string
		matches                       bool
	}{
		{"identical", "git.example:22", "git", "key1", true},
		{"different host", "other.example:22", "git", "key1", false},
		{"different port", "git.example:2222", "git", "key1", false},
		{"different user", "git.example:22", "other", "key1", false},
		{"different fingerprint", "git.example:22", "git", "key2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := build(t, tc.addr, tc.user, tc.fingerprint)
			if matches := got == base; matches != tc.matches {
				t.Errorf("pool key matches original: got %t, want %t", matches, tc.matches)
			}
		})
	}
}
