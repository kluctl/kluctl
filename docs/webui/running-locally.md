<!-- This comment is uncommented when auto-synced to www-kluctl.io

---
title: Running locally
linkTitle: Running locally
description: Running the Kluctl Webui locally
weight: 20
---
-->

# Running locally

The Kluctl Webui can be run locally by simply invoking [`kluctl webui run`](../kluctl/commands/webui-run.md).
It will by default connect to your local Kubeconfig Context and expose the Webui on `localhost`. It will also open
the browser for you. Closing the browser tab does not stop the local server.
To stop it, press `Ctrl+C` in the terminal or send the process `SIGTERM`.

## Namespace-only access

If your kubeconfig credentials are limited to one namespace, pass it explicitly:

```shell
kluctl webui run --namespace team-a
```

The WebUI only looks for result Secrets and, if permitted, `KluctlDeployment`
objects in that namespace. The namespace set in the kubeconfig context does not
limit discovery by itself. With multiple selected contexts, `--namespace` applies
to each one. The WebUI can display results without reading `kube-system`: when the
cluster ID is unavailable, CLI results are associated with their source connection.

See [deploying with namespace-only permissions](../kluctl/commands/common-arguments.md#deploying-with-namespace-only-permissions)
for the deployment flags and permissions.

## Multiple Clusters

The Webui can already handle multiple clusters. Simply pass `--context <context-name>` multiple times to `kluctl webui run`.
This will cause the Webui to listen for status updates on all passed clusters.

As noted in [State of the Webui](./README.md#state-of-the-webui), the Webui is still in early stage and thus currently
lacks sorting and filtering for clusters. This will be implemented in future releases.
