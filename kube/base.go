// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

// Base provides common functionality for managed service providers.
// Concrete providers should embed this struct and implement provider-specific logic.
type Base struct {
	K8sClient KubernetesClient
	Logger    *slog.Logger

	// Jobs dispatches and inspects detached one-shot Jobs (e.g. backup/restore
	// work that must run outside the provider pod). Build specs with ServiceJob;
	// see BackupStatusFromJob for the backup status contract.
	Jobs JobRunner
}

// NewBase creates a new Base provider.
func NewBase(k8sClient KubernetesClient, logger *slog.Logger) *Base {
	return &Base{
		K8sClient: k8sClient,
		Logger:    logger,
		Jobs:      NewJobRunner(k8sClient),
	}
}

// FindServiceNamespace discovers the namespace for a service ID by cluster-wide label lookup.
func (p *Base) FindServiceNamespace(ctx context.Context, api model.APIResource, providerType string, id model.ServiceID) (string, error) {
	labelSelector := fmt.Sprintf("%s=%s,%s=%s", model.ProviderLabel, providerType, model.ServiceIDLabel, string(id))
	list, err := p.K8sClient.List(ctx, model.ListOptions{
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

// CreateSecret creates a Kubernetes secret for the managed service.
func (p *Base) CreateSecret(ctx context.Context, namespace, name string, data map[string][]byte, labels map[string]string) error {
	secret := p.buildSecret(namespace, name, data, labels)
	_, err := p.K8sClient.CreateSecret(ctx, namespace, secret)
	if err != nil {
		return fmt.Errorf("failed to create secret %s: %w", name, err)
	}
	return nil
}

// DeleteSecret deletes a Kubernetes secret.
func (p *Base) DeleteSecret(ctx context.Context, namespace, name string) error {
	err := p.K8sClient.DeleteSecret(ctx, namespace, name)
	if err != nil && !errors.Is(err, client.ErrResourceNotFound) {
		return fmt.Errorf("failed to delete secret %s: %w", name, err)
	}
	return nil
}

// GetResourceRef creates a ResourceRef for the given API resource, name, and namespace.
func (p *Base) GetResourceRef(api model.APIResource, name, namespace string) model.ResourceRef {
	return model.ResourceRef{
		APIResource: api,
		Name:        name,
		Namespace:   namespace,
	}
}

// ListByLabel lists resources by label selector across all namespaces.
func (p *Base) ListByLabel(ctx context.Context, api model.APIResource, labelSelector string) ([]string, error) {
	list, err := p.K8sClient.List(ctx, model.ListOptions{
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
func (p *Base) PatchUnchanged(ctx context.Context, ref model.ResourceRef, obj metav1.Object, patches []model.K8sPatch) error {
	guarded := append([]model.K8sPatch{
		{Op: "test", Path: "/metadata/uid", Value: obj.GetUID()},
		{Op: "test", Path: "/metadata/generation", Value: obj.GetGeneration()},
	}, patches...)
	err := p.K8sClient.Patch(ctx, ref, guarded)
	// A failed test op comes back as either, depending on the API server.
	if errors.Is(err, client.ErrResourceInvalid) || errors.Is(err, client.ErrResourceConflict) {
		return fmt.Errorf("%w: the service changed while the request was handled, check its status and retry", provider.ErrConflict)
	}
	return err
}

// StoredReplicas reads the replica count stored in the given annotation on the
// referenced resource, used to restore the desired count on unpause. It falls back
// to DefaultPausedReplicas when the annotation is absent or unparseable.
func (p *Base) StoredReplicas(ctx context.Context, ref model.ResourceRef, annotationKey string) (int, error) {
	obj, err := p.K8sClient.Get(ctx, ref)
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

func (p *Base) buildSecret(namespace, name string, data map[string][]byte, labels map[string]string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    labels,
		},
		Data: data,
	}
}
