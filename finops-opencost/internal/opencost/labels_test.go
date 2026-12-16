// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opencost

import (
	"regexp"
	"strings"
	"testing"
)

var comparison = regexp.MustCompile(`^label\[([A-Za-z0-9_]+)\]:"([^"]*)"`)

// matchFilter evaluates a BuildFilter expression against a pod's labels as OpenCost does: a
// comparison holds when the label's value equals the given one, a missing label reading as "",
// and one group may not mix " + " and " | ".
func matchFilter(t *testing.T, filter string, labels map[string]string) bool {
	t.Helper()
	rest := filter
	var group func() bool
	element := func() bool {
		rest = strings.TrimLeft(rest, " ")
		if strings.HasPrefix(rest, "(") {
			rest = rest[1:]
			v := group()
			if !strings.HasPrefix(rest, ")") {
				t.Fatalf("unclosed group in %q", filter)
			}
			rest = rest[1:]
			return v
		}
		m := comparison.FindStringSubmatch(rest)
		if m == nil {
			t.Fatalf("unexpected %q in %q", rest, filter)
		}
		rest = rest[len(m[0]):]
		return labels[m[1]] == m[2]
	}
	group = func() bool {
		v := element()
		var op byte
		for {
			rest = strings.TrimLeft(rest, " ")
			if rest == "" || rest[0] == ')' {
				return v
			}
			if op != 0 && rest[0] != op {
				t.Fatalf("group mixes + and | in %q", filter)
			}
			op = rest[0]
			rest = rest[1:]
			next := element()
			switch op {
			case '+':
				v = v && next
			case '|':
				v = v || next
			default:
				t.Fatalf("unexpected operator %q in %q", op, filter)
			}
		}
	}
	v := group()
	if rest != "" {
		t.Fatalf("trailing %q in %q", rest, filter)
	}
	return v
}

// podLabels builds a pod's labels under the OpenRiti keys, the OpenChoreo keys or both.
func podLabels(openRiti, openChoreo bool, values map[Label]string) map[string]string {
	labels := map[string]string{}
	for l, v := range values {
		if openRiti {
			labels[l.Key] = v
		}
		if openChoreo {
			labels[l.LegacyKey] = v
		}
	}
	return labels
}

func TestBuildFilterMatchesEitherPrefix(t *testing.T) {
	scope := map[Label]string{LabelNamespace: "default", LabelEnvironmentUID: "env-1", LabelProjectUID: "proj-1"}
	with := func(extra map[Label]string) map[Label]string {
		values := map[Label]string{}
		for l, v := range scope {
			values[l] = v
		}
		for l, v := range extra {
			values[l] = v
		}
		return values
	}
	mainLine := with(map[Label]string{LabelComponentUID: "comp-1"})
	releaseLine := with(map[Label]string{LabelReleaseLineUID: "line-1", LabelReleaseLineComponentUID: "comp-1"})
	otherComponent := with(map[Label]string{LabelComponentUID: "comp-2"})

	pods := map[string]map[string]string{
		"main line, OpenChoreo keys":    podLabels(false, true, mainLine),
		"main line, both keys":          podLabels(true, true, mainLine),
		"main line, OpenRiti keys":      podLabels(true, false, mainLine),
		"release line, OpenChoreo keys": podLabels(false, true, releaseLine),
		"release line, both keys":       podLabels(true, true, releaseLine),
		"release line, OpenRiti keys":   podLabels(true, false, releaseLine),
		"other component":               podLabels(true, true, otherComponent),
	}
	// A pod's namespace labels can carry the OpenRiti keys before the pod's own labels do.
	mixed := podLabels(true, false, scope)
	mixed[LabelComponentUID.LegacyKey] = "comp-1"
	pods["main line, mixed keys"] = mixed

	mainLinePods := []string{"main line, OpenChoreo keys", "main line, both keys", "main line, OpenRiti keys", "main line, mixed keys"}
	releaseLinePods := []string{"release line, OpenChoreo keys", "release line, both keys", "release line, OpenRiti keys"}
	tests := []struct {
		name      string
		component string
		line      string
		allLines  bool
		want      []string
	}{
		{name: "project", want: append(append([]string{"other component"}, mainLinePods...), releaseLinePods...)},
		{name: "main line", component: "comp-1", want: mainLinePods},
		{name: "every line", component: "comp-1", allLines: true, want: append(append([]string{}, mainLinePods...), releaseLinePods...)},
		{name: "one line", component: "comp-1", line: "line-1", want: releaseLinePods},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := map[string]bool{}
			for _, p := range tt.want {
				want[p] = true
			}
			filter := BuildFilter("default", "env-1", "proj-1", tt.component, tt.line, tt.allLines)
			for pod, labels := range pods {
				if got := matchFilter(t, filter, labels); got != want[pod] {
					t.Errorf("%s: matched = %v, want %v", pod, got, want[pod])
				}
			}
			if other := podLabels(true, true, with(map[Label]string{LabelEnvironmentUID: "env-2", LabelComponentUID: "comp-1"})); matchFilter(t, filter, other) {
				t.Errorf("matched a pod of another environment")
			}
		})
	}
}

func TestAllocationLabelPrefersOpenRiti(t *testing.T) {
	tests := []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{"OpenChoreo key", map[string]string{"openchoreo_dev_component": "checkout"}, "checkout"},
		{"both keys", map[string]string{"openchoreo_dev_component": "legacy", "openriti_dev_component": "checkout"}, "checkout"},
		{"OpenRiti key", map[string]string{"openriti_dev_component": "checkout"}, "checkout"},
		{"neither", map[string]string{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Allocation{Properties: AllocationProperties{Labels: tt.labels}}
			if got := a.Label(LabelComponent); got != tt.want {
				t.Errorf("Label() = %q, want %q", got, tt.want)
			}
		})
	}
}
