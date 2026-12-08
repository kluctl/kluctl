<!-- This comment is uncommented when auto-synced to www-kluctl.io

---
title: "Functions"
linkTitle: "Functions"
weight: 4
description: >
    Available functions.
---
-->

# Functions

Call a global function by name, for example `{{ get_var('app.name', 'demo') }}`. Kluctl provides the functions below
in both Python Jinja2 and the [experimental MiniJinja engine](./README.md#experimental-minijinja-engine), except
where noted. See also [built-in globals](#built-in-globals), [string methods](#string-methods), and
[dictionary methods](#dictionary-methods).

## Kluctl functions

### load_template(path, **vars)
Renders a template file with the current context and returns the result as a string. Additional keyword arguments
supply or override variables for that render:

```jinja2
{{ load_template('file.yaml', app_name='demo') }}
```

`load_template` uses the same path searching rules as [includes/imports](./README.md#includes-and-imports).
In Python Jinja2, pass loop variables explicitly if the loaded template needs them, or use the workaround under
[`get_var`](#get_varpath-default).

### load_sha256(path, digest_len)
Loads the given file into memory, renders it and calculates the sha256 hash of the result.

The path is resolved as in `load_template`. During the render used to compute the digest, nested `load_sha256` calls
return a placeholder to avoid recursion. This lets a template include its own digest, for example:

```
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config-{{ load_sha256("configmap.yaml") }}
data:
```

`digest_len` is an optional parameter that allows to limit the length of the returned hex digest.

### load_latest_git_commit(path, sha_len)
Finds the Git repository containing the file and returns the SHA-1 of the latest commit that touched that file as a hex string.

The filename given to `load_latest_git_commit` is treated the same as in `load_template` and `load_sha256`.

```
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config-{{ load_latest_git_commit("configmap.yaml") }}
data:
```

`sha_len` is an optional parameter that allows to limit the length of the returned hex digest.

### load_base64(path, width)
Loads the given file into memory and returns the base64 representation of the binary data.
The width parameter is optional and causes `load_base64` to wrap the base64 string into a multiline string.

The filename given to `load_base64` is treated the same as in `load_template`.

This function is useful if you need to include binary data in your deployment. For example:

```
apiVersion: v1
kind: Secret
metadata:
  name: my-secret
data:
  binarySecret: "{{ load_base64("secret.bin") }}"
```

To use wrapped base64, use:

```
apiVersion: v1
kind: Secret
metadata:
  name: my-secret
data:
  binarySecret: |
    {{ load_base64("large-secret.bin", width=76) | indent(4) }}
```

### get_var(path, default)
Looks up a value in the current template context using a
[JSON Path](https://goessner.net/articles/JsonPath/). Let's assume you currently have these variables defined
(e.g. via [vars](../deployments/deployment-yml.md#vars-deployment-project)):
```yaml
my:
  deep:
    var: value
```
Then `{{ get_var('my.deep.var', 'my-default') }}` would return `value`.
When any of the elements inside the field path are non-existent, the given default value is returned instead.

Pass a list of paths to return the first match. A path that resolves to `none` is still a match. If no path matches
and no default is supplied, the result is `none`. A single path must not match multiple values. For example,
`{{ get_var(['non.existing.var', 'my.deep.var'], 'my-default') }}` also returns `value`.

In Python Jinja2, loop variables are not always visible to context-aware helpers such as `get_var` (see
[Jinja issue #1478](https://github.com/pallets/jinja/issues/1478)). As a workaround, assign the loop variable to a local variable:

```
{% set list=[{x: "a"}, {x: "b"}, {x: "c"}] %}
{% for e in list %}
{% set e=e %} <-- this is the workaround
{{ get_var('e.x') }}
{% endfor %}
```

### merge_dict(a, b, clone=true)
Recursively merges `b` into `a`, with values from `b` taking precedence, and returns the merged mapping. By default,
`a` is copied first. Pass `clone=false` to update `a` in place.

### update_dict(a, b)
Recursively merges `b` into `a` in place and returns an empty string.

### raise(msg)
Stops rendering with an error containing the given message.

### render(string)
Renders the input string as a template with the current context. Example:
```
{% set a="{{ my_var }}" %}
{{ render(a) }}
```

For the Python Jinja2 loop variable limitation, see [`get_var`](#get_varpath-default).

### debug_print(msg)
Prints a line prefixed with `debug_print:` to stderr without adding text to the rendered output.

### images.get_image(image)
Returns a placeholder for an image reference so Kluctl can apply image overrides during deployment rendering. See
[Images](../deployments/images.md#imagesget_image) for usage.

### Version helpers

These functions return version selector expressions as strings. They do not look up or compare versions during
rendering.

| Function | Example result |
| --- | --- |
| `version.semver(allow_no_nums=false)` | `version.semver()` returns `semver(allow_no_nums=False)`. |
| `version.prefix(s, suffix=none)` | `version.prefix('v', suffix='-rc')` returns `prefix("v", suffix="-rc")`. |
| `version.number()` | Returns `number()`. |
| `version.regex(r)` | `version.regex('.*')` returns `regex(".*")`. |

### time.now()
Returns the current local time. The returned object has the following members:

| member                        | description                                                                                                                                                                        |
|-------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| t.as_timezone(tz)             | Converts and returns the time `t` in the given timezone. Example: <br/>`{{ time.now().as_timezone("Europe/Berlin") }}`                                                             |
| t.weekday()                   | Returns the time's weekday. 0 means Monday and 6 means Sunday.                                                                                                                     |
| t.hour()                      | Returns the time's hour from 0-23.                                                                                                                                                 |
| t.minute()                    | Returns the time's minute from 0-59.                                                                                                                                               |
| t.second()                    | Returns the time's second from 0-59.                                                                                                                                               |
| t.nanosecond()                | Returns the time's nanosecond from 0-999999999.                                                                                                                                    |
| `t + delta` / `t.add(delta)` | Adds a duration in microseconds (Python Jinja2 / MiniJinja, respectively). |
| `t - delta` / `t.subtract(delta)` | Subtracts a duration in microseconds (Python Jinja2 / MiniJinja, respectively). |
| t1 < t2<br/>t1 >= t2<br/> ... | Time objects can be compared to other time objects. Example:<br/>`{% if time.now() < time.parse_iso("2022-10-01T10:00") %}...{% endif %}`<br/>All logical operators are supported. |

### time.utcnow()
Returns the current time in UTC.
The object has the same members as described in [time.now()](#timenow).

### time.parse_iso(iso_time_str)
Parses an ISO 8601 date or date-time string, for example `time.parse_iso('2023-01-02T03:04:05Z')`.
The object has the same members as described in [time.now()](#timenow).

### time.second, time.minute, time.hour
Represents a time delta to be used with `t + delta` and `t - delta` in Python Jinja2. Example:
```
{{ time.now() + time.minute * 10 }}
```

With the [experimental MiniJinja engine](./README.md#experimental-minijinja-engine), use `t.add(delta)` or
`t.subtract(delta)` instead:
```
{{ time.now().add(time.minute * 10) }}
```

## Built-in globals

Both engines provide these [Jinja globals](https://jinja.palletsprojects.com/en/3.1.x/templates/#list-of-global-functions):

| Global | Description |
| --- | --- |
| `range` | Generates integers for iteration. The stop value is excluded. |
| `dict` | Constructs a mapping, for example `dict(name='demo', enabled=true)`. |
| `lipsum` | Generates placeholder text. |
| `cycler` | Cycles through a fixed set of values on successive `next()` calls. |
| `joiner` | Returns a callable that emits nothing on its first call and a separator on subsequent calls. |
| `namespace` | Creates an object whose attributes can be assigned, for example to preserve state across loop iterations. |

MiniJinja also provides `debug()`, which returns a string describing the current template context, and
`debug(value, ...)`, which returns debug representations of the given values. Unlike `debug_print`, this function
returns text instead of writing to stderr. Do not render the full context into manifests or logs that may expose secrets.

## String methods

Python Jinja2 exposes Python's [`str` methods](https://docs.python.org/3/library/stdtypes.html#string-methods).
MiniJinja supports the methods below. A method is called on a string, as in
`{{ name.strip().lower().replace(' ', '-') }}`. This is separate from the [filter syntax](./filters.md), such as
`{{ name | lower }}`.

| Method | Description |
| --- | --- |
| `s.lower()`, `s.upper()` | Converts the string to lowercase or uppercase. |
| `s.capitalize()` | Title-cases the first character and lowercases the rest. |
| `s.strip([chars])`, `s.lstrip([chars])`, `s.rstrip([chars])` | Removes characters from both ends, the start, or the end. With no `chars` (or `none`), removes whitespace; otherwise, treats `chars` as a set of characters, not a substring. |
| `s.startswith(prefix[, start[, end]])`, `s.endswith(suffix[, start[, end]])` | Tests for a prefix or suffix, optionally within a range of character indices. Pass a tuple to test any of several alternatives. |
| `s.removeprefix(prefix)`, `s.removesuffix(suffix)` | Removes one exact prefix or suffix if present. |
| `s.split(sep=none, maxsplit=-1)`, `s.rsplit(sep=none, maxsplit=-1)` | Splits from the left or right. Without a separator, splits on runs of whitespace. A negative `maxsplit` means no limit. |
| `sep.join(iterable)` | Joins strings using `sep`, for example `'/'.join(['app', 'config'])`. |
| `s.replace(old, new[, count])` | Replaces all occurrences of `old` with `new`, or at most `count` occurrences if `count` is nonnegative. |

## Dictionary methods

Python Jinja2 exposes Python's [`dict` methods](https://docs.python.org/3/library/stdtypes.html#mapping-types-dict).
MiniJinja supports these read-only methods on dictionaries with string keys:

| Method | Description |
| --- | --- |
| `d.get(key[, default])` | Returns the value for `key`, or `default` (or `none` if omitted) if the key is absent. A present value of `none` does not trigger the default. |
| `d.keys()` | Returns the keys. |
| `d.values()` | Returns the values. |
| `d.items()` | Returns key-value pairs, for example `{% for key, value in d.items() %}...{% endfor %}`. |

In MiniJinja, `keys()`, `values()`, and `items()` return lists in sorted key order, not live views in insertion order
as in Python Jinja2. Use a list instead of a dictionary when the input order matters.
