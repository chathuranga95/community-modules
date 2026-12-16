// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Label prefixes a record can carry: OpenChoreo's, both during a migration, and OpenRiti's.
var labelPrefixCases = []struct {
	name     string
	prefixes []string
}{
	{"openchoreo.dev only", []string{LegacyLabelPrefix}},
	{"both prefixes", []string{LabelPrefix, LegacyLabelPrefix}},
	{"openriti.dev only", []string{LabelPrefix}},
}

// record is a flattened OpenSearch document: field path to value.
type record struct {
	id     string
	fields map[string]string
}

// newRecord returns a record carrying the labels under each of the prefixes, at the paths path
// gives, plus the fields in extra.
func newRecord(id string, prefixes []string, path func(key string) string, labels, extra map[string]string) record {
	r := record{id: id, fields: map[string]string{}}
	for _, prefix := range prefixes {
		for name, value := range labels {
			r.fields[path(prefix+name)] = value
		}
	}
	for field, value := range extra {
		r.fields[field] = value
	}
	return r
}

// matchingIDs evaluates a query on the records, as OpenSearch would for the clauses the adapter
// builds, and returns the IDs of the hits in record order.
func matchingIDs(t *testing.T, query map[string]interface{}, records []record) []string {
	t.Helper()
	raw, err := json.Marshal(query["query"])
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	var clause map[string]interface{}
	if err := json.Unmarshal(raw, &clause); err != nil {
		t.Fatalf("unmarshal query: %v", err)
	}
	var ids []string
	for _, r := range records {
		if matches(t, clause, r.fields) {
			ids = append(ids, r.id)
		}
	}
	return ids
}

func matches(t *testing.T, clause map[string]interface{}, fields map[string]string) bool {
	t.Helper()
	for kind, body := range clause {
		switch kind {
		case "bool":
			b := body.(map[string]interface{})
			for _, occur := range []string{"must", "filter"} {
				for _, c := range clauses(b[occur]) {
					if !matches(t, c, fields) {
						return false
					}
				}
			}
			for _, c := range clauses(b["must_not"]) {
				if matches(t, c, fields) {
					return false
				}
			}
			should := clauses(b["should"])
			if len(should) == 0 {
				continue
			}
			minimum := 0.0
			if len(clauses(b["must"])) == 0 && len(clauses(b["filter"])) == 0 {
				minimum = 1
			}
			if m, ok := b["minimum_should_match"].(float64); ok {
				minimum = m
			}
			matched := 0.0
			for _, c := range should {
				if matches(t, c, fields) {
					matched++
				}
			}
			if matched < minimum {
				return false
			}
		case "term":
			for field, value := range body.(map[string]interface{}) {
				if v, ok := value.(map[string]interface{}); ok {
					value = v["value"]
				}
				if got, ok := fields[field]; !ok || got != value {
					return false
				}
			}
		case "exists":
			if _, ok := fields[body.(map[string]interface{})["field"].(string)]; !ok {
				return false
			}
		case "range", "wildcard":
			// Time ranges and log text are not under test.
		default:
			t.Fatalf("unsupported clause %q", kind)
		}
	}
	return true
}

func clauses(v interface{}) []map[string]interface{} {
	list, _ := v.([]interface{})
	out := make([]map[string]interface{}, 0, len(list))
	for _, c := range list {
		out = append(out, c.(map[string]interface{}))
	}
	return out
}

const (
	testComponentUID   = "comp-uid"
	testOtherUID       = "other-comp-uid"
	testProjectUID     = "proj-uid"
	testEnvironmentUID = "env-uid"
	testResourceUID    = "res-uid"
)

