// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package prometheus

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// testPod is a pod's kube_pod_labels series: its workload labels by full key.
type testPod struct {
	name   string
	labels map[string]string
}

// podLabeled returns a pod labelled with keys under each of prefixes.
func podLabeled(name string, keys map[string]string, prefixes ...string) testPod {
	labels := map[string]string{}
	for _, prefix := range prefixes {
		for key, value := range keys {
			labels[prefix+key] = value
		}
	}
	return testPod{name: name, labels: labels}
}

// series returns the pod's kube_pod_labels label set, as kube-state-metrics exports it.
func (p testPod) series() map[string]string {
	series := map[string]string{"job": "kube-state-metrics", "namespace": "dp-ns", "pod": p.name}
	for key, value := range p.labels {
		series[prometheusLabelName(key)] = value
	}
	return series
}

var (
	selectorPattern = regexp.MustCompile(`kube_pod_labels\{([^}]*)\}`)
	matcherPattern  = regexp.MustCompile(`^(\w+)(!?=)"([^"]*)"$`)
	joinPattern     = regexp.MustCompile(`"(label_\w+)", "\$1", "(label_\w+)", "\(\.\+\)"\)`)
)

// selectsSeries reports whether the matchers of a kube_pod_labels selector select series.
func selectsSeries(t *testing.T, matchers string, series map[string]string) bool {
	t.Helper()
	for _, m := range strings.Split(matchers, ",") {
		parts := matcherPattern.FindStringSubmatch(m)
		if parts == nil {
			t.Fatalf("unexpected matcher %q", m)
		}
		if (series[parts[1]] == parts[3]) != (parts[2] == "=") {
			return false
		}
	}
	return true
}

// joinedPods evaluates a pod labels expression over pods: the pods any of its selectors selects,
// once each as onePerPod keeps them, with the labels its label_replace calls fill in.
func joinedPods(t *testing.T, expr string, pods []testPod) map[string]map[string]string {
	t.Helper()
	selectors := selectorPattern.FindAllStringSubmatch(expr, -1)
	joins := joinPattern.FindAllStringSubmatch(expr, -1)
	joined := map[string]map[string]string{}
	for _, pod := range pods {
		series := pod.series()
		if !slices.ContainsFunc(selectors, func(s []string) bool { return selectsSeries(t, s[1], series) }) {
			continue
		}
		for _, j := range joins {
			if series[j[2]] != "" {
				series[j[1]] = series[j[2]]
			}
		}
		joined[pod.name] = series
	}
	return joined
}

var componentKeys = map[string]string{
	LabelNamespace: "ns", LabelProjectUID: "p", LabelEnvironmentUID: "e", LabelComponentUID: "c",
}

var releaseLineKeys = map[string]string{
	LabelNamespace: "ns", LabelProjectUID: "p", LabelEnvironmentUID: "e",
	LabelReleaseLineUID: "l1", LabelReleaseLineComponentUID: "c",
}

// labelPrefixPods are a component's pods as OpenChoreo 1.3, an OpenRiti migration and a fresh
// OpenRiti installation label them, and another component's pod.
var labelPrefixPods = []testPod{
	podLabeled("legacy", componentKeys, LegacyLabelPrefix),
	podLabeled("both", componentKeys, LabelPrefix, LegacyLabelPrefix),
	podLabeled("openriti", componentKeys, LabelPrefix),
	podLabeled("legacy-line", releaseLineKeys, LegacyLabelPrefix),
	podLabeled("both-line", releaseLineKeys, LabelPrefix, LegacyLabelPrefix),
	podLabeled("openriti-line", releaseLineKeys, LabelPrefix),
	podLabeled("other", map[string]string{
		LabelNamespace: "ns", LabelProjectUID: "p", LabelEnvironmentUID: "e", LabelComponentUID: "other",
	}, LabelPrefix, LegacyLabelPrefix),
}

