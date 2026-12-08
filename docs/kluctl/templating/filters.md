<!-- This comment is uncommented when auto-synced to www-kluctl.io

---
title: "Filters"
linkTitle: "Filters"
weight: 3
description: >
    Available filters.
---
-->

# Filters

Apply a filter with `|`, for example `{{ name | lower }}`. Filters can be chained and can take arguments:
`{{ name | trim | lower | replace(' ', '-') }}`. For the method syntax (`name.lower()`), see
[String methods](./functions.md#string-methods).

Kluctl provides the filters below in both Python Jinja2 and the
[experimental MiniJinja engine](./README.md#experimental-minijinja-engine). The
[built-in filter list](#built-in-filters) shows which other filters each engine provides.

## Kluctl filters

### b64encode
Encodes the input value as base64. Example: `{{ "test" | b64encode }}` will result in `dGVzdA==`.

### b64decode
Decodes Base64 into UTF-8 text. Example: `{{ 'dGVzdA==' | b64decode }}` returns `test`.

### from_yaml
Parses a YAML document and returns its value (a mapping, list, scalar, or `none`). This also works for JSON:
`{{ ('{"enabled": true}' | from_yaml).enabled }}`.

### to_yaml
Converts a variable/object into its yaml representation. Please note that in most cases the resulting string will not
be properly indented, which will require you to also use the `indent` filter. Example:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config
data:
  config.yaml: |
    {{ my_config | to_yaml | indent(4) }}
```

### to_json
Same as `to_yaml`, but with json as output. Please note that json is always valid yaml, meaning that you can also use
`to_json` in yaml files. Consider the following example:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-deployment
spec:
  template:
    spec:
      containers:
      - name: c1
        image: my-image
        env: {{ my_list_of_env_entries | to_json }}
```

This would render json into a yaml file, which is still a valid yaml file. Compare this to how this would have to be
solved with `to_yaml`:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-deployment
spec:
  template:
    spec:
      containers:
      - name: c1
        image: my-image
        env:
          {{ my_list_of_env_entries | to_yaml | indent(10) }}
```

The required indention filter is the part that makes this error-prone and hard to maintain. Consider using `to_json`
whenever you can.

### render
Renders a string as a template. Prefer the global [render function](./functions.md#renderstring) instead of this
filter, especially when using local variables in Python Jinja2.

### sha256(digest_len)
Calculates the sha256 digest of the input string. Example:
```
{{ "some-string" | sha256 }}
```

`digest_len` is an optional parameter that allows to limit the length of the returned hex digest. Example:
```
{{ "some-string" | sha256(6) }}
```

### slugify
Converts text to a slug. For example, `{{ 'Schöne Äpfel' | slugify }}` returns `schone-apfel`.
Pass options as keyword arguments, for example `{{ title | slugify(separator='_', max_length=32) }}`.

| Option | Default | Description |
| --- | --- | --- |
| `separator` | `'-'` | Separates words. |
| `lowercase` | `true` | Lowercases the slug. |
| `allow_unicode` | `false` | Keeps Unicode letters and numbers instead of transliterating to ASCII. |
| `max_length` | `0` | Limits the slug length; `0` means no limit. |
| `word_boundary` | `false` | Prefers whole words when truncating. |
| `save_order` | `false` | Preserves word order when truncating at word boundaries. |
| `stopwords` | `[]` | Removes the listed words. |
| `regex_pattern` | `none` | Overrides the pattern matching characters to remove or replace with separators. |
| `replacements` | `[]` | Applies literal replacements given as pairs of strings. |
| `replacement_stage` | `'both'` | Runs replacements before cleanup (`'pre'`), after cleanup (`'post'`), or at both stages. |
| `entities` | `true` | Decodes named HTML entities. |
| `decimal` | `true` | Decodes decimal HTML character references. |
| `hexadecimal` | `true` | Decodes hexadecimal HTML character references. |

Python Jinja2 uses [python-slugify](https://github.com/un33k/python-slugify), which also accepts `backend` and
`algorithm`. MiniJinja uses Go's transliteration and regular expression implementation, so output and accepted
patterns can differ.

## Built-in filters

Filters with the same name can differ in their accepted arguments and output between engines. See the
[Python Jinja2 filter reference](https://jinja.palletsprojects.com/en/3.1.x/templates/#list-of-builtin-filters)
for Python Jinja2 signatures. The MiniJinja inventory below is based on the built-ins registered by the Go engine
that Kluctl ships.

### Available in both engines

| Filter | Description |
| --- | --- |
| `abs` | Returns the absolute value of a number. |
| `attr` | Looks up a named attribute. |
| `batch` | Groups items into batches of a given size. |
| `capitalize` | Capitalizes the first character and lowercases the rest. |
| `default`, `d` | Supplies a fallback for an undefined value; optionally also for falsey values. |
| `dictsort` | Sorts a mapping's key-value pairs by key or value. |
| `escape`, `e` | Escapes text for HTML. |
| `first` | Returns the first item. |
| `float` | Converts a value to a floating-point number. |
| `format` | Applies printf-style formatting. |
| `groupby` | Groups items by the value of an attribute. |
| `indent` | Indents lines of text. |
| `int` | Converts a value to an integer. |
| `items` | Iterates over a mapping's key-value pairs. |
| `join` | Joins items into a string with a separator. |
| `last` | Returns the last item. |
| `length`, `count` | Returns the number of items or the length of a string. |
| `list` | Converts an iterable to a list. |
| `lower` | Converts text to lowercase. |
| `map` | Looks up an attribute or applies a filter to each item. |
| `max` | Returns the largest item. |
| `min` | Returns the smallest item. |
| `pprint` | Formats a value for debugging. |
| `reject` | Excludes items that pass a test. |
| `rejectattr` | Excludes items whose attribute passes a test. |
| `replace` | Replaces occurrences of one substring with another. |
| `reverse` | Reverses the order of items or characters. |
| `round` | Rounds a number to a given precision. |
| `safe` | Marks text as safe from automatic HTML escaping. |
| `select` | Keeps items that pass a test. |
| `selectattr` | Keeps items whose attribute passes a test. |
| `slice` | Divides items into a given number of groups. |
| `sort` | Sorts items. |
| `string` | Converts a value to text. |
| `sum` | Adds the items in an iterable. |
| `title` | Converts text to title case. |
| `tojson` | Serializes a value as JSON using the engine's built-in JSON filter. This is distinct from Kluctl's [`to_json`](#to_json). |
| `trim` | Removes leading and trailing whitespace or specified characters. |
| `unique` | Removes duplicate items. |
| `upper` | Converts text to uppercase. |
| `urlencode` | URL-encodes text or query parameters. |

### Python Jinja2 only

| Filter | Description |
| --- | --- |
| `center` | Centers text in a field of a given width. |
| `filesizeformat` | Formats a byte count as a human-readable file size. |
| `forceescape` | Escapes text for HTML even if it is marked safe. |
| `random` | Picks a random item from a sequence. |
| `striptags` | Removes HTML tags and normalizes whitespace. |
| `truncate` | Shortens text and adds an ending such as `...`. |
| `urlize` | Converts recognized URLs and email addresses to HTML links. |
| `wordcount` | Counts words in text. |
| `wordwrap` | Wraps text to a given line width. |
| `xmlattr` | Formats mapping entries as escaped XML or HTML attributes. |

### MiniJinja only

| Filter | Description |
| --- | --- |
| `bool` | Converts a value to `true` or `false` using template truthiness rules. |
| `chain` | Concatenates iterables. When all inputs are mappings, later values override earlier ones for duplicate keys. |
| `lines` | Splits text on LF or CRLF line endings and removes those endings. |
| `split` | Splits text on whitespace or on a supplied separator. For example, `{{ 'a:b:c' \| split(':', 1) }}` yields `['a', 'b:c']`. |
| `zip` | Groups corresponding items from several iterables, stopping at the shortest input. |
