// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import "cmp"

// OpenSearch field paths for querying Kubernetes events.
//
// Unlike container logs (which are collected by Fluent-Bit and have their label
// dots replaced with underscores), Kubernetes events are written by the OpenTelemetry
// collector's opensearchexporter, which preserves dots in label keys. Therefore these
// constants must NOT use ReplaceDots and reference the dotted field paths directly.
const (
	// EvTimestamp is the event timestamp field.
	EvTimestamp = "@timestamp"
	// EvMessage is the event message field (stored as the OTEL log record body).
	EvMessage = "body"
	// EvSeverityText is the event type (e.g. Normal, Warning), stored as the OTEL severity text.
	EvSeverityText = "severity.text"
	// EvReason is the short, machine-readable reason for the event.
	EvReason = "attributes.k8s.event.reason"
	// EvObjectNamespace is the Kubernetes namespace the event was emitted in.
	EvObjectNamespace = "attributes.k8s.namespace.name"

	// EvObjectKind is the kind of the Kubernetes object the event involves.
	EvObjectKind = "resource.k8s.object.kind"
	// EvObjectName is the name of the Kubernetes object the event involves.
	EvObjectName = "resource.k8s.object.name"

	// evResourcePrefix is the prefix of the event's resource attributes.
	evResourcePrefix = "resource."
	// evLabelKey is the prefix of the involved object's labels, which the k8seventenrich
	// processor copies onto the event's resource attributes.
	evLabelKey = "k8s.object.label."
)

// eventLabelPath returns the field a label key of the event's involved object is stored at.
func eventLabelPath(key string) string {
	return evResourcePrefix + evLabelKey + key
}

// eventLabel reads the named platform label of the involved object from an event's resource
// attributes, preferring LabelPrefix.
func eventLabel(resource map[string]interface{}, name string) string {
	return cmp.Or(getStringValue(resource, evLabelKey+LabelPrefix+name),
		getStringValue(resource, evLabelKey+LegacyLabelPrefix+name))
}

// OpenSearch field paths of the platform labels of an event's involved object.
var (
	EvComponentName = newLabelField(ComponentName, eventLabelPath)
	EvComponentID   = newLabelField(ComponentID, eventLabelPath)
	EvProjectName   = newLabelField(ProjectName, eventLabelPath)
	EvProjectID     = newLabelField(ProjectID, eventLabelPath)
	// EvResourceName is the Resource name label field path.
	EvResourceName = newLabelField(ResourceName, eventLabelPath)
	// EvResourceID is the Resource UID label field path.
	EvResourceID      = newLabelField(ResourceID, eventLabelPath)
	EvEnvironmentName = newLabelField(EnvironmentName, eventLabelPath)
	EvEnvironmentID   = newLabelField(EnvironmentID, eventLabelPath)
	EvReleaseLineID   = newLabelField(ReleaseLineID, eventLabelPath)
	// EvReleaseLineComponentID is the component UID label field path on a release line's pods.
	EvReleaseLineComponentID = newLabelField(ReleaseLineComponentID, eventLabelPath)
	EvNamespaceName          = newLabelField(NamespaceName, eventLabelPath)
)
