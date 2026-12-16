# FinOps Module with OpenCost

[![Codecov](https://codecov.io/gh/openchoreo/community-modules/branch/main/graph/badge.svg?flag=finops-opencost)](https://app.codecov.io/gh/openchoreo/community-modules?flags%5B0%5D=finops-opencost)

This module provides FinOps capabilities for OpenChoreo using [OpenCost](https://opencost.io/), an open source cost monitoring tool for Kubernetes.

It bundles OpenCost together with an adapter — a Go service that the OpenChoreo Observer calls to retrieve per-component cost records and right-sizing recommendations. The adapter queries OpenCost's allocation API for cost data and the Observer's metrics API for resource usage.

## Prerequisites

- [OpenChoreo](https://openchoreo.dev) must be installed with the **observability plane** enabled for this module to work.
- [Prometheus metrics module](https://github.com/openchoreo/community-modules/tree/main/observability-metrics-prometheus) must be installed to provide the metrics that OpenCost and the Observer consume.

## Deploy Helm chart

The chart deploys OpenCost and the cost insights adapter into the observability plane namespace:

```bash
helm upgrade --install finops-opencost \
  oci://cr.openchoreo.dev/openchoreo/helm-charts/finops-opencost \
  --create-namespace \
  --namespace openchoreo-observability-plane \
  --version 0.0.0-latest-dev
```

The default values configure the module to:

- Use the Prometheus metrics module's Prometheus (`openchoreo-observability-prometheus` in the release namespace) as OpenCost's metrics source.
- Use `openchoreo` as the default cluster ID.
- Apply a custom pricing model.
- Expose OpenCost metrics via a `ServiceMonitor` for Prometheus scraping.
- Run the adapter, pointed at the in-cluster `opencost` and `observer` services.

> **Note:** To install OpenCost without the adapter (or vice versa), toggle `--set adapter.enabled=false` or `--set opencost.enabled=false`.

## Adapter

The adapter implements the [OpenChoreo Cost Insights Adapter API](https://raw.githubusercontent.com/openchoreo/openchoreo/refs/heads/main/openapi/finops-adapter-api.yaml) and listens on port `9101` (Service `finops-adapter`).


### Configuration

The adapter reads its configuration from environment variables, surfaced as `adapter.*` Helm values:

| Environment variable | Helm value | Default | Description |
| -------------------- | ---------- | ------- | ----------- |
| `SERVER_PORT` | `adapter.port` | `9101` | Port the adapter listens on. |
| `OPENCOST_URL` | `adapter.openCostUrl` | `http://opencost:9003` | OpenCost allocation API base URL. |
| `OBSERVER_URL` | `adapter.observerUrl` | `http://observer:8080` | Observer API base URL for the metrics callback. |
| `METRICS_STEP` | `adapter.metricsStep` | `5m` | Step for the Observer metrics query. |
| `RECOMMENDATION_CPU_PERCENTILE` | `adapter.recommendationCpuPercentile` | `95` | Usage percentile used to size the CPU request. |
| `RECOMMENDATION_MEMORY_PERCENTILE` | `adapter.recommendationMemoryPercentile` | `95` | Usage percentile used to size the memory request. |
| `RECOMMENDATION_CPU_HEADROOM` | `adapter.recommendationCpuHeadroom` | `0.2` | Fractional headroom added on top of the CPU percentile. |
| `RECOMMENDATION_MEMORY_HEADROOM` | `adapter.recommendationMemoryHeadroom` | `0.2` | Fractional headroom added on top of the memory percentile. |
| `RECOMMENDATION_CPU_MIN_REQUEST_MILLICORES` | `adapter.recommendationCpuMinRequestMillicores` | `10` | Floor for the recommended CPU request (millicores), so idle workloads are not sized to zero. |
| `RECOMMENDATION_MEMORY_MIN_REQUEST_MEBIBYTES` | `adapter.recommendationMemoryMinRequestMebibytes` | `15` | Floor for the recommended memory request. |
| `LOG_LEVEL` | `adapter.logLevel` | `INFO` | Log level (`DEBUG`/`INFO`/`WARN`/`ERROR`). |

## Dependencies

Bundled upstream Helm charts:

| Chart | Repository |
| ----- | ---------- |
| opencost | https://opencost.github.io/opencost-helm-chart |

## OpenRiti

OpenChoreo is now OpenRiti. OpenRiti labels workloads with `openriti.dev/` keys instead of `openchoreo.dev/`, and installs its planes in `openriti-*` namespaces. This module matches both label keys, so it finds costs recorded before, during and after a migration, and those of a fresh OpenRiti installation, which carries only `openriti.dev/` keys. A pod that carries both keys is counted once.

OpenCost needs no label allowlist. It reads pod labels from the `kube_pod_labels` metric it emits itself, which carries every label of a pod (`opencost.opencost.metrics.kubeStateMetrics.emitKsmV1Metrics`, on by default). If you turn that setting off, OpenCost reads the labels from the kube-state-metrics of the Prometheus metrics module, so use a version of that module that allows the `openriti.dev/` labels. Recommendations read resource usage through the observer's metrics API, so they also need a version of the Prometheus metrics module that matches the `openriti.dev/` labels.

### Installing on OpenRiti

Install the module in `openriti-observability-plane`, next to the Prometheus metrics module, in place of `openchoreo-observability-plane` in the command above. The default values work there. The adapter reaches the observer at `http://observer:8080` in its own namespace, and OpenCost reads the Prometheus in its release namespace.

### Migrating from OpenChoreo

`openriti-migrate relocate observability-plane` leaves this module in `openchoreo-observability-plane`, next to the Prometheus metrics module it reads. It points the new observer at the module's adapter and lets the two namespaces reach each other. The old observer stops, so after `relocate observability-plane` and the OpenRiti observability plane install, upgrade the module to this version and point the adapter at the new observer:

```bash
helm upgrade finops-opencost \
  oci://cr.openchoreo.dev/openchoreo/helm-charts/finops-opencost \
  --namespace openchoreo-observability-plane \
  --version 0.0.0-latest-dev \
  --reuse-values \
  --set adapter.observerUrl=http://observer.openriti-observability-plane:8080
```

Until then, recommendations fail, as the adapter reads resource usage from the old observer.

Nothing changes when the migration drops the `openchoreo.dev/` keys. Pods that ran before then keep matching their `openchoreo.dev/` labels for as long as Prometheus keeps their metrics.

To move the module into `openriti-observability-plane` as well, uninstall the release in `openchoreo-observability-plane` first, then install the module in `openriti-observability-plane` as a new release. The two releases can't run side by side, because OpenCost's ClusterRole and ClusterRoleBinding are cluster-wide and both releases name them `opencost`. The module keeps no cost data of its own: OpenCost computes costs from the Prometheus metrics when queried, so cost history stays wherever the Prometheus metrics module keeps it. If that module stays in `openchoreo-observability-plane`, add `--set opencost.opencost.prometheus.internal.namespaceName=openchoreo-observability-plane` to the install. Then set the OpenRiti observability plane's `observer.finOpsAdapter.url` back to `http://finops-adapter:9101`.

## Compatibility

> **Note:** The Helm chart version specified in the installation command above is for the latest module version compatible with the development version of OpenChoreo. Refer to the compatibility table below to determine the appropriate module version for your OpenChoreo installation.

| OpenChoreo Version | Module Version |
| ------------------ | ---------------|
| v1.4.0 and later   | 0.3.x          |
| v1.3.x             | 0.2.x          |
| v1.1.x - v1.2.x    | 0.1.x          |