// componentRecords returns, per label prefix case, a main line record, a release line record and a
// record of another component, plus records carrying the component UID with a release line label
// under one prefix only.
func componentRecords(path func(key string) string) []record {
	scope := map[string]string{
		NamespaceName: "default", ProjectID: testProjectUID, EnvironmentID: testEnvironmentUID,
	}
	with := func(extra map[string]string) map[string]string {
		labels := map[string]string{}
		for k, v := range scope {
			labels[k] = v
		}
		for k, v := range extra {
			labels[k] = v
		}
		return labels
	}
	var records []record
	for _, c := range labelPrefixCases {
		records = append(records,
			newRecord("main/"+c.name, c.prefixes, path, with(map[string]string{ComponentID: testComponentUID}), nil),
			newRecord("line/"+c.name, c.prefixes, path, with(map[string]string{
				ReleaseLineComponentID: testComponentUID, ReleaseLineID: testReleaseLineID,
			}), nil),
			newRecord("other/"+c.name, c.prefixes, path, with(map[string]string{ComponentID: testOtherUID}), nil),
		)
	}
	for _, prefix := range []string{LabelPrefix, LegacyLabelPrefix} {
		r := newRecord("component with line label under "+prefix, []string{LabelPrefix, LegacyLabelPrefix}, path,
			with(map[string]string{ComponentID: testComponentUID}), map[string]string{path(prefix + ReleaseLineID): testReleaseLineID})
		records = append(records, r)
	}
	return records
}

// idsWithPrefix returns the IDs of every label prefix case's record of each kind.
func idsWithPrefix(kinds ...string) []string {
	var ids []string
	for _, kind := range kinds {
		for _, c := range labelPrefixCases {
			ids = append(ids, kind+c.name)
		}
	}
	return ids
}

