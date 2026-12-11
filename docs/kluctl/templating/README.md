<!-- This comment is uncommented when auto-synced to www-kluctl.io

---
title: "Templating"
linkTitle: "Templating"
weight: 40
description: >
    Templating Engine.
---
-->

## Table of Contents

1. [Predefined Variables](./predefined-variables.md)
2. [Variable Sources](./variable-sources.md)
3. [Filters](./filters.md)
4. [Functions](./functions.md)

# Templating

kluctl uses a Jinja2 Templating engine to pre-process/render every involved configuration file and resource before
actually interpreting it. Only files that are explicitly excluded via [.templateignore files](#templateignore)
are not rendered via Jinja2.

Generally, everything that is possible with Jinja2 is possible in kluctl configuration/resources. Please
read into the [Jinja2 documentation](https://jinja.palletsprojects.com/en/3.1.x/templates/) to understand what exactly
is possible and how to use it.

## Experimental MiniJinja engine

Future Kluctl releases will ship without Python Jinja2. To prepare for the switch, try rendering your existing projects
with `--experimental-minijinja` and compare the results with the default engine:

```sh
kluctl render --experimental-minijinja --offline-kubernetes --print-all
```

The flag is also available on `kluctl controller run` for GitOps deployments. You can set
`KLUCTL_EXPERIMENTAL_MINIJINJA=true` instead of passing the flag. Python Jinja2 is still the default for now;
`--use-system-python` has no effect when MiniJinja is enabled.

When Python Jinja2 is selected, Kluctl also tries rendering with MiniJinja. If MiniJinja fails or produces
semantically different YAML, Kluctl warns and still uses the Python Jinja2 output. The warning lists up to five
structural differences, including YAML field paths, changed types, and fields present in only one engine's output.
The warnings include YAML keys, but not field values or raw renderer errors. YAML formatting alone does not trigger a warning.

[MiniJinja for Go](https://github.com/mitsuhiko/minijinja/tree/main/minijinja-go) implements the Jinja template language,
but it is not an exact replacement for Python Jinja2. See [Filters](./filters.md#built-in-filters) for filter availability
and [Functions](./functions.md) for globals, [supported string methods](./functions.md#string-methods), and time
arithmetic. JSON and YAML serialization can produce different text, and some Python-specific methods and extensions
are not available.

## .templateignore
In some cases it is required to exclude specific files from templating, for example when the contents conflict with
the used template engine (e.g. Go templates conflict with Jinja2 and cause errors). In such cases, you can place
a `.templateignore` beside the excluded files or into a parent folder of it. The contents/format of the `.templateignore`
file is the same as you would use in a `.gitignore` file.

## Includes and imports
Standard Jinja2 [includes](https://jinja.palletsprojects.com/en/3.1.x/templates/#include) and
[imports](https://jinja.palletsprojects.com/en/3.1.x/templates/#import) can be used in all templates.

The path given to include/import is searched in the directory of the root template and all it's parent directories up
until the project root. Please note that the search path is not altered in included templates, meaning that it will
always search in the same directories even if an include happens inside a file that was included as well.

To include/import a file relative to the currently rendered file (which is not necessarily the root template), prefix
the path with `./`, e.g. use `{% include "./my-relative-file.j2" %}"`.

## Macros

[Jinja2 macros](https://jinja.palletsprojects.com/en/3.1.x/templates/#macros) are fully supported. When writing
macros that produce yaml resources, you must use the `---` yaml separator in case you want to produce multiple resources
in one go.

## Why no Go Templating

kluctl started as a python project and was then migrated to be a Go project. In the python world, Jinja2 is the obvious
choice when it comes to templating. In the Go world, of course Go Templates would be the first choice.

When the migration to Go was performed, it was a conscious and opinionated decision to stick with Jinja2 templating.
The reason is that I (@codablock) believe that Go Templates are hard to read and write and at the same time quite limited
in their features (without extensive work). It never felt natural to write Go Templates.

This "feeling" was confirmed by multiple users of kluctl when it started and users described as "relieving" to not
be forced to use Go Templates.

The above is my personal experience and opinion. I'm still quite open for contributions in regard to Go Templating
support, as long as Jinja2 support is kept.
