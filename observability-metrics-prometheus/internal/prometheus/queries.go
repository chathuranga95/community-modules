// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package prometheus

import (
	"fmt"
	"slices"
	"strings"
)

// Workload label keys, without their prefix.
const (
	LabelComponentUID   = "component-uid"
	LabelProjectUID     = "project-uid"
	LabelEnvironmentUID = "environment-uid"
	LabelReleaseLineUID = "release-line-uid"
	// LabelReleaseLineComponentUID is the component UID on a release line's pods, which don't
	// carry LabelComponentUID.
	LabelReleaseLineComponentUID = "release-line-component-uid"
	LabelResourceUID             = "resource-uid"
	LabelNamespace               = "namespace"
	LabelComponent               = "component"
	LabelProject                 = "project"
	LabelEnvironment             = "environment"
)

const (
	// LabelPrefix is the prefix OpenRiti labels workloads under.
	LabelPrefix = "openriti.dev/"
	// LegacyLabelPrefix is the prefix OpenChoreo labels workloads under. A migrated installation
	// carries both until it drops this one.
	LegacyLabelPrefix = "openchoreo.dev/"
)

// labelPrefixes are the prefixes a workload label key is matched under, the preferred one first.
var labelPrefixes = []string{LabelPrefix, LegacyLabelPrefix}

// prometheusLabelName converts a Kubernetes label name to a Prometheus metric label name.
// e.g., "openchoreo.dev/component-uid" becomes "label_openchoreo_dev_component_uid"
func prometheusLabelName(kubernetesLabel string) string {
	label := strings.ReplaceAll(kubernetesLabel, "-", "_")
	label = strings.ReplaceAll(label, ".", "_")
	label = strings.ReplaceAll(label, "/", "_")
	return "label_" + label
}

// LabelNames returns the Prometheus label names of a workload label key, the preferred one first.
func LabelNames(key string) []string {
	names := make([]string, len(labelPrefixes))
	for i, prefix := range labelPrefixes {
		names[i] = prometheusLabelName(prefix + key)
	}
	return names
}

// joinLabelName is the label a workload label key's value is carried under after a kube_pod_labels
// join: the key's OpenChoreo label name, whichever prefix the pod carries the key under.
func joinLabelName(key string) string {
	return prometheusLabelName(LegacyLabelPrefix + key)
}

// matcher matches a workload label key under the prefix of a kube_pod_labels selector. A matcher
// for an empty value matches pods that carry the key under neither prefix.
type matcher struct {
	key, op, value string
}

func labelEquals(key, value string) matcher { return matcher{key: key, op: "=", value: value} }

func labelSet(key string) matcher { return matcher{key: key, op: "!=", value: ""} }

func labelUnset(key string) matcher { return labelEquals(key, "") }

// selector is the kube_pod_labels selector of matchers under prefix.
func selector(prefix string, matchers []matcher) string {
	parts := []string{`job="kube-state-metrics"`}
	for _, m := range matchers {
		parts = append(parts, fmt.Sprintf("%s%s%q", prometheusLabelName(prefix+m.key), m.op, m.value))
		if m.op != "=" || m.value != "" {
			continue
		}
		for _, other := range labelPrefixes {
			if other != prefix {
				parts = append(parts, fmt.Sprintf("%s=%q", prometheusLabelName(other+m.key), ""))
			}
		}
	}
	return "kube_pod_labels{" + strings.Join(parts, ",") + "}"
}

// BuildPodLabels builds the kube_pod_labels selector a query joins on to pick a scope's pods.
// IDs that are empty are not matched on; the namespace is always matched.
//
// The component UID alone keeps the main line's pods, which carry no release line label. A release
// line's pods carry the component UID under another label than the main line's, so allLines covers
// every line, as a union of two scopes. A release line matches on its UID alone.
func BuildPodLabels(namespace, componentUID, projectUID, environmentUID, releaseLineUID string, allLines bool) string {
	base := []matcher{labelEquals(LabelNamespace, namespace)}
	if projectUID != "" {
		base = append(base, labelEquals(LabelProjectUID, projectUID))
	}
	if environmentUID != "" {
		base = append(base, labelEquals(LabelEnvironmentUID, environmentUID))
	}
	return podLabelsExpr(lineScopeMatchers(base, componentUID, releaseLineUID, allLines),
		scopeKeys(componentUID, projectUID, environmentUID)...)
}

