// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

// FindServiceNamespace discovers the namespace for a service ID by cluster-wide label lookup.
func FindServiceNamespace(ctx context.Context, k KubernetesClient, api model.APIResource, providerType string, id model.ServiceID) (string, error) {
	labelSelector := fmt.Sprintf("%s=%s,%s=%s", model.ProviderLabel, providerType, model.ServiceIDLabel, string(id))
	list, err := k.List(ctx, model.ListOptions{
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
func ListByLabel(ctx context.Context, k KubernetesClient, api model.APIResource, labelSelector string) ([]string, error) {
	list, err := k.List(ctx, model.ListOptions{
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
			if id, ok := labels[model.ServiceIDLabel]; ok {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// PatchUnchanged applies patches only if obj's UID and generation are unchanged.
// Without a status subresource, status writes bump the generation too.
func PatchUnchanged(ctx context.Context, k KubernetesClient, ref model.ResourceRef, obj metav1.Object, patches []model.K8sPatch) error {
	guarded := append([]model.K8sPatch{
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
func StoredReplicas(ctx context.Context, k KubernetesClient, ref model.ResourceRef, annotationKey string) (int, error) {
	obj, err := k.Get(ctx, ref)
	if err != nil {
		return 0, err
	}
	return provider.ReplicasFromAnnotation(obj.GetAnnotations(), annotationKey), nil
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
