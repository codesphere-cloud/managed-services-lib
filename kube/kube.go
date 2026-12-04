// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

// NewClient builds a controller-runtime client for the cluster that
// controller-runtime's config.GetConfig finds. opts.FieldOwner is required:
// JobRunner writes with server-side apply.
func NewClient(opts ctrlclient.Options) (ctrlclient.Client, error) {
	if opts.FieldOwner == "" {
		return nil, errors.New("kube.NewClient: opts.FieldOwner is required")
	}
	config, err := restConfig()
	if err != nil {
		return nil, err
	}
	return ctrlclient.New(config, opts)
}

// NewClientset builds a client-go clientset for the same cluster, for what
// the controller-runtime client cannot do, such as JobRunner's pod logs.
func NewClientset() (*kubernetes.Clientset, error) {
	config, err := restConfig()
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(config)
}

// API server calls record OpenTelemetry metrics and traces.
func restConfig() (*rest.Config, error) {
	config, err := ctrlconfig.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("loading kubernetes config: %w", err)
	}
	config.Wrap(func(rt http.RoundTripper) http.RoundTripper { return otelhttp.NewTransport(rt) })
	return config, nil
}

// HTTPError maps Kubernetes API errors to generic HTTP responses. Pass it to
// api.RegisterRoutes. A missing or invalid object is the backend's own
// problem, not the caller's, so only conflicts keep a 4xx; other API errors
// answer 502. Map anything more specific in the provider.
func HTTPError(err error) (status int, message string, ok bool) {
	switch {
	case apierrors.IsAlreadyExists(err):
		return http.StatusConflict, "resource already exists", true
	case apierrors.IsConflict(err):
		return http.StatusConflict, "resource changed meanwhile, retry", true
	case errors.As(err, new(apierrors.APIStatus)):
		return http.StatusBadGateway, "upstream service error", true
	}
	return 0, "", false
}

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

// FindServiceNamespace discovers the namespace for a service ID by a
// cluster-wide label lookup on objects of kind gvk.
func FindServiceNamespace(ctx context.Context, r ctrlclient.Reader, gvk schema.GroupVersionKind, providerType string, id model.ServiceID) (string, error) {
	list, err := listMetadata(ctx, r, gvk, ctrlclient.MatchingLabels{
		ProviderLabel:  providerType,
		ServiceIDLabel: string(id),
	}, ctrlclient.Limit(1))
	if err != nil {
		return "", fmt.Errorf("failed to find service %s: %w", id, err)
	}
	if len(list.Items) == 0 {
		return "", fmt.Errorf("%w: %s", provider.ErrServiceNotFound, id)
	}
	return list.Items[0].GetNamespace(), nil
}

// ListByLabel returns the service IDs of the objects of kind gvk that match
// labelSelector, across all namespaces.
func ListByLabel(ctx context.Context, r ctrlclient.Reader, gvk schema.GroupVersionKind, labelSelector string) ([]string, error) {
	selector, err := labels.Parse(labelSelector)
	if err != nil {
		return nil, fmt.Errorf("%w: label selector: %w", provider.ErrInvalidArgument, err)
	}
	list, err := listMetadata(ctx, r, gvk, ctrlclient.MatchingLabelsSelector{Selector: selector})
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}

	ids := []string{}
	for _, item := range list.Items {
		if id, ok := item.GetLabels()[ServiceIDLabel]; ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// PatchUnchanged applies patches to obj only if its UID and generation are
// unchanged since obj was read, and stores the patched object in obj.
// Without a status subresource, status writes bump the generation too.
func PatchUnchanged(ctx context.Context, c ctrlclient.Client, obj ctrlclient.Object, patches []PatchOp) error {
	uid, generation := obj.GetUID(), obj.GetGeneration()
	data, err := json.Marshal(append([]PatchOp{
		{Op: "test", Path: "/metadata/uid", Value: uid},
		{Op: "test", Path: "/metadata/generation", Value: generation},
	}, patches...))
	if err != nil {
		return fmt.Errorf("encoding patch: %w", err)
	}
	err = c.Patch(ctx, obj, ctrlclient.RawPatch(types.JSONPatchType, data))
	if err == nil {
		return nil
	}
	// The API server answers a failed test op like any patch it cannot apply,
	// so look at the object to tell a concurrent change from a bad patch.
	if apierrors.IsConflict(err) || changedSince(ctx, c, obj, uid, generation) {
		return fmt.Errorf("%w: the service changed while the request was handled, check its status and retry", provider.ErrConflict)
	}
	return err
}

// changedSince reports whether obj is gone or its UID or generation moved on.
func changedSince(ctx context.Context, r ctrlclient.Client, obj ctrlclient.Object, uid types.UID, generation int64) bool {
	gvk, err := apiutil.GVKForObject(obj, r.Scheme())
	if err != nil {
		return false
	}
	current := &metav1.PartialObjectMetadata{}
	current.SetGroupVersionKind(gvk)
	err = r.Get(ctx, ctrlclient.ObjectKeyFromObject(obj), current)
	if apierrors.IsNotFound(err) {
		return true
	}
	return err == nil && (current.GetUID() != uid || current.GetGeneration() != generation)
}

// StoredReplicas reads the replica count stored in the given annotation on the
// object of kind gvk, used to restore the desired count on unpause. It falls back
// to DefaultPausedReplicas when the annotation is absent or unparseable.
func StoredReplicas(ctx context.Context, r ctrlclient.Reader, gvk schema.GroupVersionKind, key ctrlclient.ObjectKey, annotationKey string) (int, error) {
	obj := &metav1.PartialObjectMetadata{}
	obj.SetGroupVersionKind(gvk)
	if err := r.Get(ctx, key, obj); err != nil {
		return 0, err
	}
	return ReplicasFromAnnotation(obj.GetAnnotations(), annotationKey), nil
}

// listMetadata lists only the metadata, so custom resources need no Go types.
func listMetadata(ctx context.Context, r ctrlclient.Reader, gvk schema.GroupVersionKind, opts ...ctrlclient.ListOption) (*metav1.PartialObjectMetadataList, error) {
	list := &metav1.PartialObjectMetadataList{}
	list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	return list, r.List(ctx, list, opts...)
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