// lineScopeMatchers returns one matcher list per kube_pod_labels selector of a component's line scope.
func lineScopeMatchers(base []matcher, componentUID, releaseLineUID string, allLines bool) [][]matcher {
	switch {
	case releaseLineUID != "":
		return [][]matcher{slices.Concat(base, []matcher{labelEquals(LabelReleaseLineUID, releaseLineUID)})}
	case componentUID == "":
		return [][]matcher{base}
	case allLines:
		return [][]matcher{
			slices.Concat(base, []matcher{labelEquals(LabelComponentUID, componentUID)}),
			slices.Concat(base, []matcher{labelEquals(LabelReleaseLineComponentUID, componentUID)}),
		}
	}
	return [][]matcher{slices.Concat(base, []matcher{
		labelEquals(LabelComponentUID, componentUID), labelUnset(LabelReleaseLineUID),
	})}
}

// podLabelsExpr is the kube_pod_labels series of the pods any of scopes matches, one per pod, with
// the values of keys under their join label names.
//
// Each scope is selected under each prefix and the selectors are joined with or. A pod labelled
// under both prefixes is one kube_pod_labels series, which every selector that matches it returns,
// so it is kept once. The join labels are filled in after onePerPod, as two series of one pod
// could otherwise end with the same label set.
func podLabelsExpr(scopes [][]matcher, keys ...string) string {
	selectors := make([]string, 0, len(labelPrefixes)*len(scopes))
	for _, prefix := range labelPrefixes {
		for _, scope := range scopes {
			selectors = append(selectors, selector(prefix, scope))
		}
	}
	expr := onePerPod(strings.Join(selectors, " or "))
	for _, key := range keys {
		expr = fmt.Sprintf(`label_replace(%s, %q, "$1", %q, "(.+)")`,
			expr, joinLabelName(key), prometheusLabelName(LabelPrefix+key))
	}
	return expr
}

// onePerPod keeps one kube_pod_labels series per pod, so a join on it stays many-to-one when
// several kube-state-metrics targets export the same pod, even with different label sets.
func onePerPod(expr string) string {
	return fmt.Sprintf("topk by (namespace, pod) (1, %s)", expr)
}

// perContainer keeps one series per container, so the same container scraped by several
// targets (differing only in job, service, instance, ...) is not counted more than once.
func perContainer(expr string) string {
	return fmt.Sprintf("max by (namespace, pod, container) (%s)", expr)
}

// perContainerOnNode is perContainer that also keeps the node, for a join on the node.
func perContainerOnNode(expr string) string {
	return fmt.Sprintf("max by (namespace, pod, container, node) (%s)", expr)
}

// scopeKeys returns the workload label keys of whichever of componentUID, projectUID, and
// environmentUID are non-empty.
func scopeKeys(componentUID, projectUID, environmentUID string) []string {
	keys := make([]string, 0, 3)
	if componentUID != "" {
		keys = append(keys, LabelComponentUID)
	}
	if projectUID != "" {
		keys = append(keys, LabelProjectUID)
	}
	if environmentUID != "" {
		keys = append(keys, LabelEnvironmentUID)
	}
	return keys
}

// joinLabelNames returns the join label names of keys.
func joinLabelNames(keys ...string) []string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = joinLabelName(key)
	}
	return names
}

// BuildScopeLabelNames returns the Prometheus label names for whichever of
// componentUID, projectUID, and environmentUID are non-empty.
func BuildScopeLabelNames(componentUID, projectUID, environmentUID string) []string {
	return joinLabelNames(scopeKeys(componentUID, projectUID, environmentUID)...)
}

// BuildSumByClause builds the label list for a PromQL "sum by (...)" clause.
func BuildSumByClause(metricLabel string, scopeLabels []string) string {
	sumByLabels := make([]string, 0, len(scopeLabels)+1)
	sumByLabels = append(sumByLabels, scopeLabels...)
	if metricLabel != "" {
		sumByLabels = append(sumByLabels, metricLabel)
	}
	return strings.Join(sumByLabels, ", ")
}

// BuildHistogramSumByClause builds the label list for histogram "sum by (..., le)" clauses.
func BuildHistogramSumByClause(sumByClause string) string {
	if strings.TrimSpace(sumByClause) == "" {
		return "le"
	}
	return fmt.Sprintf("%s, le", sumByClause)
}