func TestPodLabels_EitherPrefix(t *testing.T) {
	mainLine := []string{"both", "legacy", "openriti"}
	releaseLine := []string{"both-line", "legacy-line", "openriti-line"}
	tests := []struct {
		name string
		expr string
		want []string
	}{
		{"main line", BuildPodLabels("ns", "c", "p", "e", "", false), mainLine},
		{"release line", BuildPodLabels("ns", "c", "p", "e", "l1", false), releaseLine},
		{"every line", BuildPodLabels("ns", "c", "p", "e", "", true), slices.Concat(mainLine, releaseLine)},
		{"alert rule main line", BuildComponentPodLabels("c", "p", "e", ""), mainLine},
		{"alert rule release line", BuildComponentPodLabels("c", "p", "e", "l1"), releaseLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			joined := joinedPods(t, tt.expr, labelPrefixPods)
			if got := slices.Sorted(maps.Keys(joined)); !slices.Equal(got, slices.Sorted(slices.Values(tt.want))) {
				t.Fatalf("selected pods = %v, want %v:\n%s", got, tt.want, tt.expr)
			}
			for pod, series := range joined {
				for _, label := range BuildScopeLabelNames("", "p", "e") {
					if series[label] == "" {
						t.Errorf("pod %s: join label %s is empty", pod, label)
					}
				}
			}
		})
	}
}

// TestPodLabels_OneSeriesPerPod keeps a pod that several selectors match to one series, which the
// metrics of its containers join on once.
func TestPodLabels_OneSeriesPerPod(t *testing.T) {
	expr := BuildPodLabels("ns", "c", "p", "e", "", false)
	series := podLabeled("both", componentKeys, LabelPrefix, LegacyLabelPrefix).series()
	matched := 0
	for _, s := range selectorPattern.FindAllStringSubmatch(expr, -1) {
		if selectsSeries(t, s[1], series) {
			matched++
		}
	}
	if matched != 2 {
		t.Fatalf("a pod labelled under both prefixes matches %d selectors, want 2:\n%s", matched, expr)
	}
	if !strings.Contains(expr, onePerPodPrefix+"kube_pod_labels{") {
		t.Errorf("the selectors must be joined under onePerPod:\n%s", expr)
	}
}

func TestPodLabels_JoinLabelsPreferOpenRiti(t *testing.T) {
	keys := map[string]string{LabelNamespace: "ns", LabelProjectUID: "p", LabelEnvironmentUID: "e", LabelComponentUID: "c"}
	pod := podLabeled("renamed", keys, LabelPrefix, LegacyLabelPrefix)
	pod.labels[LabelPrefix+LabelComponent] = "new-name"
	pod.labels[LegacyLabelPrefix+LabelComponent] = "old-name"
	pods := []testPod{pod, podLabeled("openriti", keys, LabelPrefix), podLabeled("legacy", keys, LegacyLabelPrefix)}

	joined := joinedPods(t, componentPodLabelsExpr(BuildRuntimeTopologyLabelFilter("ns", "", "p", "e")), pods)
	if len(joined) != len(pods) {
		t.Fatalf("selected %d pods, want %d", len(joined), len(pods))
	}
	if got := joined["renamed"][joinLabelName(LabelComponent)]; got != "new-name" {
		t.Errorf("component name = %q, want the openriti.dev/ one", got)
	}
	for name, series := range joined {
		if got := series[joinLabelName(LabelComponentUID)]; got != "c" {
			t.Errorf("pod %s: component UID = %q, want c", name, got)
		}
	}
}

func TestResourcePodLabels_EitherPrefix(t *testing.T) {
	keys := map[string]string{LabelNamespace: "ns", LabelProjectUID: "p", LabelEnvironmentUID: "e", LabelResourceUID: "r"}
	pods := []testPod{
		podLabeled("legacy", keys, LegacyLabelPrefix),
		podLabeled("both", keys, LabelPrefix, LegacyLabelPrefix),
		podLabeled("openriti", keys, LabelPrefix),
	}
	joined := joinedPods(t, BuildResourcePodLabels("ns", "r", "p", "e"), pods)
	if len(joined) != len(pods) {
		t.Fatalf("selected %d pods, want %d", len(joined), len(pods))
	}
	for name, series := range joined {
		for _, label := range ResourceScopeLabelNames() {
			if series[label] == "" {
				t.Errorf("pod %s: join label %s is empty", name, label)
			}
		}
	}
}
