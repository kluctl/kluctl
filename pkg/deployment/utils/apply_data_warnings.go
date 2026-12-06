package utils

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
)

// managedDataKeys reads the FieldsV1 entries for a granular map. Keys can
// contain dots, so they must be matched literally, not as JSON paths.
func managedDataKeys(obj *uo.UnstructuredObject, field string, kluctlApply bool) map[string]bool {
	keys := map[string]bool{}
	for _, entry := range obj.GetK8sManagedFields() {
		manager, _, _ := entry.GetNestedString("manager")
		operation, _, _ := entry.GetNestedString("operation")
		fieldsType, _, _ := entry.GetNestedString("fieldsType")
		subresource, _, _ := entry.GetNestedString("subresource")
		if manager == "" || fieldsType != "FieldsV1" || subresource != "" {
			continue
		}
		if kluctlApply != (manager == "kluctl" && operation == "Apply") {
			continue
		}
		fields, found, _ := entry.GetNestedObject("fieldsV1", "f:"+field)
		if found && fields != nil {
			for path := range fields.Object {
				if key, ok := strings.CutPrefix(path, "f:"); ok {
					keys[key] = true
				}
			}
		}
	}
	return keys
}

func (a *ApplyUtil) warnRetainedDataKeys(desired, remote, applied *uo.UnstructuredObject) {
	if remote == nil {
		return
	}
	ref := desired.GetK8sRef()
	if ref.Group != "" || (ref.Kind != "ConfigMap" && ref.Kind != "Secret") {
		return
	}
	fields := []string{"data"}
	if ref.Kind == "ConfigMap" {
		fields = append(fields, "binaryData")
	}
	for _, field := range fields {
		previouslyOwned := managedDataKeys(remote, field, true)
		if len(previouslyOwned) == 0 {
			continue
		}
		stillOwnedByOthers := managedDataKeys(applied, field, false)
		for _, key := range slices.Sorted(maps.Keys(previouslyOwned)) {
			if !stillOwnedByOthers[key] {
				continue
			}
			if _, present, _ := applied.GetNestedField(field, key); !present {
				continue
			}
			if _, wanted, _ := desired.GetNestedField(field, key); wanted {
				continue
			}
			if ref.Kind == "Secret" {
				// The API server merges stringData into data on write.
				if _, wanted, _ := desired.GetNestedField("stringData", key); wanted {
					continue
				}
			}
			a.HandleWarning(ref, fmt.Errorf("%s[%q] was omitted from the manifest but remains managed by another field manager", field, key))
		}
	}
}