// BuildGroupLeftClause builds a PromQL group_left clause that propagates the
// given scope labels from the right-hand side of a join.
func BuildGroupLeftClause(scopeLabels []string) string {
	if len(scopeLabels) == 0 {
		return "group_left"
	}
	return fmt.Sprintf("group_left (%s)", strings.Join(scopeLabels, ", "))
}

// BuildResourcePodLabels builds the kube_pod_labels selector of one Resource's pods in one environment.
func BuildResourcePodLabels(namespace, resourceUID, projectUID, environmentUID string) string {
	return podLabelsExpr([][]matcher{{
		labelEquals(LabelNamespace, namespace),
		labelEquals(LabelProjectUID, projectUID),
		labelEquals(LabelResourceUID, resourceUID),
		labelEquals(LabelEnvironmentUID, environmentUID),
	}}, resourceScopeKeys...)
}

// resourceScopeKeys are the workload label keys a Resource's metrics are grouped by.
var resourceScopeKeys = []string{LabelResourceUID, LabelProjectUID, LabelEnvironmentUID}

// ResourceScopeLabelNames returns the Prometheus label names a Resource's metrics are grouped by.
func ResourceScopeLabelNames() []string {
	return joinLabelNames(resourceScopeKeys...)
}

// BuildComponentPodLabels builds the kube_pod_labels selector of an alert rule's component and
// release line, without the namespace. An empty release line is the component's main line only.
func BuildComponentPodLabels(componentUID, projectUID, environmentUID, releaseLineUID string) string {
	base := []matcher{labelEquals(LabelProjectUID, projectUID), labelEquals(LabelEnvironmentUID, environmentUID)}
	return podLabelsExpr(lineScopeMatchers(base, componentUID, releaseLineUID, false),
		LabelComponentUID, LabelProjectUID, LabelEnvironmentUID)
}

// ----------------------------
// Resource Metrics Queries
// ----------------------------

// BuildCPUUsageQuery builds a PromQL query for CPU usage rate.
func BuildCPUUsageQuery(podLabels, sumByClause, groupLeftClause string) string {
	return fmt.Sprintf(`sum by (%s) (
    %s * on (pod, namespace) %s %s )`, sumByClause,
		perContainer(`rate(container_cpu_usage_seconds_total{container!=""}[2m])`), groupLeftClause, podLabels)
}

// buildRunningPodsResourceQuery sums a kube-state-metrics container resource series over the
// running pods of podLabels.
func buildRunningPodsResourceQuery(series, podLabels, sumByClause, groupLeftClause string) string {
	return fmt.Sprintf(`sum by (%s) (
            (
                %s
                AND ON (pod, namespace)
                (kube_pod_status_phase{phase="Running"} == 1)
            )
          * ON (pod, namespace) %s
            %s
        )`, sumByClause, perContainer(series), groupLeftClause, podLabels)
}

// BuildCPURequestsQuery builds a PromQL query for CPU requests.
func BuildCPURequestsQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildRunningPodsResourceQuery(`kube_pod_container_resource_requests{resource="cpu",job="kube-state-metrics"}`, podLabels, sumByClause, groupLeftClause)
}

// BuildCPULimitsQuery builds a PromQL query for CPU limits.
func BuildCPULimitsQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildRunningPodsResourceQuery(`kube_pod_container_resource_limits{resource="cpu",job="kube-state-metrics"}`, podLabels, sumByClause, groupLeftClause)
}

// BuildMemoryUsageQuery builds a PromQL query for memory usage.
func BuildMemoryUsageQuery(podLabels, sumByClause, groupLeftClause string) string {
	return fmt.Sprintf(`sum by (%s) (
              %s
              * on (pod, namespace) %s
                %s
            )`, sumByClause, perContainer(`container_memory_working_set_bytes{container!=""}`), groupLeftClause, podLabels)
}

// BuildMemoryRequestsQuery builds a PromQL query for memory requests.
func BuildMemoryRequestsQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildRunningPodsResourceQuery(`kube_pod_container_resource_requests{resource="memory",job="kube-state-metrics"}`, podLabels, sumByClause, groupLeftClause)
}

// BuildMemoryLimitsQuery builds a PromQL query for memory limits.
func BuildMemoryLimitsQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildRunningPodsResourceQuery(`kube_pod_container_resource_limits{resource="memory",job="kube-state-metrics"}`, podLabels, sumByClause, groupLeftClause)
}

