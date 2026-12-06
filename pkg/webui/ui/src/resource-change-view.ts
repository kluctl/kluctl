import type { Change } from "@/models"

const tagChangePath = /^metadata\.labels\["kluctl\.io\/tag-[0-9]+"\]$/

type MetadataField = {
  label: "Deployment item dir" | "Discriminator"
  before: string
  after: string
}

function formatValue(value: string | undefined) {
  if (value === undefined) return "(unset)"
  return value === "" || value === "(unset)" || /[\s,"\\\p{C}]/u.test(value)
    ? JSON.stringify(value)
    : value
}

// Keep the path and tag set rules in sync with the CLI's groupObjectChanges.
export function resourceChangeView(changes: readonly Change[] = []) {
  const regular: Change[] = []
  const metadata: MetadataField[] = []
  const tagChanges: Change[] = []
  const oldTags = new Set<string>()
  const newTags = new Set<string>()

  for (const change of changes) {
    const { jsonPath, oldValue: before, newValue: after } = change
    const label =
      jsonPath === 'metadata.annotations["kluctl.io/deployment-item-dir"]'
        ? "Deployment item dir"
        : jsonPath === 'metadata.labels["kluctl.io/discriminator"]'
          ? "Discriminator"
          : undefined
    if (
      (!label && !tagChangePath.test(jsonPath)) ||
      (before !== undefined && typeof before !== "string") ||
      (after !== undefined && typeof after !== "string") ||
      (before === undefined && after === undefined)
    ) {
      regular.push(change)
      continue
    }

    if (label) {
      if (before !== after) {
        metadata.push({
          label,
          before: formatValue(before),
          after: formatValue(after),
        })
      }
    } else {
      tagChanges.push(change)
      if (before !== undefined) oldTags.add(before)
      if (after !== undefined) newTags.add(after)
    }
  }

  const removedTags = [...oldTags]
    .filter((tag) => !newTags.has(tag))
    .sort()
    .map(formatValue)
  const addedTags = [...newTags]
    .filter((tag) => !oldTags.has(tag))
    .sort()
    .map(formatValue)
  metadata.sort((a, b) => a.label.localeCompare(b.label))
  const hasMetadataChanges = !!(
    metadata.length ||
    removedTags.length ||
    addedTags.length
  )

  return {
    regular,
    metadata,
    removedTags,
    addedTags,
    hasMetadataChanges,
    tagOrderChanges: !regular.length && !hasMetadataChanges ? tagChanges : [],
  }
}
