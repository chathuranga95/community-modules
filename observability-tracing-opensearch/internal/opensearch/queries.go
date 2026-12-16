// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import "strings"

const sortOrderDesc = "desc"

// sanitizeWildcardValue escapes OpenSearch wildcard metacharacters from user-provided values
// to prevent wildcard injection attacks. Escaped characters: \, ", *, ?
func sanitizeWildcardValue(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `*`, `\*`)
	s = strings.ReplaceAll(s, `?`, `\?`)
	return s
}

// BuildTracesQuery builds a query for retrieving spans matching the given parameters.
func BuildTracesQuery(params TracesRequestParams) map[string]interface{} {
	filterConditions := []map[string]interface{}{
		{
			"range": map[string]interface{}{
				"startTime": map[string]interface{}{
					"gte": params.StartTime,
				},
			},
		},
		{
			"range": map[string]interface{}{
				"endTime": map[string]interface{}{
					"lte": params.EndTime,
				},
			},
		},
	}

	// Add TraceID filter if present
	if params.TraceID != "" {
		filterConditions = append(filterConditions, map[string]interface{}{
			"wildcard": map[string]interface{}{
				"traceId": sanitizeWildcardValue(params.TraceID),
			},
		})
	}

	filterConditions = append(filterConditions, scopeFilters(params)...)

	query := map[string]interface{}{
		"size": params.Limit,
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"filter": filterConditions,
			},
		},
		"sort": []map[string]interface{}{
			{
				"startTime": map[string]interface{}{
					"order": params.SortOrder,
				},
			},
		},
	}

	return query
}

// BuildTracesAggregationQuery builds an aggregation query that groups spans by traceId,
// so that the limit parameter controls the number of distinct traces returned.
func BuildTracesAggregationQuery(params TracesRequestParams) map[string]interface{} {
	filterConditions := []map[string]interface{}{
		{
			"range": map[string]interface{}{
				"startTime": map[string]interface{}{
					"gte": params.StartTime,
				},
			},
		},
		{
			"range": map[string]interface{}{
				"endTime": map[string]interface{}{
					"lte": params.EndTime,
				},
			},
		},
	}

	filterConditions = append(filterConditions, scopeFilters(params)...)

	sortOrder := params.SortOrder
	if sortOrder == "" {
		sortOrder = sortOrderDesc
	}

	query := map[string]interface{}{
		"size": 0,
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"filter": filterConditions,
			},
		},
		"aggs": map[string]interface{}{
			// Count only traces with an in-window root span, matching what's returned.
			"trace_count": map[string]interface{}{
				"filter": map[string]interface{}{
					"term": map[string]interface{}{
						"parentSpanId": "",
					},
				},
				"aggs": map[string]interface{}{
					"distinct_traces": map[string]interface{}{
						"cardinality": map[string]interface{}{
							"field": "traceId",
						},
					},
				},
			},
			"traces": map[string]interface{}{
				"terms": map[string]interface{}{
					"field": "traceId",
					"size":  params.Limit,
					"order": map[string]interface{}{
						"min_start_time": sortOrder,
					},
				},
				"aggs": map[string]interface{}{
					"earliest_span": map[string]interface{}{
						"top_hits": map[string]interface{}{
							"size": 1,
							"sort": []map[string]interface{}{
								{
									"startTime": map[string]interface{}{
										"order": "asc",
									},
								},
							},
							"_source": []string{"spanId", "name", "parentSpanId", "startTime", "kind"},
						},
					},
					"root_span": map[string]interface{}{
						"filter": map[string]interface{}{
							"term": map[string]interface{}{
								"parentSpanId": "",
							},
						},
						"aggs": map[string]interface{}{
							"hit": map[string]interface{}{
								"top_hits": map[string]interface{}{
									"size":    1,
									"_source": []string{"spanId", "name", "startTime", "kind"},
								},
							},
						},
					},
					"latest_span": map[string]interface{}{
						"top_hits": map[string]interface{}{
							"size": 1,
							"sort": []map[string]interface{}{
								{
									"endTime": map[string]interface{}{
										"order": sortOrderDesc,
									},
								},
							},
							"_source": []string{"endTime"},
						},
					},
					"error_span_count": map[string]interface{}{
						"filter": map[string]interface{}{
							"term": map[string]interface{}{
								"status.code": map[string]interface{}{
									"value":            "error",
									"case_insensitive": true,
								},
							},
						},
					},
					"min_start_time": map[string]interface{}{
						"min": map[string]interface{}{
							"field": "startTime",
						},
					},
				},
			},
		},
	}

	return query
}

