package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/kluctl/kluctl/lib/yaml"
	"github.com/kluctl/kluctl/v2/cmd/kluctl/args"
	"github.com/kluctl/kluctl/v2/pkg/types/k8s"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func commandResultWithDiff(patch string) *result.CommandResult {
	return &result.CommandResult{
		Command: result.CommandInfo{Initiator: result.CommandInititiator_CommandLine},
		Objects: []result.ResultObject{{BaseObject: result.BaseObject{
			Ref:     k8s.ObjectRef{Kind: "ConfigMap", Name: "app", Namespace: "default"},
			Changes: []result.Change{{Type: "update", JsonPath: "data.config", UnifiedDiff: patch}},
		}}},
	}
}

func TestCommandResultTextDiff(t *testing.T) {
	long := strings.Repeat("漢字👩‍💻 ", 30) + "end  "
	cr := commandResultWithDiff("@@ -1,2 +1,2 @@\n context\tline  \n-old value\n+" + long + "\n")
	want := "\nChanged objects:\n  default/ConfigMap/app\n\nDiff for object default/ConfigMap/app\n" +
		"  data.config\n    @@ -1,2 +1,2 @@\n     context\tline  \n    -old value\n    +" + long + "\n"

	require.Equal(t, want, formatCommandResultText(cr, false, false))
	colored := formatCommandResultText(cr, false, true)
	require.Equal(t, want, ansi.Strip(colored))
	require.Contains(t, colored, "\x1b[31m-old value")
	require.Contains(t, colored, "\x1b[32m+"+long)
	require.Contains(t, colored, "\x1b[36m@@")
	require.Equal(t, "\nChanged objects:\n  default/ConfigMap/app\n", ansi.Strip(formatCommandResultText(cr, true, true)))
}

func TestCommandResultTextSectionHeadings(t *testing.T) {
	cr := commandResultWithDiff("-old\n+new\n")
	for _, o := range []result.BaseObject{{New: true}, {Deleted: true}, {Hook: true}, {Orphan: true}} {
		o.Ref = cr.Objects[0].Ref
		cr.Objects = append(cr.Objects, result.ResultObject{BaseObject: o})
	}
	cr.Warnings = []result.DeploymentError{{Message: "warning message"}}
	cr.Errors = []result.DeploymentError{{Message: "error message"}}

	plain := formatCommandResultText(cr, true, false)
	colored := formatCommandResultText(cr, true, true)
	require.Equal(t, plain, ansi.Strip(colored))
	require.NotContains(t, plain, "\x1b")
	for _, heading := range []string{
		"New objects:",
		"Changed objects:",
		"Deleted objects:",
		"Applied hooks:",
		"Orphan objects:",
	} {
		require.Contains(t, colored, "\x1b[1;36m"+heading)
	}
	require.Contains(t, colored, "\x1b[1;38;5;208mWarnings:")
	require.Contains(t, colored, "\x1b[1;31mErrors:")
}

func TestCommandResultTextDoesNotEmitObjectControlSequences(t *testing.T) {
	cr := commandResultWithDiff("-old\r\n+\x1b[2Anew\n")
	got := formatCommandResultText(cr, false, false)
	require.Equal(t, got, ansi.Strip(got))
	require.Contains(t, got, "    -old\\r\n    +\\x1b[2Anew\n")
}

func recordedChange(path, oldJSON, newJSON string) result.Change {
	c := result.Change{JsonPath: path, Type: "update", UnifiedDiff: "-" + oldJSON + "\n+" + newJSON}
	if oldJSON != "" {
		c.OldValue = &apiextensionsv1.JSON{Raw: []byte(oldJSON)}
	} else {
		c.Type = "insert"
	}
	if newJSON != "" {
		c.NewValue = &apiextensionsv1.JSON{Raw: []byte(newJSON)}
	} else {
		c.Type = "delete"
	}
	return c
}

func TestCommandResultTextMovedResources(t *testing.T) {
	const dir = `metadata.annotations["kluctl.io/deployment-item-dir"]`
	const discriminator = `metadata.labels["kluctl.io/discriminator"]`
	const tag0 = `metadata.labels["kluctl.io/tag-0"]`
	const tag1 = `metadata.labels["kluctl.io/tag-1"]`
	const tag2 = `metadata.labels["kluctl.io/tag-2"]`
	cr := commandResultWithDiff("-old\n+new\n")
	mixed := &cr.Objects[0]
	mixed.Ref.Name = "z-app"
	mixed.Changes = append(mixed.Changes,
		recordedChange(dir, `"apps/legacy"`, `"apps/api"`),
		recordedChange(discriminator, `"dev"`, `"prod"`),
		recordedChange(tag2, `"legacy"`, ""),
		recordedChange(tag0, `"shared"`, `"beta"`),
		recordedChange(tag1, `"extra"`, `"shared"`),
		recordedChange(`metadata.labels["kluctl.io/tag-10"]`, "", `"api"`),
	)
	ref := mixed.Ref
	ref.Name = "a-adopted"
	cr.Objects = append(cr.Objects, result.ResultObject{BaseObject: result.BaseObject{
		Ref:     ref,
		Changes: []result.Change{recordedChange(dir, "", `""`)},
	}})
	before := cr.DeepCopy()
	wantMetadata := "\nMoved/adopted resources:\n" +
		"  default/ConfigMap/a-adopted\n    Deployment item dir: (unset) → \"\"\n" +
		"  default/ConfigMap/z-app\n    Tags: -extra, -legacy, +api, +beta\n" +
		"    Deployment item dir: apps/legacy → apps/api\n    Discriminator: dev → prod\n"
	wantRegular := "\nChanged objects:\n  default/ConfigMap/z-app\n\nDiff for object default/ConfigMap/z-app\n" +
		"  data.config\n    -old\n    +new\n"
	require.Equal(t, wantMetadata+wantRegular, formatCommandResultText(cr, false, false))
	colored := formatCommandResultText(cr, false, true)
	require.Equal(t, wantMetadata+wantRegular, ansi.Strip(colored))
	require.Contains(t, colored, "\x1b[1;36mMoved/adopted resources:")
	require.Contains(t, colored, "\x1b[31m-legacy")
	require.Contains(t, colored, "\x1b[32m+api")
	require.Contains(t, colored, "\x1b[2mapps/legacy")
	require.Contains(t, colored, "\x1b[1mapps/api")
	wantShort := "\nMoved/adopted resources:\n  default/ConfigMap/a-adopted\n  default/ConfigMap/z-app\n" +
		"\nChanged objects:\n  default/ConfigMap/z-app\n"
	require.Equal(t, wantShort, formatCommandResultText(cr, true, false))
	require.Equal(t, wantShort, ansi.Strip(formatCommandResultText(cr, true, true)))
	require.Equal(t, before, cr)

	raw, err := formatCommandResultYaml(cr)
	require.NoError(t, err)
	var compacted result.CompactedCommandResult
	require.NoError(t, yaml.ReadYamlString(raw, &compacted))
	require.Equal(t, before.Objects, compacted.ToNonCompacted().Objects)
}