// ----------------------------
// HTTP Request Metrics Queries
// ----------------------------

// buildHubblePodMappingExpr returns a PromQL expression that exposes
// the podLabels selector under Hubble's join keys
// (destination_namespace, destination_pod).
func buildHubblePodMappingExpr(podLabels string) string {
	return fmt.Sprintf(`label_replace(
            label_replace(
                %s,
                "destination_namespace", "$1", "namespace", "(.*)"
            ),
            "destination_pod", "$1", "pod", "(.*)"
        )`, podLabels)
}

// buildHTTPRequestCountQueryWithStatus builds the request-count PromQL,
// optionally filtered by an extra `status=~...` matcher.
func buildHTTPRequestCountQueryWithStatus(podLabels, sumByClause, groupLeftClause, statusMatcher string) string {
	mapping := buildHubblePodMappingExpr(podLabels)
	return fmt.Sprintf(`
    sum by (%s) (
        rate(hubble_http_requests_total{reporter="server"%s}[2m])
            * on(destination_namespace, destination_pod) %s
            %s
    )
    >= 0
`, sumByClause, statusMatcher, groupLeftClause, mapping)
}

// BuildHTTPRequestCountQuery builds a PromQL query for HTTP request count.
func BuildHTTPRequestCountQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestCountQueryWithStatus(podLabels, sumByClause, groupLeftClause, "")
}

// BuildSuccessfulHTTPRequestCountQuery builds a PromQL query for successful HTTP request count
// (1xx, 2xx, 3xx).
func BuildSuccessfulHTTPRequestCountQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestCountQueryWithStatus(podLabels, sumByClause, groupLeftClause, `, status=~"^[123]..?$"`)
}

// BuildUnsuccessfulHTTPRequestCountQuery builds a PromQL query for unsuccessful HTTP request
// count (4xx, 5xx).
func BuildUnsuccessfulHTTPRequestCountQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestCountQueryWithStatus(podLabels, sumByClause, groupLeftClause, `, status=~"^[45]..?$"`)
}

// BuildMeanHTTPRequestLatencyQuery builds a PromQL query for mean HTTP request latency.
func BuildMeanHTTPRequestLatencyQuery(podLabels, sumByClause, groupLeftClause string) string {
	mapping := buildHubblePodMappingExpr(podLabels)
	return fmt.Sprintf(`
    (
        sum by (%s) (
            rate(hubble_http_request_duration_seconds_sum{reporter="server"}[2m])
                * on(destination_namespace, destination_pod) %s
                %s
        )
        /
        sum by (%s) (
            rate(hubble_http_requests_total{reporter="server"}[2m])
                * on(destination_namespace, destination_pod) %s
                %s
        )
    )
    >= 0
`, sumByClause, groupLeftClause, mapping, sumByClause, groupLeftClause, mapping)
}

// buildHTTPRequestLatencyPercentileQuery builds a histogram_quantile PromQL
// expression for the given quantile (e.g. "0.5", "0.9", "0.99").
func buildHTTPRequestLatencyPercentileQuery(quantile, podLabels, sumByClause, groupLeftClause string) string {
	mapping := buildHubblePodMappingExpr(podLabels)
	return fmt.Sprintf(`
    histogram_quantile(
        %s,
        sum by (%s) (
            rate(hubble_http_request_duration_seconds_bucket{reporter="server"}[2m])
                * on(destination_namespace, destination_pod) %s
                %s
        )
    )
    >= 0
`, quantile, BuildHistogramSumByClause(sumByClause), groupLeftClause, mapping)
}

// Build50thPercentileHTTPRequestLatencyQuery builds a PromQL query for 50th percentile HTTP request latency.
func Build50thPercentileHTTPRequestLatencyQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestLatencyPercentileQuery("0.5", podLabels, sumByClause, groupLeftClause)
}

// Build90thPercentileHTTPRequestLatencyQuery builds a PromQL query for 90th percentile HTTP request latency.
func Build90thPercentileHTTPRequestLatencyQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestLatencyPercentileQuery("0.9", podLabels, sumByClause, groupLeftClause)
}

// Build99thPercentileHTTPRequestLatencyQuery builds a PromQL query for 99th percentile HTTP request latency.
func Build99thPercentileHTTPRequestLatencyQuery(podLabels, sumByClause, groupLeftClause string) string {
	return buildHTTPRequestLatencyPercentileQuery("0.99", podLabels, sumByClause, groupLeftClause)
}

