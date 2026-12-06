package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/lib/term"
	"github.com/kluctl/kluctl/lib/yaml"
	"github.com/kluctl/kluctl/v2/cmd/kluctl/args"
	"github.com/kluctl/kluctl/v2/pkg/diff"
	"github.com/kluctl/kluctl/v2/pkg/types/k8s"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
)

func formatCommandResultText(cr *result.CommandResult, short, color bool) string {
	buf := bytes.NewBuffer(nil)

	type movedObject struct {
		ref      string
		metadata objectMetadataChanges
	}
	var newObjects []k8s.ObjectRef
	var changedObjects []k8s.ObjectRef
	var fieldDiffs []result.ChangedObject
	var movedObjects []movedObject
	var deletedObjects []k8s.ObjectRef
	var orphanObjects []k8s.ObjectRef
	var appliedHookObjects []k8s.ObjectRef

	for _, o := range cr.Objects {
		if o.New {
			newObjects = append(newObjects, o.Ref)
		}
		regular, metadata := groupObjectChanges(o.Changes)
		if len(regular) != 0 {
			changedObjects = append(changedObjects, o.Ref)
			if !short {
				fieldDiffs = append(fieldDiffs, result.ChangedObject{Ref: o.Ref, Changes: regular})
			}
		}
		if metadata.hasChanges() {
			movedObjects = append(movedObjects, movedObject{ref: o.Ref.String(), metadata: metadata})
		}
		if o.Deleted {
			deletedObjects = append(deletedObjects, o.Ref)
		}
		if o.Orphan {
			orphanObjects = append(orphanObjects, o.Ref)
		}
		if o.Hook {
			appliedHookObjects = append(appliedHookObjects, o.Ref)
		}
	}

	if len(newObjects) != 0 {
		prettySectionHeading(buf, "New objects:", color)
		prettyObjectRefs(buf, newObjects)
	}
	if len(movedObjects) != 0 {
		slices.SortStableFunc(movedObjects, func(a, b movedObject) int { return strings.Compare(a.ref, b.ref) })
		prettySectionHeading(buf, "Moved/adopted resources:", color)
		for _, o := range movedObjects {
			fmt.Fprintf(buf, "  %s\n", escapeTextControls(o.ref))
			if !short {
				prettyObjectMetadata(buf, o.metadata, color)
			}
		}
	}

	if len(changedObjects) != 0 {
		prettySectionHeading(buf, "Changed objects:", color)
		prettyObjectRefs(buf, changedObjects)

		for _, o := range fieldDiffs {
			buf.WriteByte('\n')
			prettyChanges(buf, o.Ref, o.Changes, color)
		}
	}

	if len(deletedObjects) != 0 {
		prettySectionHeading(buf, "Deleted objects:", color)
		prettyObjectRefs(buf, deletedObjects)
	}

	if len(appliedHookObjects) != 0 {
		prettySectionHeading(buf, "Applied hooks:", color)
		prettyObjectRefs(buf, appliedHookObjects)
	}
	if len(orphanObjects) != 0 {
		prettySectionHeading(buf, "Orphan objects:", color)
		prettyObjectRefs(buf, orphanObjects)
	}

	if len(cr.Warnings) != 0 {
		prettySectionHeading(buf, "Warnings:", color)
		prettyErrors(buf, cr.Warnings)
	}

	if len(cr.Errors) != 0 {
		prettySectionHeading(buf, "Errors:", color)
		prettyErrors(buf, cr.Errors)
	}

	return buf.String()
}

func prettySectionHeading(w io.Writer, heading string, colored bool) {
	if colored {
		style := lipgloss.NewStyle().Bold(true)
		switch heading {
		case "Warnings:":
			style = style.Foreground(lipgloss.Color("208")) // ANSI 256 orange.
		case "Errors:":
			style = style.Foreground(lipgloss.Red)
		default:
			style = style.Foreground(lipgloss.Cyan)
		}
		heading = style.Render(heading)
	}
	fmt.Fprintf(w, "\n%s\n", heading)
}

func prettyObjectMetadata(buf io.Writer, metadata objectMetadataChanges, color bool) {
	plain := lipgloss.NewStyle()
	added, removed, previousDir, nextDir := plain, plain, plain, plain
	if color {
		added = plain.Foreground(lipgloss.Green)
		removed = plain.Foreground(lipgloss.Red)
		previousDir = plain.Faint(true)
		nextDir = plain.Bold(true)
	}

	var tags []string
	for _, tag := range metadata.removedTags {
		tags = append(tags, removed.Render("-"+formatMetadataValue(&tag)))
	}
	for _, tag := range metadata.addedTags {
		tags = append(tags, added.Render("+"+formatMetadataValue(&tag)))
	}
	if len(tags) > 0 {
		fmt.Fprintf(buf, "    Tags: %s\n", strings.Join(tags, ", "))
	}
	for _, field := range metadata.fields {
		before, after := formatMetadataValue(field.before), formatMetadataValue(field.after)
		if field.label == deploymentItemDirLabel {
			before, after = previousDir.Render(before), nextDir.Render(after)
		}
		fmt.Fprintf(buf, "    %s: %s → %s\n", field.label, before, after)
	}
}

