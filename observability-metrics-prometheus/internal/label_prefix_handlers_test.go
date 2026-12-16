// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"testing"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/openchoreo/community-modules/observability-metrics-prometheus/internal/prometheus"
)

const (
	prefixTestComponentUID = "c5f0a8d3-7e2b-4d9c-a1f4-6b8e3c0d5a7f"
	prefixTestProjectUID   = "d6a1b9e4-8f3c-4e0d-b2a5-7c9f4d1e6b8a"
	prefixTestEnvUID       = "e7b2c0f5-9a4d-4f1e-c3b6-8d0a5e2f7c9b"
)

// usageAlertExpr is a CPU usage alert expression whose pods are selected by podLabels.
func usageAlertExpr(podLabels string) string {
	const groupLeft = `group_left(label_openchoreo_dev_component_uid,label_openchoreo_dev_project_uid,label_openchoreo_dev_environment_uid)`
	return fmt.Sprintf(`(sum(max by (namespace, pod, container) (rate(container_cpu_usage_seconds_total{container!=""}[5m])) * on (namespace, pod) %s %s) / `+
		`sum(max by (namespace, pod, container) (kube_pod_container_resource_limits{resource="cpu",job="kube-state-metrics"}) * on (namespace, pod) %s %s)) * 100 > 80`,
		groupLeft, podLabels, groupLeft, podLabels)
}

// usageRuleExpr is the expression of a CPU usage alert rule this version builds.
func usageRuleExpr(t *testing.T) string {
	t.Helper()
	rule, err := prometheus.BuildPrometheusRule(prometheus.AlertRuleParams{
		Name: "r", Namespace: "ns", ComponentUID: prefixTestComponentUID, ProjectUID: prefixTestProjectUID,
		EnvironmentUID: prefixTestEnvUID, Metric: prometheus.MetricTypeCPUUsage, Enabled: true,
		Window: "5m", Interval: "1m", Operator: "gt", Threshold: 80,
	}, "monitoring")
	if err != nil {
		t.Fatalf("build rule: %v", err)
	}
	return rule.Spec.Groups[0].Rules[0].Expr.String()
}

// A rule reads back its UIDs from its expression, whichever prefix its selectors match on.
func TestMapPrometheusRule_LabelPrefixes(t *testing.T) {
	selector := func(prefix, projectUID string) string {
		return fmt.Sprintf(`kube_pod_labels{job="kube-state-metrics",label_%[1]s_dev_project_uid=%[2]q,`+
			`label_%[1]s_dev_environment_uid=%[3]q,label_%[1]s_dev_component_uid=%[4]q,label_%[1]s_dev_release_line_uid=""}`,
			prefix, projectUID, prefixTestEnvUID, prefixTestComponentUID)
	}
	tests := map[string]string{
		"synced by the previous version": usageAlertExpr(`topk by (namespace, pod) (1, ` + selector("openchoreo", prefixTestProjectUID) + `)`),
		"synced by this version":         usageRuleExpr(t),
		"openriti.dev labels only":       usageAlertExpr(`topk by (namespace, pod) (1, ` + selector("openriti", prefixTestProjectUID) + `)`),
		"openriti.dev labels first": usageAlertExpr(`topk by (namespace, pod) (1, ` + selector("openchoreo", "4a3f6c2e-0b7d-4e19-9c58-2d1e8f7a6b30") +
			` or ` + selector("openriti", prefixTestProjectUID) + `)`),
	}
	for name, expr := range tests {
		t.Run(name, func(t *testing.T) {
			// Without the component UID annotation, as rules synced before it existed.
			pr := &monitoringv1.PrometheusRule{Spec: monitoringv1.PrometheusRuleSpec{Groups: []monitoringv1.RuleGroup{{
				Name:  "r",
				Rules: []monitoringv1.Rule{{Alert: "r", Expr: intstr.FromString(expr)}},
			}}}}
			resp, err := mapPrometheusRuleToAlertRuleResponse(pr, "r")
			if err != nil {
				t.Fatalf("map rule: %v", err)
			}
			for field, uid := range map[string]struct{ got, want string }{
				"component": {uuidString(resp.Metadata.ComponentUid), prefixTestComponentUID},
				"project":   {uuidString(resp.Metadata.ProjectUid), prefixTestProjectUID},
				"env":       {uuidString(resp.Metadata.EnvironmentUid), prefixTestEnvUID},
			} {
				if uid.got != uid.want {
					t.Errorf("%s UID = %q, want %s", field, uid.got, uid.want)
				}
			}
			if op, threshold := extractPromOperatorAndThreshold(expr); op != "gt" || threshold == nil || *threshold != 80 {
				t.Errorf("condition = %s %v, want gt 80", op, threshold)
			}
		})
	}
}