// ----------------------------
// Runtime topology queries
// ----------------------------

// Output label names used by runtime topology queries to carry the resolved
// OpenChoreo component names and UIDs after the kube_pod_labels join.
const (
	RuntimeTopologySrcComponentNameLabel = "src_component"
	RuntimeTopologyDstComponentNameLabel = "dst_component"
	RuntimeTopologySrcComponentUIDLabel  = "src_component_uid"
	RuntimeTopologyDstComponentUIDLabel  = "dst_component_uid"
)

// LabelFilter selects the pods of runtime topology queries.
type LabelFilter []matcher

// BuildRuntimeTopologyLabelFilter builds a Prometheus label filter for runtime
// topology queries using UID labels.
func BuildRuntimeTopologyLabelFilter(namespace, componentUID, projectUID, environmentUID string) LabelFilter {
	filter := LabelFilter{labelEquals(LabelNamespace, namespace)}
	if componentUID != "" {
		filter = append(filter, labelEquals(LabelComponentUID, componentUID))
	}
	if projectUID != "" {
		filter = append(filter, labelEquals(LabelProjectUID, projectUID))
	}
	if environmentUID != "" {
		filter = append(filter, labelEquals(LabelEnvironmentUID, environmentUID))
	}
	return filter
}

// buildHubblePodMappingExprWithSide returns a PromQL expression that joins
// kube_pod_labels (filtered by labelFilter) onto Hubble's per-side keys.
// `side` is either "source" or "destination". The resulting series carries
// both a name label (`outputNameLabel`) and a UID label (`outputUIDLabel`)
// for the OpenChoreo component.
func buildHubblePodMappingExprWithSide(side, outputNameLabel, outputUIDLabel string, labelFilter LabelFilter) string {
	nsLabel := side + "_namespace"
	podLabel := side + "_pod"
	componentNameLabel := joinLabelName(LabelComponent)
	componentUIDLabel := joinLabelName(LabelComponentUID)
	return withReleaseLineComponentUID(fmt.Sprintf(`label_replace(
            label_replace(
                label_replace(
                    label_replace(
                        %s,
                        "%s", "$1", "namespace", "(.*)"
                    ),
                    "%s", "$1", "pod", "(.*)"
                ),
                "%s", "$1", "%s", "(.*)"
            ),
            "%s", "$1", "%s", "(.*)"
        )`, componentPodLabelsExpr(labelFilter), nsLabel, podLabel, outputNameLabel, componentNameLabel, outputUIDLabel, componentUIDLabel), outputUIDLabel)
}

// componentPodLabelsExpr is the kube_pod_labels selector of labelFilter, one series per pod, kept to
// series that carry a component UID. A kube-state-metrics that doesn't export the release line labels
// gives a release line pod a series without one, and the topology mapping needs it.
func componentPodLabelsExpr(labelFilter LabelFilter) string {
	return podLabelsExpr([][]matcher{
		slices.Concat(labelFilter, []matcher{labelSet(LabelComponentUID)}),
		slices.Concat(labelFilter, []matcher{labelSet(LabelReleaseLineComponentUID)}),
	}, LabelComponent, LabelComponentUID, LabelReleaseLineComponentUID)
}

// withReleaseLineComponentUID fills outputUIDLabel of a release line pod's series, which has no
// component UID label, from the label that carries it on release line pods.
func withReleaseLineComponentUID(expr, outputUIDLabel string) string {
	return fmt.Sprintf(`label_replace(%s, "%s", "$1", "%s", "(.+)")`,
		expr, outputUIDLabel, joinLabelName(LabelReleaseLineComponentUID))
}

