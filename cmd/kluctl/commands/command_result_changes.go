package commands

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/kluctl/kluctl/v2/pkg/types/result"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/util/sets"
)

var tagChangePath = regexp.MustCompile(`^metadata\.labels\["kluctl\.io/tag-[0-9]+"\]$`)

const deploymentItemDirLabel = "Deployment item dir"

type metadataFieldChange struct {
	label         string
	before, after *string
}

type objectMetadataChanges struct {
	removedTags, addedTags []string
	fields                 []metadataFieldChange
}

func (m objectMetadataChanges) hasChanges() bool {
	return len(m.removedTags) != 0 || len(m.addedTags) != 0 || len(m.fields) != 0
}

// groupObjectChanges derives a text view without modifying the recorded changes.
// Keep the path and tag set rules in sync with the WebUI resource-change-view.ts.
func groupObjectChanges(changes []result.Change) (regular []result.Change, metadata objectMetadataChanges) {
	var oldTags, newTags sets.Set[string]
	for _, c := range changes {
		var label string
		switch c.JsonPath {
		case `metadata.annotations["kluctl.io/deployment-item-dir"]`:
			label = deploymentItemDirLabel
		case `metadata.labels["kluctl.io/discriminator"]`:
			label = "Discriminator"
		default:
			if !tagChangePath.MatchString(c.JsonPath) {
				regular = append(regular, c)
				continue
			}
		}

		before, beforeOK := metadataString(c.OldValue)
		after, afterOK := metadataString(c.NewValue)
		if !beforeOK || !afterOK || (before == nil && after == nil) {
			regular = append(regular, c)
			continue
		}
		if label != "" {
			if before == nil || after == nil || *before != *after {
				metadata.fields = append(metadata.fields, metadataFieldChange{label: label, before: before, after: after})
			}
			continue
		}

		if before != nil {
			if oldTags == nil {
				oldTags = sets.New[string]()
			}
			oldTags.Insert(*before)
		}
		if after != nil {
			if newTags == nil {
				newTags = sets.New[string]()
			}
			newTags.Insert(*after)
		}
	}

	metadata.removedTags = sets.List(oldTags.Difference(newTags))
	metadata.addedTags = sets.List(newTags.Difference(oldTags))
	slices.SortStableFunc(metadata.fields, func(a, b metadataFieldChange) int { return strings.Compare(a.label, b.label) })
	return regular, metadata
}

func metadataString(v *apiextensionsv1.JSON) (*string, bool) {
	if v == nil {
		return nil, true
	}
	var s *string
	err := json.Unmarshal(v.Raw, &s)
	return s, err == nil && s != nil
}

func formatMetadataValue(v *string) string {
	if v == nil {
		return "(unset)"
	}
	if *v == "" || *v == "(unset)" || strings.ContainsAny(*v, `,"\`) || strings.ContainsFunc(*v, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r)
	}) {
		return strconv.Quote(*v)
	}
	return *v
}
