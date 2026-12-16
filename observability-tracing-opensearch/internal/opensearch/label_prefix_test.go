// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
)

// labelTermFilterJSON is the filter that matches a label's value under either prefix.
func labelTermFilterJSON(label, value string) string {
	return fmt.Sprintf(`{"bool":{"minimum_should_match":1,"should":[{"term":{"resource.openriti.dev/%[1]s":%[2]q}},{"term":{"resource.openchoreo.dev/%[1]s":%[2]q}}]}}`, label, value)
}

// spanMatches evaluates the subset of the OpenSearch query DSL the adapter builds against a span,
// given as its fields by full path.
func spanMatches(t *testing.T, clause interface{}, span map[string]string) bool {
	t.Helper()
	c, ok := clause.(map[string]interface{})
	if !ok || len(c) != 1 {
		t.Fatalf("unexpected clause %v", clause)
	}
	for kind, body := range c {
		b := body.(map[string]interface{})
		switch kind {
		case "bool":
			clauses := func(key string) []interface{} {
				list, _ := b[key].([]interface{})
				return list
			}
			required := append(clauses("filter"), clauses("must")...)
			for _, f := range required {
				if !spanMatches(t, f, span) {
					return false
				}
			}
			for _, f := range clauses("must_not") {
				if spanMatches(t, f, span) {
					return false
				}
			}
			should := clauses("should")
			if len(should) == 0 {
				return true
			}
			minimum := 0
			if v, ok := b["minimum_should_match"].(float64); ok {
				minimum = int(v)
			} else if len(required) == 0 {
				minimum = 1
			}
			matched := 0
			for _, f := range should {
				if spanMatches(t, f, span) {
					matched++
				}
			}
			return matched >= minimum
		case "term":
			for field, want := range b {
				got, ok := span[field]
				return ok && got == want
			}
		case "terms":
			for field, values := range b {
				got, ok := span[field]
				if !ok {
					return false
				}
				for _, want := range values.([]interface{}) {
					if got == want {
						return true
					}
				}
				return false
			}
		case "exists":
			_, ok := span[b["field"].(string)]
			return ok
		case "range":
			for field, bounds := range b {
				got := span[field]
				r := bounds.(map[string]interface{})
				if gte, ok := r["gte"].(string); ok && got < gte {
					return false
				}
				if lte, ok := r["lte"].(string); ok && got > lte {
					return false
				}
			}
			return true
		}
		t.Fatalf("unsupported clause %q", kind)
	}
	return false
}

// Spans of a main line and two release lines of component comp-c, and of another component, each
// labelled as OpenChoreo 1.3, a migrating installation and OpenRiti label them. The pods of the
// tagged line carry the component UID under the main line's label too.
func labelPrefixSpans() map[string]map[string]string {
	phases := map[string][]string{
		"openchoreo": {"openchoreo.dev/"},
		"both":       {"openriti.dev/", "openchoreo.dev/"},
		"openriti":   {"openriti.dev/"},
	}
	workloads := map[string]map[string]string{
		"main": {
			"component-uid": "comp-c", "project-uid": "proj-p", "environment-uid": "env-e", "namespace": "ns-n",
		},
		"line": {
			"release-line-component-uid": "comp-c", "release-line-uid": "line-l",
			"project-uid": "proj-p", "environment-uid": "env-e", "namespace": "ns-n",
		},
		"tagged-line": {
			"component-uid": "comp-c", "release-line-component-uid": "comp-c", "release-line-uid": "line-m",
			"project-uid": "proj-p", "environment-uid": "env-e", "namespace": "ns-n",
		},
		"other": {
			"component-uid": "comp-d", "project-uid": "proj-q", "environment-uid": "env-f", "namespace": "ns-m",
		},
	}
	spans := map[string]map[string]string{}
	for phase, prefixes := range phases {
		for workload, labels := range workloads {
			span := map[string]string{"startTime": "2026-01-01T00:10:00Z", "endTime": "2026-01-01T00:20:00Z"}
			for _, prefix := range prefixes {
				for label, value := range labels {
					span["resource."+prefix+label] = value
				}
			}
			spans[phase+"/"+workload] = span
		}
	}
	return spans
}

