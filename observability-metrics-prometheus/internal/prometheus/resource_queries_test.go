// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package prometheus

import (
	"fmt"
	"testing"
)

func TestBuildResourcePodLabels(t *testing.T) {
	got := BuildResourcePodLabels("default", "resource-uid", "project-uid", "environment-uid")
	matchers := func(prefix string) string {
		return fmt.Sprintf(`label_%[1]s_dev_namespace="default",label_%[1]s_dev_project_uid="project-uid",`+
			`label_%[1]s_dev_resource_uid="resource-uid",label_%[1]s_dev_environment_uid="environment-uid"`, prefix)
	}
	want := withJoinLabels(onePerPodPrefix+podSelector(matchers("openriti"))+" or "+podSelector(matchers("openchoreo"))+")",
		"resource_uid", "project_uid", "environment_uid")
	if got != want {
		t.Errorf("BuildResourcePodLabels() =\n%s\nwant\n%s", got, want)
	}
}

func TestResourceScopeLabelNames(t *testing.T) {
	got := BuildGroupLeftClause(ResourceScopeLabelNames())
	want := "group_left (label_openchoreo_dev_resource_uid, label_openchoreo_dev_project_uid, label_openchoreo_dev_environment_uid)"
	if got != want {
		t.Errorf("group_left clause = %q, want %q", got, want)
	}
}