func prettyObjectRefs(buf io.StringWriter, refs []k8s.ObjectRef) {
	for _, ref := range refs {
		_, _ = buf.WriteString(fmt.Sprintf("  %s\n", escapeTextControls(ref.String())))
	}
}

func prettyErrors(buf io.StringWriter, errors []result.DeploymentError) {
	for _, e := range errors {
		prefix := ""
		if s := e.Ref.String(); s != "" {
			prefix = fmt.Sprintf("%s: ", escapeTextControls(s))
		}
		_, _ = buf.WriteString(fmt.Sprintf("  %s%s\n", prefix, escapeTextControls(e.Message)))
	}
}

func prettyChanges(buf io.Writer, ref k8s.ObjectRef, changes []result.Change, color bool) {
	heading := lipgloss.NewStyle()
	path := lipgloss.NewStyle().PaddingLeft(2)
	line := lipgloss.NewStyle().PaddingLeft(4).TabWidth(-1)
	added, removed, hunk := line, line, line
	if color {
		heading = heading.Bold(true)
		path = path.Bold(true)
		added = line.Foreground(lipgloss.Green)
		removed = line.Foreground(lipgloss.Red)
		hunk = line.Foreground(lipgloss.Cyan)
	}

	_, _ = fmt.Fprintln(buf, heading.Render("Diff for object "+escapeTextControls(ref.String())))
	for _, c := range changes {
		_, _ = fmt.Fprintln(buf, path.Render(escapeTextControls(c.JsonPath)))
		if c.UnifiedDiff == "" {
			continue
		}
		// Keep unified diff lines intact instead of wrapping them inside table
		// cells. The terminal can wrap them visually without changing the text.
		for text := range strings.SplitSeq(strings.TrimSuffix(c.UnifiedDiff, "\n"), "\n") {
			style := line
			switch {
			case strings.HasPrefix(text, "+"):
				style = added
			case strings.HasPrefix(text, "-"):
				style = removed
			case strings.HasPrefix(text, "@@"):
				style = hunk
			}
			_, _ = fmt.Fprintln(buf, style.Render(escapeTextControls(text)))
		}
	}
}

// Display controls from object data as text, not as terminal instructions.
// In particular, an escape sequence in a diff should be visible as a change.
func escapeTextControls(s string) string {
	var out strings.Builder
	start := 0
	for i, r := range s {
		if r == '\t' || r == '\n' || !unicode.IsControl(r) {
			continue
		}
		out.WriteString(s[start:i])
		quoted := strconv.QuoteRune(r)
		out.WriteString(quoted[1 : len(quoted)-1])
		start = i + utf8.RuneLen(r)
	}
	if start == 0 {
		return s
	}
	out.WriteString(s[start:])
	return out.String()
}

func formatCommandResultYaml(cr *result.CommandResult) (string, error) {
	b, err := yaml.WriteYamlString(cr.ToCompacted())
	if err != nil {
		return "", err
	}
	return b, nil
}

func formatCommandResult(cr *result.CommandResult, format string, short, color bool) (string, error) {
	switch format {
	case "text":
		return formatCommandResultText(cr, short, color), nil
	case "yaml":
		return formatCommandResultYaml(cr)
	default:
		return "", fmt.Errorf("invalid format: %s", format)
	}
}

func prettyValidationResults(buf io.Writer, results []result.ValidateResultEntry) {
	t := table.New().
		Headers("Object", "Message").
		Border(lipgloss.ASCIIBorder()).BorderRow(true).
		Width(max(20, term.GetWidth())).FitContent().
		StyleFunc(func(_, _ int) lipgloss.Style { return lipgloss.NewStyle().Padding(0, 1) })
	for _, e := range results {
		t.Row(escapeTextControls(e.Ref.String()), escapeTextControls(e.Message))
	}
	_, _ = fmt.Fprintln(buf, t.Render())
}

func formatValidateResultText(vr *result.ValidateResult) string {
	buf := bytes.NewBuffer(nil)

	if len(vr.Warnings) != 0 {
		buf.WriteString("\nValidation Warnings:\n")
		prettyErrors(buf, vr.Warnings)
	}

	if len(vr.Errors) != 0 {
		if buf.Len() != 0 {
			buf.WriteString("\n")
		}
		buf.WriteString("Validation Errors:\n")
		prettyErrors(buf, vr.Errors)
	}

	if len(vr.Results) != 0 {
		if buf.Len() != 0 {
			buf.WriteString("\n")
		}
		buf.WriteString("Results:\n")
		prettyValidationResults(buf, vr.Results)
	}

	return buf.String()
}

