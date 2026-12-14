// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const secretSyncAnnotation = "dyneemes.enclaive.io/secret-sync"

const secretSyncRefreshInterval = "10s"

type Secrets struct {
	WorkloadID string
	TeamID     int
	Namespace  string
	// Name names the secret syncer's objects. Pass the same to DeleteSecrets.
	Name   string
	Labels map[string]string
	// ImagePullSecrets are only for the secret syncer's pod.
	ImagePullSecrets []string
	Secrets          []Secret
}

type Secret struct {
	Name   string
	Labels map[string]string
	Data   map[string]SecretValue
}

type SecretValue struct {
	Literal  *string
	VHSMPath string
}

// Returns the literal, or else the path below the team's vHSM namespace.
func (v SecretValue) source(workloadID string) (*string, string, error) {
	switch {
	case v.Literal != nil && v.VHSMPath != "":
		return nil, "", errors.New("set either a literal or a vHSM path")
	case v.Literal != nil:
		return v.Literal, "", nil
	}
	rel, ok := appSecretPath(v.VHSMPath)
	if !ok {
		return nil, "", fmt.Errorf("vHSM path %q must name a secret inside %s", v.VHSMPath, appSecretsDir)
	}
	return nil, vhsmAppSecretPath(workloadID, rel), nil
}

func Literal(v string) SecretValue { return SecretValue{Literal: &v} }

func FromVHSM(appSecretPath string) SecretValue { return SecretValue{VHSMPath: appSecretPath} }

type declaration struct {
	APIVersion      string           `json:"apiVersion"`
	VHSM            declarationVHSM  `json:"vHSM"`
	RefreshInterval string           `json:"refreshInterval"`
	TargetNamespace string           `json:"targetNamespace"`
	Secrets         []declaredSecret `json:"secrets"`
}

type declarationVHSM struct {
	Address   string `json:"address"`
	AuthMount string `json:"authMount"`
	Namespace string `json:"namespace"`
}

type declaredSecret struct {
	Name   string                   `json:"name"`
	Labels map[string]string        `json:"labels,omitempty"`
	Data   map[string]declaredValue `json:"data"`
}

type declaredValue struct {
	Value     *string    `json:"value,omitempty"`
	ValueFrom *valueFrom `json:"valueFrom,omitempty"`
}

type valueFrom struct {
	Path string `json:"path"`
	Key  string `json:"key"`
}

func (s Secrets) declaration(vhsmURL string) (string, error) {
	secrets := make([]declaredSecret, 0, len(s.Secrets))
	for _, secret := range s.Secrets {
		data := make(map[string]declaredValue, len(secret.Data))
		for key, v := range secret.Data {
			literal, vhsmPath, err := v.source(s.WorkloadID)
			switch {
			case err != nil:
				return "", fmt.Errorf("secret %s key %s: %w", secret.Name, key, err)
			case literal != nil:
				data[key] = declaredValue{Value: literal}
			default:
				data[key] = declaredValue{ValueFrom: &valueFrom{Path: vhsmPath, Key: "value"}}
			}
		}
		secrets = append(secrets, declaredSecret{Name: secret.Name, Labels: secret.Labels, Data: data})
	}
	b, err := json.Marshal(declaration{
		APIVersion:      "dyneemes.enclaive.io/v1alpha1",
		VHSM:            declarationVHSM{Address: vhsmURL, AuthMount: "userpass", Namespace: provider.NamespaceForTeam(s.TeamID)},
		RefreshInterval: secretSyncRefreshInterval,
		TargetNamespace: s.Namespace,
		Secrets:         secrets,
	})
	return string(b), err
}

// ApplySecrets starts syncing s from the vHSM. It creates only what is missing,
// so it is safe to call again.
func (c Config) ApplySecrets(ctx context.Context, k client.KubernetesClient, s Secrets) error {
	objs, err := c.secretObjects(s)
	if err != nil {
		return fmt.Errorf("%w: %w", provider.ErrInvalidArgument, err)
	}
	for _, o := range objs {
		u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o.obj)
		if err != nil {
			return err
		}
		name, _, _ := unstructured.NestedString(u, "metadata", "name")
		_, err = k.Create(ctx, o.api, s.Namespace, &unstructured.Unstructured{Object: u})
		if err != nil && !errors.Is(err, client.ErrResourceConflict) {
			return fmt.Errorf("creating secret sync %s %s: %w", o.api.Plural, name, err)
		}
	}
	return nil
}

// Deletes every object any sync backend may have created, so services outlive
// a backend switch. A running syncer writes its Secrets again, so it goes first.
var secretSyncAPIs = []model.APIResource{model.DeploymentAPI, model.RoleBindingAPI, model.RoleAPI, model.ServiceAccountAPI}