// BuildSpanDetailsQuery builds a query for retrieving a specific span by traceId and spanId.
func BuildSpanDetailsQuery(traceID string, spanID string) map[string]interface{} {
	filterConditions := []map[string]interface{}{
		{
			"term": map[string]interface{}{
				"traceId": traceID,
			},
		},
		{
			"term": map[string]interface{}{
				"spanId": spanID,
			},
		},
	}

	query := map[string]interface{}{
		"size": 1,
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"filter": filterConditions,
			},
		},
	}

	return query
}

// labelPrefixes are the prefixes a workload's labels may carry: openriti.dev/ on OpenRiti,
// openchoreo.dev/ on OpenChoreo, and both while an installation migrates. The preferred one is
// first.
var labelPrefixes = []string{"openriti.dev/", "openchoreo.dev/"}

const (
	componentUIDLabel            = "component-uid"
	environmentUIDLabel          = "environment-uid"
	namespaceLabel               = "namespace"
	projectUIDLabel              = "project-uid"
	releaseLineUIDLabel          = "release-line-uid"
	releaseLineComponentUIDLabel = "release-line-component-uid"
)

// labelClauses returns a clause of the given kind, such as term or terms, on the resource
// attribute of each label under each prefix.
func labelClauses(kind string, value interface{}, labels ...string) []map[string]interface{} {
	clauses := make([]map[string]interface{}, 0, len(labels)*len(labelPrefixes))
	for _, label := range labels {
		for _, prefix := range labelPrefixes {
			clauses = append(clauses, map[string]interface{}{kind: map[string]interface{}{"resource." + prefix + label: value}})
		}
	}
	return clauses
}

// labelExistsClauses returns an exists clause on the resource attribute of the label under each
// prefix.
func labelExistsClauses(label string) []map[string]interface{} {
	clauses := make([]map[string]interface{}, 0, len(labelPrefixes))
	for _, prefix := range labelPrefixes {
		clauses = append(clauses, map[string]interface{}{"exists": map[string]interface{}{"field": "resource." + prefix + label}})
	}
	return clauses
}

// anyOf matches a span that matches at least one of the clauses. A span that matches several
// still counts once.
func anyOf(clauses []map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"bool": map[string]interface{}{
			"should":               clauses,
			"minimum_should_match": 1,
		},
	}
}

// scopeFilters returns the filters on the component, environment, project and namespace of the
// spans.
func scopeFilters(params TracesRequestParams) []map[string]interface{} {
	var filters []map[string]interface{}
	if filter := componentScopeFilter(params.ComponentUIDs, params.ReleaseLineUID, params.AllReleaseLines); filter != nil {
		filters = append(filters, filter)
	}
	if params.EnvironmentUID != "" {
		filters = append(filters, anyOf(labelClauses("term", params.EnvironmentUID, environmentUIDLabel)))
	}
	if params.ProjectUID != "" {
		filters = append(filters, anyOf(labelClauses("term", params.ProjectUID, projectUIDLabel)))
	}
	if params.Namespace != "" {
		filters = append(filters, anyOf(labelClauses("term", params.Namespace, namespaceLabel)))
	}
	return filters
}

// componentScopeFilter matches spans of components by release line. The component UIDs alone keep
// their main lines' spans, those with a component UID and no release line UID under either prefix.
// A release line's pods carry the component UID under another label than the main line's, so
// allLines matches either and covers every line. One release line matches on its UID alone.
// Returns nil without a component or a line.
func componentScopeFilter(componentUIDs []string, releaseLineUID string, allLines bool) map[string]interface{} {
	if releaseLineUID != "" {
		return anyOf(labelClauses("term", releaseLineUID, releaseLineUIDLabel))
	}
	if len(componentUIDs) == 0 {
		return nil
	}
	if allLines {
		return anyOf(labelClauses("terms", componentUIDs, componentUIDLabel, releaseLineComponentUIDLabel))
	}
	return map[string]interface{}{
		"bool": map[string]interface{}{
			"filter":   []map[string]interface{}{anyOf(labelClauses("terms", componentUIDs, componentUIDLabel))},
			"must_not": labelExistsClauses(releaseLineUIDLabel),
		},
	}
}
