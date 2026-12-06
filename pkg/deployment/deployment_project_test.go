package deployment

import (
	"testing"

	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/lib/yaml"
	"github.com/kluctl/kluctl/v2/pkg/vars"
	"github.com/stretchr/testify/require"
)

func TestMixedDeploymentBarrierDeprecation(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		warn bool
	}{
		{"path", "- path: .\n  barrier: true", true},
		{"include", "- include: nginx\n  barrier: true", true},
		{"git", "- git: https://github.com/example/example.git\n  barrier: true", true},
		{"oci", "- oci: {url: 'oci://ghcr.io/example/nginx'}\n  barrier: true", true},
		{"deleteObjects", "- deleteObjects: [{kind: Deployment, name: nginx}]\n  barrier: true", true},
		{"disabled", "- path: .\n  barrier: false", false},
		{"standalone", "- path: .\n- barrier: true\n  message: Waiting for nginx", false},
		{"standalone with readiness", "- barrier: true\n  waitReadinessObjects: [{kind: Deployment, name: nginx}]", false},
		{"warn once", "- path: .\n  barrier: true\n- include: nginx\n  barrier: true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []string
			ctx := status.NewContext(t.Context(), status.NewSimpleStatusHandler(func(level status.Level, message string) {
				if level == status.LevelWarning {
					warnings = append(warnings, message)
				}
			}, false))
			dir := t.TempDir()
			p := DeploymentProject{
				ctx:    SharedContext{Ctx: ctx, VarsLoader: &vars.VarsLoader{}},
				source: NewSource(dir),
				absDir: dir,
			}
			require.NoError(t, yaml.ReadYamlString("deployments:\n"+tc.yaml, &p.Config))
			require.NoError(t, p.processConfig())
			if tc.warn {
				require.Len(t, warnings, 1)
				require.Contains(t, warnings[0], "is deprecated and will be removed in an upcoming Kluctl release")
				require.Contains(t, warnings[0], "separate entry immediately after that item")
			} else {
				require.Empty(t, warnings)
			}
		})
	}
}