func formatValidateResultYaml(vr *result.ValidateResult) (string, error) {
	b, err := yaml.WriteYamlString(vr)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func formatValidateResult(vr *result.ValidateResult, format string) (string, error) {
	switch format {
	case "text":
		return formatValidateResultText(vr), nil
	case "yaml":
		return formatValidateResultYaml(vr)
	default:
		return "", fmt.Errorf("invalid validation result format: %s", format)
	}
}

func outputHelper(ctx context.Context, output []string, cb func(format string, color bool) (string, error)) error {
	if len(output) == 0 {
		output = []string{"text"}
	}
	stdout, _ := getStdStreams(ctx)
	flags, _ := ctx.Value(cobraGlobalFlagsKey{}).(*GlobalFlags)
	stdoutColor := colorEnabled(stdout, flags != nil && flags.NoColor)
	for _, o := range output {
		s := strings.SplitN(o, "=", 2)
		format := s[0]
		var path *string
		if len(s) > 1 {
			path = &s[1]
		}
		color := format == "text" && stdoutColor && (path == nil || *path == "-")
		r, err := cb(format, color)
		if err != nil {
			return err
		}

		err = outputResult(ctx, path, r)
		if err != nil {
			return err
		}
	}
	return nil
}

func outputCommandResult(ctx context.Context, cmdCtx *commandCtx, flags args.OutputFormatFlags, cr *result.CommandResult, writeToResultStore bool) error {
	cr.Id = cmdCtx.resultId
	cr.Command.Initiator = result.CommandInititiator_CommandLine

	if !flags.NoObfuscate {
		var obfuscator diff.Obfuscator
		err := obfuscator.ObfuscateResult(cr)
		if err != nil {
			return err
		}
	}

	var resultStoreErr error
	if writeToResultStore && cmdCtx.resultStore != nil {
		s := status.Start(ctx, "Writing command result")
		defer s.Failed()

		didWarn := false
		if cr.ClusterInfo.ClusterId == "" {
			warning := "failed to determine cluster ID due to missing get/list permissions for the kube-system namespace. This might result in follow up issues in regard to cluster differentiation stored command results"
			cr.Warnings = append(cr.Warnings, result.DeploymentError{
				Message: warning,
			})
			status.Warning(ctx, warning)
			didWarn = true
		}

		resultStoreErr = cmdCtx.resultStore.WriteCommandResult(cr)
		if resultStoreErr != nil {
			s.FailedWithMessagef("Failed to write result to result store: %s", resultStoreErr.Error())
		} else {
			if didWarn {
				s.Warning()
			} else {
				s.Success()
			}
		}
	}
	err := outputCommandResult2(ctx, flags, cr)
	if err == nil && resultStoreErr != nil {
		return resultStoreErr
	}
	return err
}

func outputCommandResult2(ctx context.Context, flags args.OutputFormatFlags, cr *result.CommandResult) error {
	status.Flush(ctx)
	err := outputHelper(ctx, flags.OutputFormat, func(format string, color bool) (string, error) {
		return formatCommandResult(cr, format, flags.ShortOutput, color)
	})
	status.Flush(ctx)
	return err
}

func outputValidateResult(ctx context.Context, cmdCtx *commandCtx, output []string, vr *result.ValidateResult) error {
	vr.Id = cmdCtx.resultId

	return outputValidateResult2(ctx, output, vr)
}

func outputValidateResult2(ctx context.Context, output []string, vr *result.ValidateResult) error {
	status.Flush(ctx)

	err := outputHelper(ctx, output, func(format string, _ bool) (string, error) {
		return formatValidateResult(vr, format)
	})
	status.Flush(ctx)
	return err
}

func outputYamlResult(ctx context.Context, output []string, result interface{}, multiDoc bool) error {
	status.Flush(ctx)

	var s string
	if multiDoc {
		l, ok := result.([]interface{})
		if !ok {
			return fmt.Errorf("object is not a list")
		}
		x, err := yaml.WriteYamlAllString(l)
		if err != nil {
			return err
		}
		s = x
	} else {
		x, err := yaml.WriteYamlString(result)
		if err != nil {
			return err
		}
		s = x
	}
	return outputResult2(ctx, output, s)
}

func outputResult(ctx context.Context, f *string, result string) error {
	// Deliver pending status records before publishing the command result.
	status.Flush(ctx)

	var w io.Writer
	w = getStdout(ctx)
	if f != nil && *f != "-" {
		f, err := os.Create(*f)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	_, err := w.Write([]byte(result))
	return err
}

func outputResult2(ctx context.Context, output []string, result string) error {
	if len(output) == 0 {
		output = []string{"-"}
	}
	for _, o := range output {
		err := outputResult(ctx, &o, result)
		if err != nil {
			return err
		}
	}
	return nil
}
