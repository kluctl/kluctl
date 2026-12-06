import { renderToStaticMarkup } from "react-dom/server"
import { expect, test, vi } from "vitest"
import { type Change, DriftedObject } from "@/models"
import { Changes } from "./diagnostics"

vi.mock("@/api", () => ({ socketUrl: vi.fn() }))

const dir = 'metadata.annotations["kluctl.io/deployment-item-dir"]'
const discriminator = 'metadata.labels["kluctl.io/discriminator"]'
const tag = (index: number) => `metadata.labels["kluctl.io/tag-${index}"]`
const change = (
  jsonPath: string,
  oldValue?: string,
  newValue?: string
): Change => ({
  type:
    oldValue === undefined
      ? "insert"
      : newValue === undefined
        ? "delete"
        : "update",
  jsonPath,
  oldValue,
  newValue,
})

function renderChanges(...changes: Change[]) {
  const object = new DriftedObject({
    ref: {
      kind: "ConfigMap",
      name: "app",
      namespace: "default",
      version: "v1",
    },
    changes,
    lastResourceVersion: "1",
  })
  return renderToStaticMarkup(<Changes objects={[object]} />)
}

test("groups metadata and regular diffs in one resource row", () => {
  const markup = renderChanges(
    change(tag(0), "api", "prod"),
    change(tag(1), "legacy", "api"),
    change(dir, "apps/legacy", "apps/api"),
    change(discriminator, "dev", "prod"),
    change("data.mode", "old", "new")
  )
  expect(markup).toContain(
    'text-cyan-800 dark:text-cyan-300">Moved/adopted resources'
  )
  expect(markup).toContain('data-tone="bad">-legacy</span>')
  expect(markup).toContain('data-tone="good">+prod</span>')
  expect(markup).toContain(
    '<span class="text-muted-foreground">apps/legacy</span> → '
  )
  expect(markup).toContain('<strong class="font-semibold">apps/api</strong>')
  expect(markup).toContain("dev → prod")
  expect(markup).toContain("data.mode")
  expect(markup).not.toContain("kluctl.io/")
  expect(markup.match(/<summary\b/g)).toHaveLength(1)
})

test("distinguishes a missing assignment from an empty value", () => {
  const markup = renderChanges(
    change(dir, undefined, "apps/api"),
    change(discriminator, "", "prod")
  )
  expect(markup).toContain("Moved/adopted resources")
  expect(markup).toContain(
    '(unset)</span> → <strong class="font-semibold">apps/api</strong>'
  )
  expect(markup).toContain("&quot;&quot; → prod")
  expect(markup).toContain(">Changed<")
  expect(markup).not.toContain("No field diff was recorded")
})

test("keeps a pure tag reorder inspectable without a move badge", () => {
  const markup = renderChanges(
    change(tag(0), "api", "prod"),
    change(tag(1), "prod", "api")
  )
  expect(markup).toContain(">Changed<")
  expect(markup).toContain("Only tag order changed")
  expect(markup).toContain("kluctl.io/tag-0")
  expect(markup).toContain("kluctl.io/tag-1")
  expect(markup).not.toContain("Moved/adopted resources")
  expect(markup).not.toContain("No field diff was recorded")
})

test("leaves lookalike paths and unrecognized values in the regular diff", () => {
  const markup = renderChanges(
    change(`spec.template.${tag(0)}`, "one", "two"),
    change('metadata.annotations["kluctl.io/skip-delete"]', undefined, "true"),
    change('metadata.labels["kluctl.io/tag-0-extra"]', undefined, "one"),
    { type: "insert", jsonPath: tag(1), newValue: 42 }
  )
  expect(markup).toContain("spec.template.metadata.labels")
  expect(markup).toContain("kluctl.io/skip-delete")
  expect(markup).toContain("kluctl.io/tag-0-extra")
  expect(markup).toContain("kluctl.io/tag-1")
  expect(markup).not.toContain("Moved/adopted resources")
})
