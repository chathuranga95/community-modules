// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import (
	"encoding/json"
	"strings"
	"testing"
)

const testReleaseLineID = "93f65294-926f-475b-98f1-dc4f152f38da"

func queryJSON(t *testing.T, query map[string]interface{}) string {
	t.Helper()
	b, err := json.Marshal(query)
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	return string(b)
}

func TestReleaseLineScopeFilter(t *testing.T) {
	f := releaseLineFields{
		component:     LabelField{"new.c.uid", "old.c.uid"},
		line:          LabelField{"new.l.uid", "old.l.uid"},
		lineComponent: LabelField{"new.lc.uid", "old.lc.uid"},
	}
	tests := []struct {
		name        string
		componentID string
		lineID      string
		allLines    bool
		want        string
	}{
		{name: "no component or line", want: "null"},
		{name: "every line without a component", allLines: true, want: "null"},
		{name: "one line matches on its UID alone", componentID: "comp-uid", lineID: "next-uid",
			want: `{"bool":{"minimum_should_match":1,"should":[{"term":{"new.l.uid":"next-uid"}},{"term":{"old.l.uid":"next-uid"}}]}}`},
		{name: "one line takes precedence over every line", componentID: "comp-uid", lineID: "next-uid", allLines: true,
			want: `{"bool":{"minimum_should_match":1,"should":[{"term":{"new.l.uid":"next-uid"}},{"term":{"old.l.uid":"next-uid"}}]}}`},
		{name: "main line", componentID: "comp-uid",
			want: `{"bool":{"filter":[{"bool":{"minimum_should_match":1,"should":[{"term":{"new.c.uid":"comp-uid"}},{"term":{"old.c.uid":"comp-uid"}}]}}],` +
				`"must_not":[{"exists":{"field":"new.l.uid"}},{"exists":{"field":"old.l.uid"}}]}}`},
		{name: "every line", componentID: "comp-uid", allLines: true,
			want: `{"bool":{"minimum_should_match":1,"should":[{"term":{"new.c.uid":"comp-uid"}},{"term":{"old.c.uid":"comp-uid"}},` +
				`{"term":{"new.lc.uid":"comp-uid"}},{"term":{"old.lc.uid":"comp-uid"}}]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := queryJSON(t, releaseLineScopeFilter(f, tt.componentID, tt.lineID, tt.allLines))
			if got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestBuildComponentLogsQueryV1_ReleaseLine(t *testing.T) {
	qb := NewQueryBuilder("logs-")
	params := ComponentLogsQueryParamsV1{
		StartTime: "2025-06-15T00:00:00Z", EndTime: "2025-06-15T23:59:59Z",
		NamespaceName: "test-ns", ComponentID: "comp-uid", Limit: 10,
	}
	build := func() string {
		t.Helper()
		query, err := qb.BuildComponentLogsQueryV1(params)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return queryJSON(t, query)
	}

	mainLine := `"must_not":[{"exists":{"field":"kubernetes.labels.openriti_dev/release-line-uid"}},` +
		`{"exists":{"field":"kubernetes.labels.openchoreo_dev/release-line-uid"}}]`
	if got := build(); !strings.Contains(got, mainLine) || strings.Contains(got, "release-line-component-uid") {
		t.Errorf("a component query must cover its main line only: %s", got)
	}

	params.AllReleaseLines = true
	for _, field := range OSReleaseLineComponentID {
		if got := build(); !strings.Contains(got, `{"term":{"`+field+`":"comp-uid"}}`) {
			t.Errorf("an every line query must cover its release lines' pods: %s", got)
		}
	}

	params.ReleaseLineID = testReleaseLineID
	for _, field := range OSReleaseLineID {
		if got := build(); !strings.Contains(got, `{"term":{"`+field+`":"`+testReleaseLineID+`"}}`) ||
			strings.Contains(got, "component-uid") {
			t.Errorf("a release line query must match the line UID alone: %s", got)
		}
	}
}

func TestBuildComponentEventsQuery_ReleaseLine(t *testing.T) {
	qb := NewQueryBuilder("k8s-events-")
	query, err := qb.BuildComponentEventsQuery(EventsQueryParams{
		StartTime: "2026-06-05T00:00:00Z", EndTime: "2026-06-06T00:00:00Z",
		NamespaceName: "default", ComponentID: "comp-uid", ReleaseLineID: testReleaseLineID, Limit: 50,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !hasLabelTerm(mustConditions(t, query), EvReleaseLineID, testReleaseLineID) {
		t.Errorf("missing release line term on %s", EvReleaseLineID)
	}
	if strings.Contains(queryJSON(t, query), "component-uid") {
		t.Errorf("release line query must not filter on the component UID: %s", queryJSON(t, query))
	}
	want := LabelField{
		"resource.k8s.object.label.openriti.dev/release-line-uid",
		"resource.k8s.object.label.openchoreo.dev/release-line-uid",
	}
	if EvReleaseLineID != want {
		t.Errorf("unexpected release-line-uid field paths: %s", EvReleaseLineID)
	}
}

func TestBuildLogAlertingRuleQuery_ReleaseLine(t *testing.T) {
	qb := NewQueryBuilder("logs-")
	params := AlertingRuleRequest{
		Metadata: AlertingRuleMetadata{
			Name: "rule", ComponentUID: "comp-uid", ProjectUID: "proj-uid", EnvironmentUID: "env-uid",
		},
		Source:    AlertingRuleSource{Query: "error"},
		Condition: AlertingRuleCondition{Window: "5m"},
	}

	query, err := qb.BuildLogAlertingRuleQuery(params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mainLine := `"must_not":[{"exists":{"field":"kubernetes.labels.openriti_dev/release-line-uid"}},` +
		`{"exists":{"field":"kubernetes.labels.openchoreo_dev/release-line-uid"}}]`
	if got := queryJSON(t, query); !strings.Contains(got, mainLine) {
		t.Errorf("a main line rule must exclude release line documents: %s", got)
	}

	params.Metadata.ReleaseLineUID = testReleaseLineID
	query, err = qb.BuildLogAlertingRuleQuery(params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := `{"bool":{"minimum_should_match":1,"should":[` +
		`{"term":{"kubernetes.labels.openriti_dev/release-line-uid":"` + testReleaseLineID + `"}},` +
		`{"term":{"kubernetes.labels.openchoreo_dev/release-line-uid":"` + testReleaseLineID + `"}}]}}`
	if got := queryJSON(t, query); !strings.Contains(got, want) || strings.Contains(got, "component-uid") {
		t.Errorf("a release line rule must match the line UID alone: %s", got)
	}
}

// A release line's log and event entries are attributed to their component like the main line's.
func TestParseEntries_ReleaseLineComponentUID(t *testing.T) {
	const componentUID = "d2108e2c-f912-4cab-a0b4-71afde25c5ac"
	tests := map[string]struct{ logLabels, eventLabels map[string]interface{} }{
		"main line": {
			logLabels:   map[string]interface{}{"openchoreo_dev/component-uid": componentUID},
			eventLabels: map[string]interface{}{"k8s.object.label.openchoreo.dev/component-uid": componentUID},
		},
		"release line": {
			logLabels: map[string]interface{}{
				"openchoreo_dev/release-line-component-uid": componentUID,
				"openchoreo_dev/release-line-uid":           testReleaseLineID,
			},
			eventLabels: map[string]interface{}{
				"k8s.object.label.openchoreo.dev/release-line-component-uid": componentUID,
				"k8s.object.label.openchoreo.dev/release-line-uid":           testReleaseLineID,
			},
		},
		"OpenRiti release line": {
			logLabels: map[string]interface{}{
				"openriti_dev/release-line-component-uid": componentUID,
				"openriti_dev/release-line-uid":           testReleaseLineID,
			},
			eventLabels: map[string]interface{}{
				"k8s.object.label.openriti.dev/release-line-component-uid": componentUID,
				"k8s.object.label.openriti.dev/release-line-uid":           testReleaseLineID,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			log := ParseLogEntry(Hit{Source: map[string]interface{}{
				"kubernetes": map[string]interface{}{"labels": tt.logLabels},
			}})
			if log.ComponentID != componentUID {
				t.Errorf("log entry component UID = %q, want %q", log.ComponentID, componentUID)
			}
			event := ParseEventHit(Hit{Source: map[string]interface{}{"resource": tt.eventLabels}})
			if event.ComponentID != componentUID {
				t.Errorf("event entry component UID = %q, want %q", event.ComponentID, componentUID)
			}
		})
	}
}
