<!-- This comment is uncommented when auto-synced to www-kluctl.io

---
title: "diff"
linkTitle: "diff"
weight: 10
description: >
    diff command
---
-->

## Command
<!-- BEGIN SECTION "diff" "Usage" false -->
Usage: kluctl diff [flags]

Perform a diff between the locally rendered target and the already deployed target
By default, the output lists changed objects and shows unified diffs grouped by field path.
Changes to Kluctl tags, the deployment item directory, and the discriminator are summarized under 'Moved/adopted resources'.
Diff colors are only used on a terminal. Set --no-color or NO_COLOR to disable them.
The output can also be changed to output a yaml file. Please note however that the format
is currently not documented and prone to changes.
After the diff is performed, the command will also search for prunable objects and list them.

<!-- END SECTION -->

## Arguments
The following sets of arguments are available:
1. [project arguments](./common-arguments.md#project-arguments)
1. [image arguments](./common-arguments.md#image-arguments)
1. [inclusion/exclusion arguments](./common-arguments.md#inclusionexclusion-arguments)
1. [helm arguments](./common-arguments.md#helm-arguments)
1. [registry arguments](./common-arguments.md#registry-arguments)

In addition, the following arguments are available:
<!-- BEGIN SECTION "diff" "Misc arguments" true -->
```
Misc arguments:
  Command specific arguments.

      --discriminator string                  Override the target discriminator.
      --force-apply[=true|false]              Force conflict resolution when applying. See documentation for details
      --force-replace-on-error[=true|false]   Same as --replace-on-error, but also try to delete and re-create
                                              objects. See documentation for more details.
      --ignore-annotations[=true|false]       Ignores changes in annotations when diffing
      --ignore-kluctl-metadata[=true|false]   Ignores changes in Kluctl related metadata (e.g. tags,
                                              discriminators, ...)
      --ignore-labels[=true|false]            Ignores changes in labels when diffing
      --ignore-tags[=true|false]              Ignores changes in tags when diffing
      --no-obfuscate[=true|false]             Disable obfuscation of sensitive/secret data
  -o, --output-format stringArray             Specify output format and target file, in the format 'format=path'.
                                              Format can either be 'text' or 'yaml'. Can be specified multiple
                                              times. The actual format for yaml is currently not documented and
                                              subject to change.
      --render-output-dir string              Specifies the target directory to render the project into. If
                                              omitted, a temporary directory is used.
      --replace-on-error[=true|false]         When patching an object fails, try to replace it. See documentation
                                              for more details.
      --short-output[=true|false]             When using the 'text' output format (which is the default), only
                                              names of changes objects are shown instead of showing all changes.

```
<!-- END SECTION -->

`--force-apply` and `--replace-on-error` have the same meaning as in [deploy](./deploy.md).
