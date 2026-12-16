// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"encoding/json"
	"testing"

	osearch "github.com/openchoreo/community-modules/observability-logs-opensearch/internal/opensearch"
)

// normalizeTerms rewrites each term as OpenSearch returns a stored monitor's query:
// {"field": {"value": ..., "boost": 1.0}}.
func normalizeTerms(v interface{}) interface{} {
	switch node := v.(type) {
	case map[string]interface{}:
		for key, child := range node {
			if term, ok := child.(map[string]interface{}); ok && key == "term" {
				for field, value := range term {
					if s, ok := value.(string); ok {
						term[field] = map[string]interface{}{"value": s, "boost": 1.0}
					}
				}
				continue
			}
			node[key] = normalizeTerms(child)
		}
	case []interface{}:
		for i, child := range node {
			node[i] = normalizeTerms(child)
		}
	}
	return v
}

// A rule read back names its component, project and environment, whether its monitor matches the
// labels under both prefixes or, built by an earlier version, under openchoreo.dev/ alone.
func TestParseMonitor_LabelPrefixes(t *testing.T) {
	const (
		componentUID   = "d2108e2c-f912-4cab-a0b4-71afde25c5ac"
		projectUID     = "31e18226-49ce-48e7-a09b-d1f764d61a19"
		environmentUID = "7d1b44c7-d5f5-4bbd-a659-015139e98e0e"
	)
	built, err := osearch.NewQueryBuilder("container-logs-").BuildLogAlertingRuleMonitorBody(osearch.AlertingRuleRequest{
		Metadata: osearch.AlertingRuleMetadata{
			Name: "rule", Namespace: "ns", ComponentUID: componentUID, ProjectUID: projectUID, EnvironmentUID: environmentUID,
		},
		Source:    osearch.AlertingRuleSource{Query: "error"},
		Condition: osearch.AlertingRuleCondition{Enabled: true, Window: "5m", Interval: "1m", Operator: "gt", Threshold: 3},
	})
	if err != nil {
		t.Fatalf("build monitor: %v", err)
	}
	raw, err := json.Marshal(built)
	if err != nil {
		t.Fatalf("marshal monitor: %v", err)
	}

	legacyQuery := map[string]interface{}{
		"size": 0,
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"filter": []interface{}{
					map[string]interface{}{"term": map[string]interface{}{
						"kubernetes.labels.openchoreo_dev/component-uid": map[string]interface{}{"value": componentUID, "boost": 1.0},
					}},
					map[string]interface{}{"term": map[string]interface{}{
						"kubernetes.labels.openchoreo_dev/environment-uid": map[string]interface{}{"value": environmentUID, "boost": 1.0},
					}},
					map[string]interface{}{"term": map[string]interface{}{
						"kubernetes.labels.openchoreo_dev/project-uid": map[string]interface{}{"value": projectUID, "boost": 1.0},
					}},
				},
			},
		},
	}

	for name, edit := range map[string]func(monitor map[string]interface{}){
		"both prefixes, as built":  func(map[string]interface{}) {},
		"both prefixes, as stored": func(m map[string]interface{}) { normalizeTerms(m) },
		"openchoreo.dev/ only, from an earlier version": func(m map[string]interface{}) {
			search := m["inputs"].([]interface{})[0].(map[string]interface{})["search"].(map[string]interface{})
			search["query"] = legacyQuery
		},
	} {
		t.Run(name, func(t *testing.T) {
			var monitor map[string]interface{}
			if err := json.Unmarshal(raw, &monitor); err != nil {
				t.Fatalf("unmarshal monitor: %v", err)
			}
			edit(monitor)

			resp, err := parseMonitorToAlertRuleResponse(monitor)
			if err != nil {
				t.Fatalf("parse monitor: %v", err)
			}
			m := resp.Metadata
			if m == nil {
				t.Fatal("no metadata")
			}
			if m.ComponentUid == nil || m.ComponentUid.String() != componentUID {
				t.Errorf("component UID = %v, want %s", m.ComponentUid, componentUID)
			}
			if m.ProjectUid == nil || m.ProjectUid.String() != projectUID {
				t.Errorf("project UID = %v, want %s", m.ProjectUid, projectUID)
			}
			if m.EnvironmentUid == nil || m.EnvironmentUid.String() != environmentUID {
				t.Errorf("environment UID = %v, want %s", m.EnvironmentUid, environmentUID)
			}
		})
	}
}