func TestCommandResultTextIgnoresTagOrder(t *testing.T) {
	cr := commandResultWithDiff("")
	cr.Objects[0].Changes = []result.Change{
		recordedChange(`metadata.labels["kluctl.io/tag-0"]`, `"api"`, `"prod"`),
		recordedChange(`metadata.labels["kluctl.io/tag-1"]`, `"prod"`, `"api"`),
	}
	require.Empty(t, formatCommandResultText(cr, false, false))
	require.Empty(t, formatCommandResultText(cr, true, false))
	require.Equal(t, 1, cr.BuildSummary().ChangedObjects)
	require.Len(t, cr.BuildDriftDetectionResult().Objects, 1)
}

func TestCommandResultTextMetadataFieldBoundaries(t *testing.T) {
	cr := commandResultWithDiff("")
	paths := []string{
		`spec.template.metadata.labels["kluctl.io/tag-0"]`,
		`metadata.annotations["kluctl.io/skip-delete"]`,
		`metadata.labels["kluctl.io/tag-0-extra"]`,
	}
	cr.Objects[0].Changes = nil
	for _, path := range paths {
		cr.Objects[0].Changes = append(cr.Objects[0].Changes, recordedChange(path, "", `"value"`))
	}
	// The exact tag path is also kept raw if the recorded value isn't a string.
	const badTag = `metadata.labels["kluctl.io/tag-0"]`
	paths = append(paths, badTag)
	cr.Objects[0].Changes = append(cr.Objects[0].Changes, recordedChange(badTag, "", `42`))
	out := formatCommandResultText(cr, false, false)
	require.NotContains(t, out, "Moved/adopted resources")
	for _, path := range paths {
		require.Contains(t, out, "  "+path+"\n")
	}

	cr.Objects[0].Changes = []result.Change{
		recordedChange(`metadata.annotations["kluctl.io/deployment-item-dir"]`, `"old"`, `"new\n\u001b[2A"`),
	}
	out = formatCommandResultText(cr, false, false)
	require.Contains(t, out, `Deployment item dir: old → "new\n\x1b[2A"`)
	require.NotContains(t, out, "\x1b")
}

func TestCommandResultOutputDestinations(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	var stdout, stderr bytes.Buffer
	ctx := WithStdStreams(t.Context(), &stdout, &stderr)
	textPath := filepath.Join(t.TempDir(), "diff.txt")
	yamlPath := filepath.Join(t.TempDir(), "diff.yaml")
	cr := commandResultWithDiff("-old\n+new\n")
	cr.Objects[0].Changes = append(cr.Objects[0].Changes,
		recordedChange(`metadata.labels["kluctl.io/tag-0"]`, `"old"`, `"new"`))
	flags := args.OutputFormatFlags{OutputFormat: []string{"text=-", "text=" + textPath, "yaml=" + yamlPath}}
	require.NoError(t, outputCommandResult2(ctx, flags, cr))

	plain := formatCommandResultText(cr, false, false)
	require.Equal(t, plain, stdout.String())
	require.Empty(t, stderr.String())
	text, err := os.ReadFile(textPath)
	require.NoError(t, err)
	require.Equal(t, plain, string(text))

	var compacted result.CompactedCommandResult
	require.NoError(t, yaml.ReadYamlFile(yamlPath, &compacted))
	require.Equal(t, cr.Objects, compacted.ToNonCompacted().Objects)
}

func TestValidationResultTable(t *testing.T) {
	t.Setenv("COLUMNS", "40")
	vr := &result.ValidateResult{Results: []result.ValidateResultEntry{{
		Ref:     k8s.ObjectRef{Kind: "ConfigMap", Name: "app"},
		Message: "All ready ✓\n" + strings.Repeat("日本語", 16),
	}}}
	got := formatValidateResultText(vr)
	require.Contains(t, got, "| Object ")
	require.Contains(t, got, "| Message ")
	require.Contains(t, got, "ConfigMap/app")
	require.Contains(t, got, "All ready ✓")
	for row := range strings.SplitSeq(got, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(row), 40)
	}
}
