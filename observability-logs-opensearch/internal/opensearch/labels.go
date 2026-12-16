// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package opensearch

import (
	"cmp"
	"strings"
)

// ReplaceDots replaces dots with underscores in a string.
// This is used to match Fluent-Bit's Replace_Dots behavior in the OpenSearch output plugin.
func ReplaceDots(s string) string {
	return strings.ReplaceAll(s, ".", "_")
}

// Prefixes of the platform's label keys. OpenRiti writes LabelPrefix and OpenChoreo wrote
// LegacyLabelPrefix. An installation migrated from OpenChoreo writes both for a while, and a record
// keeps the keys it was stored with, so every platform label is matched under either prefix.
const (
	LabelPrefix       = "openriti.dev/"
	LegacyLabelPrefix = "openchoreo.dev/"
)

// Names of the platform's labels, without their prefix.
const (
	ComponentID   = "component-uid"
	EnvironmentID = "environment-uid"
	ProjectID     = "project-uid"
	ReleaseLineID = "release-line-uid"
	// ReleaseLineComponentID is the component UID on a release line's pods, which don't carry ComponentID.
	ReleaseLineComponentID = "release-line-component-uid"
	ResourceID             = "resource-uid"
	ResourceName           = "resource"
	ReleaseLineName        = "release-line"
	ComponentName          = "component"
	EnvironmentName        = "environment"
	ProjectName            = "project"
	NamespaceName          = "namespace"
)

// Kubernetes label keys without a platform prefix.
const (
	Version   = "version"
	VersionID = "version_id"
	BuildID   = "build-name"
	BuildUUID = "uuid"
	Target    = "target"
)

// Target value constants for different log types.
const (
	TargetBuild   = "build"
	TargetRuntime = "runtime"
)

// Query parameter constants for log types.
const (
	QueryParamLogTypeBuild   = "BUILD"
	QueryParamLogTypeRuntime = "RUNTIME"
)

// OpenSearch field paths for querying Kubernetes labels in log documents.
const (
	KubernetesPrefix        = "kubernetes"
	KubernetesLabelsPrefix  = KubernetesPrefix + ".labels"
	KubernetesPodName       = KubernetesPrefix + ".pod_name"
	KubernetesContainerName = KubernetesPrefix + ".container_name"
	KubernetesNamespaceName = KubernetesPrefix + ".namespace_name"
)

// LabelField holds the field paths of one platform label: under LabelPrefix, then under
// LegacyLabelPrefix.
type LabelField [2]string

// newLabelField returns the field paths of the named platform label, given the path a full label
// key is stored at.
func newLabelField(name string, path func(key string) string) LabelField {
	return LabelField{path(LabelPrefix + name), path(LegacyLabelPrefix + name)}
}

// termClauses returns a term clause per field path.
func (f LabelField) termClauses(value string) []map[string]interface{} {
	return []map[string]interface{}{
		{"term": map[string]interface{}{f[0]: value}},
		{"term": map[string]interface{}{f[1]: value}},
	}
}

// Term matches records carrying the label with the value under either prefix. A record carrying
// both keys is one match.
func (f LabelField) Term(value string) map[string]interface{} {
	return anyOf(f.termClauses(value)...)
}

// existsClauses returns an exists clause per field path. As a must_not, they keep out records
// carrying the label under either prefix.
func (f LabelField) existsClauses() []map[string]interface{} {
	return []map[string]interface{}{
		{"exists": map[string]interface{}{"field": f[0]}},
		{"exists": map[string]interface{}{"field": f[1]}},
	}
}

// anyOf matches records matching at least one of the clauses.
func anyOf(clauses ...map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"bool": map[string]interface{}{
			"should":               clauses,
			"minimum_should_match": 1,
		},
	}
}

// logLabelPath returns the field Fluent Bit stores a label key at, with its dots replaced.
func logLabelPath(key string) string {
	return KubernetesLabelsPrefix + "." + ReplaceDots(key)
}

// logLabel reads the named platform label from a log record's labels, preferring LabelPrefix.
func logLabel(labels map[string]interface{}, name string) string {
	return cmp.Or(getStringValue(labels, ReplaceDots(LabelPrefix+name)),
		getStringValue(labels, ReplaceDots(LegacyLabelPrefix+name)))
}

// OpenSearch field paths of the platform labels in log documents.
var (
	OSComponentID   = newLabelField(ComponentID, logLabelPath)
	OSEnvironmentID = newLabelField(EnvironmentID, logLabelPath)
	OSProjectID     = newLabelField(ProjectID, logLabelPath)
	OSReleaseLineID = newLabelField(ReleaseLineID, logLabelPath)
	// OSReleaseLineComponentID is the component UID label path on a release line's pods.
	OSReleaseLineComponentID = newLabelField(ReleaseLineComponentID, logLabelPath)
	OSResourceID             = newLabelField(ResourceID, logLabelPath)
	OSNamespaceName          = newLabelField(NamespaceName, logLabelPath)
)

// OpenSearch field paths of unprefixed labels in log documents.
var (
	OSVersion   = logLabelPath(Version)
	OSVersionID = logLabelPath(VersionID)
	OSBuildID   = logLabelPath(BuildID)
	OSBuildUUID = logLabelPath(BuildUUID)
	OSTarget    = logLabelPath(Target)
)
