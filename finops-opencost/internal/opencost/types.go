// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opencost

import "time"

// OpenCost stores a Kubernetes label key with every character other than a letter, digit or
// underscore replaced by an underscore: openriti.dev/component-uid is openriti_dev_component_uid.
const (
	labelPrefix       = "openriti_dev_"
	legacyLabelPrefix = "openchoreo_dev_"
)

// Label is a workload label, stored under its openriti.dev/ key on OpenRiti and its
// openchoreo.dev/ key on OpenChoreo. Pods of an install migrating to OpenRiti carry either or both.
type Label struct {
	Key       string
	LegacyKey string
}

func newLabel(name string) Label {
	return Label{Key: labelPrefix + name, LegacyKey: legacyLabelPrefix + name}
}

var (
	LabelNamespace      = newLabel("namespace")
	LabelProject        = newLabel("project")
	LabelProjectUID     = newLabel("project_uid")
	LabelComponent      = newLabel("component")
	LabelComponentUID   = newLabel("component_uid")
	LabelEnvironment    = newLabel("environment")
	LabelEnvironmentUID = newLabel("environment_uid")
	LabelReleaseLineUID = newLabel("release_line_uid")
	// LabelReleaseLineComponentUID is the component UID on a release line's pods, which don't
	// carry LabelComponentUID.
	LabelReleaseLineComponentUID = newLabel("release_line_component_uid")
)

type AllocationResponse struct {
	Code int                     `json:"code"`
	Data []map[string]Allocation `json:"data"`
}

type Allocation struct {
	Name            string               `json:"name"`
	Properties      AllocationProperties `json:"properties"`
	Window          Window               `json:"window"`
	Start           time.Time            `json:"start"`
	End             time.Time            `json:"end"`
	CPUCost         float64              `json:"cpuCost"`
	RAMCost         float64              `json:"ramCost"`
	CPUEfficiency   float64              `json:"cpuEfficiency"`
	RAMEfficiency   float64              `json:"ramEfficiency"`
	TotalEfficiency float64              `json:"totalEfficiency"`
	CPUCoreHours    float64              `json:"cpuCoreHours"`
	RAMByteHours    float64              `json:"ramByteHours"`
}

type AllocationProperties struct {
	Namespace string            `json:"namespace"`
	Labels    map[string]string `json:"labels"`
}

type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Label reads a label's value, preferring its openriti.dev/ key.
func (a Allocation) Label(l Label) string {
	if v := a.Properties.Labels[l.Key]; v != "" {
		return v
	}
	return a.Properties.Labels[l.LegacyKey]
}