func TestTraceQueries_LabelPrefixes(t *testing.T) {
	phases := func(workload string) []string {
		return []string{"both/" + workload, "openchoreo/" + workload, "openriti/" + workload}
	}
	tests := map[string]struct {
		params TracesRequestParams
		want   []string
	}{
		"main line": {
			params: TracesRequestParams{ComponentUIDs: []string{"comp-c"}},
			want:   phases("main"),
		},
		"every line": {
			params: TracesRequestParams{ComponentUIDs: []string{"comp-c"}, AllReleaseLines: true},
			want:   append(append(phases("line"), phases("main")...), phases("tagged-line")...),
		},
		"one release line": {
			params: TracesRequestParams{ComponentUIDs: []string{"comp-c"}, ReleaseLineUID: "line-l"},
			want:   phases("line"),
		},
		"namespace": {
			params: TracesRequestParams{Namespace: "ns-m"},
			want:   phases("other"),
		},
		"project": {
			params: TracesRequestParams{ProjectUID: "proj-p"},
			want:   append(append(phases("line"), phases("main")...), phases("tagged-line")...),
		},
		"environment": {
			params: TracesRequestParams{EnvironmentUID: "env-f"},
			want:   phases("other"),
		},
		"full scope": {
			params: TracesRequestParams{ComponentUIDs: []string{"comp-c"}, ProjectUID: "proj-p", EnvironmentUID: "env-e", Namespace: "ns-n"},
			want:   phases("main"),
		},
	}
	builders := map[string]func(TracesRequestParams) map[string]interface{}{
		"spans":  BuildTracesQuery,
		"traces": BuildTracesAggregationQuery,
	}
	spans := labelPrefixSpans()
	for name, tt := range tests {
		for builderName, build := range builders {
			t.Run(name+"/"+builderName, func(t *testing.T) {
				tt.params.StartTime = "2026-01-01T00:00:00Z"
				tt.params.EndTime = "2026-01-01T01:00:00Z"
				tt.params.Limit = 10
				b, err := json.Marshal(build(tt.params))
				if err != nil {
					t.Fatalf("failed to marshal query: %v", err)
				}
				var query map[string]interface{}
				if err := json.Unmarshal(b, &query); err != nil {
					t.Fatalf("failed to unmarshal query: %v", err)
				}

				// Each span is one document: one carrying both prefixes is matched, and counted, once.
				var got []string
				for spanName, span := range spans {
					if spanMatches(t, query["query"], span) {
						got = append(got, spanName)
					}
				}
				sort.Strings(got)
				sort.Strings(tt.want)
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("matched spans = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

func TestParseSpanEntry_LabelPrefixes(t *testing.T) {
	tests := map[string]struct {
		resource                   map[string]interface{}
		wantComponent, wantProject string
	}{
		"openchoreo.dev only": {
			resource:      map[string]interface{}{"openchoreo.dev/component-uid": "comp-old", "openchoreo.dev/project-uid": "proj-old"},
			wantComponent: "comp-old", wantProject: "proj-old",
		},
		"both prefixes": {
			resource: map[string]interface{}{
				"openchoreo.dev/component-uid": "comp-old", "openchoreo.dev/project-uid": "proj-old",
				"openriti.dev/component-uid": "comp-new", "openriti.dev/project-uid": "proj-new",
			},
			wantComponent: "comp-new", wantProject: "proj-new",
		},
		"openriti.dev only": {
			resource:      map[string]interface{}{"openriti.dev/component-uid": "comp-new", "openriti.dev/project-uid": "proj-new"},
			wantComponent: "comp-new", wantProject: "proj-new",
		},
		"empty openriti.dev value": {
			resource: map[string]interface{}{
				"openchoreo.dev/component-uid": "comp-old", "openchoreo.dev/project-uid": "proj-old",
				"openriti.dev/component-uid": "", "openriti.dev/project-uid": "",
			},
			wantComponent: "comp-old", wantProject: "proj-old",
		},
		"release line, openchoreo.dev only": {
			resource:      map[string]interface{}{"openchoreo.dev/release-line-component-uid": "comp-old", "openchoreo.dev/release-line-uid": "line-l"},
			wantComponent: "comp-old",
		},
		"release line, both prefixes": {
			resource: map[string]interface{}{
				"openchoreo.dev/release-line-component-uid": "comp-old", "openchoreo.dev/release-line-uid": "line-l",
				"openriti.dev/release-line-component-uid": "comp-new", "openriti.dev/release-line-uid": "line-l",
			},
			wantComponent: "comp-new",
		},
		"release line, openriti.dev only": {
			resource:      map[string]interface{}{"openriti.dev/release-line-component-uid": "comp-new", "openriti.dev/release-line-uid": "line-l"},
			wantComponent: "comp-new",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			span := ParseSpanEntry(Hit{Source: map[string]interface{}{"resource": tt.resource}})
			if span.OpenChoreoComponentUID != tt.wantComponent {
				t.Errorf("component UID = %q, want %q", span.OpenChoreoComponentUID, tt.wantComponent)
			}
			if span.OpenChoreoProjectUID != tt.wantProject {
				t.Errorf("project UID = %q, want %q", span.OpenChoreoProjectUID, tt.wantProject)
			}
			if !reflect.DeepEqual(span.ResourceAttributes, tt.resource) {
				t.Errorf("resource attributes = %v, want them as stored: %v", span.ResourceAttributes, tt.resource)
			}
		})
	}
}