func sorted(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func assertIDs(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(sorted(got), sorted(want)) {
		t.Errorf("matched %v, want %v", got, want)
	}
}

// Each record matches once whatever prefixes it carries, so a record carrying both is not counted
// twice, and a main line excludes records with a release line label under either prefix.
func TestComponentQueries_LabelPrefixes(t *testing.T) {
	logs := componentRecords(logLabelPath)
	events := componentRecords(eventLabelPath)
	qb := NewQueryBuilder("container-logs-")

	tests := []struct {
		name     string
		allLines bool
		lineID   string
		wantIDs  []string
	}{
		{name: "main line", wantIDs: idsWithPrefix("main/")},
		{name: "every line", allLines: true, wantIDs: append(idsWithPrefix("main/", "line/"),
			"component with line label under "+LabelPrefix, "component with line label under "+LegacyLabelPrefix)},
		{name: "one line", lineID: testReleaseLineID, wantIDs: append(idsWithPrefix("line/"),
			"component with line label under "+LabelPrefix, "component with line label under "+LegacyLabelPrefix)},
	}
	for _, tt := range tests {
		t.Run(tt.name+" logs", func(t *testing.T) {
			query, err := qb.BuildComponentLogsQueryV1(ComponentLogsQueryParamsV1{
				StartTime: "2026-12-15T00:00:00Z", EndTime: "2026-12-15T01:00:00Z",
				NamespaceName: "default", ProjectID: testProjectUID, EnvironmentID: testEnvironmentUID,
				ComponentID: testComponentUID, ReleaseLineID: tt.lineID, AllReleaseLines: tt.allLines,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertIDs(t, matchingIDs(t, query, logs), tt.wantIDs)
		})
		t.Run(tt.name+" events", func(t *testing.T) {
			query, err := qb.BuildComponentEventsQuery(EventsQueryParams{
				StartTime: "2026-12-15T00:00:00Z", EndTime: "2026-12-15T01:00:00Z",
				NamespaceName: "default", ProjectID: testProjectUID, EnvironmentID: testEnvironmentUID,
				ComponentID: testComponentUID, ReleaseLineID: tt.lineID, AllReleaseLines: tt.allLines,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertIDs(t, matchingIDs(t, query, events), tt.wantIDs)
		})
	}
}

// An alert rule counts each matching record once, so a record carrying both prefixes does not
// raise the count.
func TestLogAlertingRuleQuery_LabelPrefixes(t *testing.T) {
	logs := componentRecords(logLabelPath)
	qb := NewQueryBuilder("container-logs-")
	for name, tt := range map[string]struct {
		lineID  string
		wantIDs []string
	}{
		"main line": {wantIDs: idsWithPrefix("main/")},
		"release line": {lineID: testReleaseLineID, wantIDs: append(idsWithPrefix("line/"),
			"component with line label under "+LabelPrefix, "component with line label under "+LegacyLabelPrefix)},
	} {
		t.Run(name, func(t *testing.T) {
			query, err := qb.BuildLogAlertingRuleQuery(AlertingRuleRequest{
				Metadata: AlertingRuleMetadata{
					Name: "rule", ComponentUID: testComponentUID, ProjectUID: testProjectUID,
					EnvironmentUID: testEnvironmentUID, ReleaseLineUID: tt.lineID,
				},
				Source:    AlertingRuleSource{Query: "error"},
				Condition: AlertingRuleCondition{Window: "5m"},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := matchingIDs(t, query, logs)
			assertIDs(t, got, tt.wantIDs)
			if len(got) != len(tt.wantIDs) {
				t.Errorf("hits.total would be %d, want %d", len(got), len(tt.wantIDs))
			}
		})
	}
}

func TestResourceQueries_LabelPrefixes(t *testing.T) {
	resourceRecords := func(path func(key string) string) []record {
		var records []record
		for _, c := range labelPrefixCases {
			for id, resource := range map[string]string{"resource/": testResourceUID, "other/": "other-res-uid"} {
				records = append(records, newRecord(id+c.name, c.prefixes, path, map[string]string{
					NamespaceName: "default", ProjectID: testProjectUID, EnvironmentID: testEnvironmentUID,
					ResourceID: resource,
				}, nil))
			}
		}
		return records
	}
	qb := NewQueryBuilder("prefix-")

	logsQuery, err := qb.BuildResourceLogsQuery(ResourceLogsQueryParams{
		StartTime: "2026-12-15T00:00:00Z", EndTime: "2026-12-15T01:00:00Z",
		NamespaceName: "default", ProjectID: testProjectUID, ResourceID: testResourceUID, EnvironmentID: testEnvironmentUID,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertIDs(t, matchingIDs(t, logsQuery, resourceRecords(logLabelPath)), idsWithPrefix("resource/"))

	eventsQuery, err := qb.BuildResourceEventsQuery(ResourceEventsQueryParams{
		StartTime: "2026-12-15T00:00:00Z", EndTime: "2026-12-15T01:00:00Z",
		NamespaceName: "default", ProjectID: testProjectUID, ResourceID: testResourceUID, EnvironmentID: testEnvironmentUID,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertIDs(t, matchingIDs(t, eventsQuery, resourceRecords(eventLabelPath)), idsWithPrefix("resource/"))
}

// The openchoreo.dev/ paths are the ones earlier versions queried, so OpenChoreo records match as
// before.
func TestLabelFieldPaths(t *testing.T) {
	tests := map[string]struct {
		got  LabelField
		want LabelField
	}{
		"log component": {OSComponentID, LabelField{
			"kubernetes.labels.openriti_dev/component-uid", "kubernetes.labels.openchoreo_dev/component-uid",
		}},
		"log release line component": {OSReleaseLineComponentID, LabelField{
			"kubernetes.labels.openriti_dev/release-line-component-uid",
			"kubernetes.labels.openchoreo_dev/release-line-component-uid",
		}},
		"event namespace": {EvNamespaceName, LabelField{
			"resource.k8s.object.label.openriti.dev/namespace", "resource.k8s.object.label.openchoreo.dev/namespace",
		}},
	}
	for name, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s: got %v, want %v", name, tt.got, tt.want)
		}
	}
}

// A label is read under openriti.dev/ first and openchoreo.dev/ otherwise.
func TestParseEntries_LabelPrefixes(t *testing.T) {
	labels := map[string]string{
		ComponentID: "comp", ComponentName: "c", ProjectID: "proj", ProjectName: "p",
		EnvironmentID: "env", EnvironmentName: "e", NamespaceName: "ns",
		ResourceID: "res", ResourceName: "r",
	}
	for _, c := range labelPrefixCases {
		t.Run(c.name, func(t *testing.T) {
			logLabels := map[string]interface{}{}
			eventResource := map[string]interface{}{}
			for _, prefix := range c.prefixes {
				for name, value := range labels {
					// A legacy value differs, so reading it instead of OpenRiti's shows.
					if prefix == LegacyLabelPrefix && len(c.prefixes) > 1 {
						value = "legacy-" + value
					}
					logLabels[ReplaceDots(prefix+name)] = value
					eventResource[evLabelKey+prefix+name] = value
				}
			}

			log := ParseLogEntry(Hit{Source: map[string]interface{}{
				"kubernetes": map[string]interface{}{"labels": logLabels},
			}})
			event := ParseEventHit(Hit{Source: map[string]interface{}{"resource": eventResource}})
			want := []string{"comp", "c", "proj", "p", "env", "e", "ns", "res", "r"}
			gotLog := []string{log.ComponentID, log.ComponentName, log.ProjectID, log.ProjectName,
				log.EnvironmentID, log.EnvironmentName, log.NamespaceName, log.ResourceID, log.ResourceName}
			gotEvent := []string{event.ComponentID, event.ComponentName, event.ProjectID, event.ProjectName,
				event.EnvironmentID, event.EnvironmentName, event.NamespaceName, event.ResourceID, event.ResourceName}
			if !slices.Equal(gotLog, want) {
				t.Errorf("log entry labels = %v, want %v", gotLog, want)
			}
			if !slices.Equal(gotEvent, want) {
				t.Errorf("event entry labels = %v, want %v", gotEvent, want)
			}
		})
	}
}

// Every event label the adapter queries is mapped under both prefixes by the index template, and
// the upgrade script adds the openriti.dev/ ones to existing indices.
func TestEventLabelMappings(t *testing.T) {
	read := func(path string, re *regexp.Regexp) map[string]interface{} {
		t.Helper()
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		m := re.FindSubmatch(src)
		if m == nil {
			t.Fatalf("no mapping found in %s", path)
		}
		var mapping map[string]interface{}
		if err := json.Unmarshal(m[1], &mapping); err != nil {
			t.Fatalf("parse mapping in %s: %v", path, err)
		}
		return mapping
	}
	template := read("../../init/setup-opensearch.sh", regexp.MustCompile(`(?s)k8sEventsIndexTemplate='(.*?\n})'`))
	upgrade := read("../../scripts/upgrade-to-0-10.sh", regexp.MustCompile(`(?s)_mapping\?allow_no_indices=true" -d '(.*?\n})'`))

	// keyword reports whether a dotted field path is mapped as a keyword.
	keyword := func(properties map[string]interface{}, field string) bool {
		parts := strings.SplitN(field, "/", 2)
		path := strings.Split(parts[0], ".")
		path[len(path)-1] += "/" + parts[1]
		var node interface{} = properties
		for _, p := range path {
			props, _ := node.(map[string]interface{})["properties"].(map[string]interface{})
			if node = props[p]; node == nil {
				return false
			}
		}
		return node.(map[string]interface{})["type"] == "keyword"
	}
	templateMappings := template["template"].(map[string]interface{})["mappings"].(map[string]interface{})
	for _, field := range []LabelField{
		EvComponentName, EvComponentID, EvProjectName, EvProjectID, EvResourceName, EvResourceID,
		EvEnvironmentName, EvEnvironmentID, EvReleaseLineID, EvReleaseLineComponentID, EvNamespaceName,
	} {
		for _, path := range field {
			if !keyword(templateMappings, path) {
				t.Errorf("index template does not map %s as a keyword", path)
			}
		}
		if !keyword(upgrade, field[0]) {
			t.Errorf("upgrade script does not map %s as a keyword", field[0])
		}
	}
}