// DeleteSecrets is for deleting the service: it stops the sync that
// ApplySecrets started for Secrets.Name and deletes the synced Secrets.
// Objects that are already gone are skipped.
func DeleteSecrets(ctx context.Context, k client.KubernetesClient, namespace, name string, secretNames ...string) error {
	var errs []error
	del := func(api model.APIResource, name string) {
		err := k.Delete(ctx, model.ResourceRef{APIResource: api, Name: name, Namespace: namespace})
		if err != nil && !errors.Is(err, client.ErrResourceNotFound) {
			errs = append(errs, fmt.Errorf("deleting secret sync %s %s: %w", api.Plural, name, err))
		}
	}
	for _, api := range secretSyncAPIs {
		del(api, name)
	}
	// ESO writes a deleted Secret again while its ExternalSecret exists.
	for _, secret := range secretNames {
		del(model.ExternalSecretAPI, secret)
	}
	for _, secret := range secretNames {
		err := k.DeleteSecret(ctx, namespace, secret)
		if err != nil && !errors.Is(err, client.ErrResourceNotFound) {
			errs = append(errs, fmt.Errorf("deleting secret %s: %w", secret, err))
		}
	}
	return errors.Join(errs...)
}

func (s Secrets) secretNames() []string {
	names := make([]string, len(s.Secrets))
	for i, secret := range s.Secrets {
		names[i] = secret.Name
	}
	return names
}

type object struct {
	api model.APIResource
	obj any
}

// In creation order.
func (c Config) secretObjects(s Secrets) ([]object, error) {
	if s.WorkloadID == "" || c.VHSMURL == "" || s.Namespace == "" || s.Name == "" {
		return nil, errors.New("secret sync needs a workload ID, vHSM URL, namespace and name")
	}
	// An empty ResourceNames would let the syncer read every Secret in the namespace.
	if len(s.Secrets) == 0 {
		return nil, errors.New("secret sync needs at least one Secret")
	}
	if c.UseESO {
		return c.externalSecrets(s)
	}
	if c.SecretSyncImage == "" {
		return nil, errors.New("secret sync image not defined. Please contact the cluster administrator")
	}
	decl, err := s.declaration(c.VHSMURL)
	if err != nil {
		return nil, err
	}

	meta := func() metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: s.Name, Namespace: s.Namespace, Labels: s.Labels}
	}
	selector := map[string]string{"app": s.Name}
	podLabels := labels.Merge(s.Labels, selector)
	annotations := NitrideAnnotations(s.WorkloadID, c.VHSMURL)
	annotations[secretSyncAnnotation] = decl
	var pullSecrets []corev1.LocalObjectReference
	for _, name := range s.ImagePullSecrets {
		pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: name})
	}
	coreGroup := []string{""}

	return []object{
		{model.ServiceAccountAPI, &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: meta(),
		}},
		{model.RoleAPI, &rbacv1.Role{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"},
			ObjectMeta: meta(),
			Rules: []rbacv1.PolicyRule{
				{APIGroups: coreGroup, Resources: []string{"secrets"}, Verbs: []string{"create"}},
				{APIGroups: coreGroup, Resources: []string{"secrets"}, ResourceNames: s.secretNames(), Verbs: []string{"get", "update", "patch"}},
			},
		}},
		{model.RoleBindingAPI, &rbacv1.RoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "RoleBinding"},
			ObjectMeta: meta(),
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: s.Name, Namespace: s.Namespace}},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: s.Name},
		}},
		{model.DeploymentAPI, &appsv1.Deployment{
			TypeMeta:   metav1.TypeMeta{APIVersion: appsv1.SchemeGroupVersion.String(), Kind: "Deployment"},
			ObjectMeta: meta(),
			Spec: appsv1.DeploymentSpec{
				Replicas: new(int32(1)),
				Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
				Selector: &metav1.LabelSelector{MatchLabels: selector},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: annotations},
					Spec: corev1.PodSpec{
						Tolerations:        Tolerations(),
						ServiceAccountName: s.Name,
						EnableServiceLinks: new(false),
						ImagePullSecrets:   pullSecrets,
						Containers: []corev1.Container{{
							Name:            "secret-sync",
							Image:           c.SecretSyncImage,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Env: []corev1.EnvVar{{Name: "SECRET_SYNC_DECLARATION", ValueFrom: &corev1.EnvVarSource{
								FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.annotations['" + secretSyncAnnotation + "']"},
							}}},
							Ports:          []corev1.ContainerPort{{Name: "health", ContainerPort: 8080}},
							LivenessProbe:  httpProbe("/healthz"),
							ReadinessProbe: httpProbe("/readyz"),
							SecurityContext: &corev1.SecurityContext{
								RunAsNonRoot:             new(true),
								RunAsUser:                new(int64(65532)),
								RunAsGroup:               new(int64(65532)),
								AllowPrivilegeEscalation: new(false),
								ReadOnlyRootFilesystem:   new(true),
								Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							},
						}},
					},
				},
			},
		}},
	}, nil
}

func httpProbe(endpoint string) *corev1.Probe {
	return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: endpoint, Port: intstr.FromString("health")}}}
}