// buildRuntimeTopologyIncreaseQuery builds a PromQL sum-by expression that
// aggregates the total increase of a Hubble metric over the given duration by
// (src_component, dst_component, src_component_uid, dst_component_uid).
// extraMatcher is an optional additional Hubble label selector.
// duration must be a valid PromQL duration string (e.g. "3600s").
func buildRuntimeTopologyIncreaseQuery(metric, extraMatcher string, labelFilter LabelFilter, duration string) string {
	src := RuntimeTopologySrcComponentNameLabel
	dst := RuntimeTopologyDstComponentNameLabel
	srcUID := RuntimeTopologySrcComponentUIDLabel
	dstUID := RuntimeTopologyDstComponentUIDLabel
	srcMapping := buildHubblePodMappingExprWithSide("source", src, srcUID, labelFilter)
	dstMapping := buildHubblePodMappingExprWithSide("destination", dst, dstUID, labelFilter)

	// Join dst side first (server reporter), then join src side.
	withDst := fmt.Sprintf(
		`increase(%s{reporter="server"%s}[%s])
            * on(destination_namespace, destination_pod) group_left(%s, %s) %s`,
		metric, extraMatcher, duration, dst, dstUID, dstMapping)

	return fmt.Sprintf(`
    sum by (%s, %s, %s, %s) (
        (%s)
        * on(source_namespace, source_pod) group_left(%s, %s) %s
    )`, src, dst, srcUID, dstUID, withDst, src, srcUID, srcMapping)
}

// BuildRuntimeTopologyComponentEdgeRequestCountQuery builds a PromQL instant query
// returning the total HTTP request count per (src_component_uid, dst_component_uid)
// edge over the given duration window.
func BuildRuntimeTopologyComponentEdgeRequestCountQuery(duration string, labelFilter LabelFilter) string {
	return buildRuntimeTopologyIncreaseQuery("hubble_http_requests_total", "", labelFilter, duration) + "\n    > 0"
}

// BuildRuntimeTopologyComponentEdgeErrorCountQuery builds a PromQL instant query
// returning the total 4xx/5xx error count per (src_component_uid, dst_component_uid)
// edge over the given duration window.
func BuildRuntimeTopologyComponentEdgeErrorCountQuery(duration string, labelFilter LabelFilter) string {
	return buildRuntimeTopologyIncreaseQuery(
		"hubble_http_requests_total", `,status=~"^[45]..?$"`, labelFilter, duration,
	) + "\n    > 0"
}

// BuildRuntimeTopologyComponentEdgeMeanLatencyQuery builds a PromQL instant query
// for mean HTTP request latency per (src_component_uid, dst_component_uid) edge
// over the given duration window. Result is in seconds.
func BuildRuntimeTopologyComponentEdgeMeanLatencyQuery(duration string, labelFilter LabelFilter) string {
	durationSum := buildRuntimeTopologyIncreaseQuery("hubble_http_request_duration_seconds_sum", "", labelFilter, duration)
	requestCount := buildRuntimeTopologyIncreaseQuery("hubble_http_requests_total", "", labelFilter, duration)
	return fmt.Sprintf("(%s\n    /\n%s)\n    >= 0", durationSum, requestCount)
}

// buildRuntimeTopologyBucketQuery returns the histogram bucket increase expression
// keyed by (src_component, dst_component, src_component_uid, dst_component_uid, le).
func buildRuntimeTopologyBucketQuery(duration string, labelFilter LabelFilter) string {
	src := RuntimeTopologySrcComponentNameLabel
	dst := RuntimeTopologyDstComponentNameLabel
	srcUID := RuntimeTopologySrcComponentUIDLabel
	dstUID := RuntimeTopologyDstComponentUIDLabel
	srcMapping := buildHubblePodMappingExprWithSide("source", src, srcUID, labelFilter)
	dstMapping := buildHubblePodMappingExprWithSide("destination", dst, dstUID, labelFilter)

	withDst := fmt.Sprintf(
		`increase(hubble_http_request_duration_seconds_bucket{reporter="server"}[%s])
            * on(destination_namespace, destination_pod) group_left(%s, %s) %s`,
		duration, dst, dstUID, dstMapping)

	return fmt.Sprintf(`
    sum by (%s, %s, %s, %s, le) (
        (%s)
        * on(source_namespace, source_pod) group_left(%s, %s) %s
    )`, src, dst, srcUID, dstUID, withDst, src, srcUID, srcMapping)
}

// BuildRuntimeTopologyComponentEdgeLatencyPercentileQuery builds a PromQL instant
// query using histogram_quantile for the given quantile (e.g. "0.5", "0.9", "0.99")
// over the given duration window. Result is in seconds.
func BuildRuntimeTopologyComponentEdgeLatencyPercentileQuery(quantile, duration string, labelFilter LabelFilter) string {
	return fmt.Sprintf("histogram_quantile(%s,\n%s)\n    >= 0", quantile, buildRuntimeTopologyBucketQuery(duration, labelFilter))
}
