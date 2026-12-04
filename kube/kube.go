// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

// Codesphere label keys for managed service resources.
const (
	// LabelPrefix is the domain prefix for all managed service labels and annotations.
	LabelPrefix = "managed-services.codesphere.com"

	// ServiceIDLabel is the label key for the managed service ID.
	ServiceIDLabel = LabelPrefix + "/id"

	// NameLabel is the label key for the managed service name.
	NameLabel = LabelPrefix + "/name"

	// BackupIDLabel is the label key for a backup ID. Applied to backup Jobs
	// (alongside ServiceIDLabel) so a service's backups are discoverable.
	BackupIDLabel = LabelPrefix + "/backup-id"

	// ProviderLabel is the label key for the managed service provider type.
	ProviderLabel = LabelPrefix + "/provider"

	// TeamIDLabel is the label key for the Codesphere team ID.
	TeamIDLabel = LabelPrefix + "/team-id"
)

var invalidLabelValueChars = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// labelValueMaxLength is Kubernetes' limit on label values.
const labelValueMaxLength = 63

// SanitizeLabelValue turns name into a valid Kubernetes label value.
func SanitizeLabelValue(name string) string {
	v := invalidLabelValueChars.ReplaceAllString(name, "-")
	if len(v) > labelValueMaxLength {
		v = v[:labelValueMaxLength]
	}
	// After the replacement, "-", "_" and "." are the only non-alphanumerics left.
	return strings.Trim(v, "-_.")
}

// NamespaceForTeam returns the namespace for a given team ID.
func NamespaceForTeam(teamID int) string {
	return fmt.Sprintf("rg-%d", teamID)
}

// FindServiceNamespace discovers the namespace for a service ID by cluster-wide label lookup.
func FindServiceNamespace(ctx context.Context, k KubernetesClient, api APIResource, providerType string, id model.ServiceID) (string, error) {
	labelSelector := fmt.Sprintf("%s=%s,%s=%s", ProviderLabel, providerType, ServiceIDLabel, string(id))
	list, err := k.List(ctx, ListOptions{
		APIResource:   api,
		Namespace:     "", // Cluster-wide
		LabelSelector: labelSelector,
	})
	if err != nil {
		return "", fmt.Errorf("failed to find service %s: %w", id, err)
	}
	if len(list.Items) == 0 {
		return "", fmt.Errorf("%w: %s", provider.ErrServiceNotFound, id)
	}
	return list.Items[0].GetNamespace(), nil
}

// ListByLabel lists resources by label selector across all namespaces.
func ListByLabel(ctx context.Context, k KubernetesClient, api APIResource, labelSelector string) ([]string, error) {
	list, err := k.List(ctx, ListOptions{
		APIResource:   api,
		Namespace:     "", // Cluster-wide
		LabelSelector: labelSelector,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}

	ids := []string{}
	for _, item := range list.Items {
		if labels := item.GetLabels(); labels != nil {
			if id, ok := labels[ServiceIDLabel]; ok {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// PatchUnchanged applies patches only if obj's UID and generation are unchanged.
// Without a status subresource, status writes bump the generation too.
func PatchUnchanged(ctx context.Context, k KubernetesClient, ref ResourceRef, obj metav1.Object, patches []PatchOp) error {
	guarded := append([]PatchOp{
		{Op: "test", Path: "/metadata/uid", Value: obj.GetUID()},
		{Op: "test", Path: "/metadata/generation", Value: obj.GetGeneration()},
	}, patches...)
	err := k.Patch(ctx, ref, guarded)
	// A failed test op comes back as either, depending on the API server.
	if errors.Is(err, client.ErrResourceInvalid) || errors.Is(err, client.ErrResourceConflict) {
		return fmt.Errorf("%w: the service changed while the request was handled, check its status and retry", provider.ErrConflict)
	}
	return err
}

// StoredReplicas reads the replica count stored in the given annotation on the
// referenced resource, used to restore the desired count on unpause. It falls back
// to DefaultPausedReplicas when the annotation is absent or unparseable.
func StoredReplicas(ctx context.Context, k KubernetesClient, ref ResourceRef, annotationKey string) (int, error) {
	obj, err := k.Get(ctx, ref)
	if err != nil {
		return 0, err
	}
	return ReplicasFromAnnotation(obj.GetAnnotations(), annotationKey), nil
}

// ParseSizeMiB parses a Kubernetes quantity string (e.g. "5Gi", "1024Mi") into
// whole MiB. It returns 0 when the string is empty or cannot be parsed.
func ParseSizeMiB(s string) int {
	if s == "" {
		return 0
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return 0
	}
	return int(q.Value() / (1024 * 1024))
}

// DefaultPausedReplicas is the replica count providers restore to on unpause when
// the stored replica count is missing or unparseable.
const DefaultPausedReplicas = 1

// ReplicasFromAnnotation parses the replica count stored in annotations under key,
// returning DefaultPausedReplicas when the annotation is missing or not an integer.
func ReplicasFromAnnotation(annotations map[string]string, key string) int {
	replicasStr, ok := annotations[key]
	if !ok {
		return DefaultPausedReplicas
	}
	replicas, err := strconv.Atoi(replicasStr)
	if err != nil {
		return DefaultPausedReplicas
	}
	return replicas
}

// PatchOp is a JSON patch operation.
type PatchOp struct {
	// Op is the operation (add, remove, replace, move, copy, test).
	Op string `json:"op"`

	// Path is the JSON pointer to the target location.
	Path string `json:"path"`

	// Value is the value for add, replace and test operations. It is always
	// sent, so zero values such as 0 replicas survive encoding.
	Value interface{} `json:"value"`
}

// EscapeJSONPointer escapes a string for use as a single JSON Pointer reference
// token (RFC 6901): "~" becomes "~0" and "/" becomes "~1". The "~" replacement
// must happen first.
func EscapeJSONPointer(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	s = strings.ReplaceAll(s, "/", "~1")
	return s
}
