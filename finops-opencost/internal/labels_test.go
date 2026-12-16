// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/openchoreo/community-modules/finops-opencost/internal/api/gen"
	"github.com/openchoreo/community-modules/finops-opencost/internal/observer"
	"github.com/openchoreo/community-modules/finops-opencost/internal/opencost"
)

// prefixedPods is one component's pods before, during and after a migration to OpenRiti: one
// with the openchoreo.dev/ keys, one with both and one with the openriti.dev/ keys.
func prefixedPods(t *testing.T) string {
	t.Helper()
	values := map[opencost.Label]string{
		opencost.LabelComponentUID: componentUID,
		opencost.LabelComponent:    "checkout",
		opencost.LabelProjectUID:   projectUID,
		opencost.LabelProject:      "gcp",
		opencost.LabelEnvironment:  "development",
	}
	pod := func(openRiti, openChoreo bool) map[string]any {
		labels := map[string]string{}
		for l, v := range values {
			if openRiti {
				labels[l.Key] = v
			}
			if openChoreo {
				labels[l.LegacyKey] = v
			}
		}
		return map[string]any{
			"properties": map[string]any{"labels": labels},
			"cpuCost":    1.0, "cpuCoreHours": 1.0, "ramCost": 2.0, "ramByteHours": 2.0,
			"cpuEfficiency": 0.5, "ramEfficiency": 0.5,
		}
	}
	body, err := json.Marshal(map[string]any{"code": 200, "data": []any{map[string]any{
		"pod-openchoreo": pod(false, true),
		"pod-both":       pod(true, true),
		"pod-openriti":   pod(true, false),
	}}})
	if err != nil {
		t.Fatalf("marshal allocations: %v", err)
	}
	return string(body)
}

func TestGetComponentCostsCountsEachPodOnce(t *testing.T) {
	body := prefixedPods(t)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	h := newTestHandler(srv.URL, "http://unused")
	resp, err := h.GetComponentCosts(context.Background(), gen.GetComponentCostsRequestObject{
		Namespace:      "default",
		EnvironmentUid: openapi_types.UUID(mustUUID(environmentUID)),
		Params: gen.GetComponentCostsParams{
			ProjectUid:   uuidPtr(projectUID),
			ComponentUid: uuidPtr(componentUID),
			StartTime:    time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			EndTime:      time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC),
		},
	})
	if err != nil {
		t.Fatalf("GetComponentCosts error: %v", err)
	}
	ok, is := resp.(gen.GetComponentCosts200JSONResponse)
	if !is {
		t.Fatalf("expected 200 response, got %T", resp)
	}
	if requests != 1 {
		t.Errorf("OpenCost queried %d times, want 1", requests)
	}
	if len(ok.Body.Items) != 1 {
		t.Fatalf("expected 1 component, got %d", len(ok.Body.Items))
	}
	item := ok.Body.Items[0]
	if item.CpuCost != 3 || item.MemoryCost != 6 {
		t.Errorf("costs = cpu %v, memory %v, want 3 and 6", item.CpuCost, item.MemoryCost)
	}
	if item.ComponentUid.String() != componentUID || item.Component != "checkout" ||
		item.ProjectUid.String() != projectUID || item.Project != "gcp" || item.Environment != "development" {
		t.Errorf("unexpected metadata: %+v", item)
	}
}

func TestGetRecommendationsCountsEachPodOnce(t *testing.T) {
	body := prefixedPods(t)
	openCostSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	defer openCostSrv.Close()

	var metricsReq observer.MetricsQueryRequest
	observerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&metricsReq)
		_, _ = io.WriteString(w, `{"cpuUsage":[{"value":1.0}],"cpuRequests":[{"value":1.0}],"cpuLimits":[{"value":2.0}],
		  "memoryUsage":[{"value":536870912}],"memoryRequests":[{"value":536870912}],"memoryLimits":[{"value":1073741824}]}`)
	}))
	defer observerSrv.Close()

	h := newTestHandler(openCostSrv.URL, observerSrv.URL)
	ctx := context.WithValue(context.Background(), bearerTokenKey, "test-token")
	resp, err := h.GetRecommendations(ctx, gen.GetRecommendationsRequestObject{
		Namespace:      "default",
		EnvironmentUid: openapi_types.UUID(mustUUID(environmentUID)),
		Params: gen.GetRecommendationsParams{
			StartTime:   time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			EndTime:     time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC),
			Environment: "development",
		},
	})
	if err != nil {
		t.Fatalf("GetRecommendations error: %v", err)
	}
	ok, is := resp.(gen.GetRecommendations200JSONResponse)
	if !is {
		t.Fatalf("expected 200 response, got %T", resp)
	}
	if len(ok.Body.Items) != 1 {
		t.Fatalf("expected 1 recommendation, got %d", len(ok.Body.Items))
	}
	rec := ok.Body.Items[0]
	if rec.Current.CpuCost != 3 || rec.Current.MemoryCost != 6 {
		t.Errorf("current costs = cpu %v, memory %v, want 3 and 6", rec.Current.CpuCost, rec.Current.MemoryCost)
	}
	if rec.Component != "checkout" || rec.Project != "gcp" {
		t.Errorf("unexpected metadata: %+v", rec)
	}
	if metricsReq.SearchScope.Component != "checkout" || metricsReq.SearchScope.Project != "gcp" {
		t.Errorf("metrics query scope = %+v, want component checkout of project gcp", metricsReq.SearchScope)
	}
}
