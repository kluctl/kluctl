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
	require.Equal(t, "\nChanged objects:\n  default/ConfigMap/app\n", formatCommandResultText(cr, true, true))
}

func TestCommandResultTextDoesNotEmitObjectControlSequences(t *testing.T) {
	cr := commandResultWithDiff("-old\r\n+\x1b[2Anew\n")
	got := formatCommandResultText(cr, false, false)
	require.Equal(t, got, ansi.Strip(got))
	require.Contains(t, got, "    -old\\r\n    +\\x1b[2Anew\n")
}

func TestCommandResultOutputDestinations(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	var stdout, stderr bytes.Buffer
	ctx := WithStdStreams(t.Context(), &stdout, &stderr)
	textPath := filepath.Join(t.TempDir(), "diff.txt")
	yamlPath := filepath.Join(t.TempDir(), "diff.yaml")
	cr := commandResultWithDiff("-old\n+new\n")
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
