// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const SecretSyncAnnotation = "dyneemes.enclaive.io/secret-sync"

const secretSyncRefreshInterval = "10s"

type Secrets struct {
	WorkloadID       string
	TeamID           int
	Namespace        string
	Name             string
	Labels           map[string]string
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
	prefix := "buckypaper/data/workloads/" + s.WorkloadID + "/" + appSecretsDir
	secrets := make([]declaredSecret, 0, len(s.Secrets))
	for _, secret := range s.Secrets {
		data := make(map[string]declaredValue, len(secret.Data))
		for key, v := range secret.Data {
			switch {
			case v.Literal != nil && v.VHSMPath != "":
				return "", fmt.Errorf("secret %s key %s: set either a literal or a vHSM path", secret.Name, key)
			case v.Literal != nil:
				data[key] = declaredValue{Value: v.Literal}
			default:
				rel, ok := appSecretPath(v.VHSMPath)
				if !ok {
					return "", fmt.Errorf("secret %s key %s: vHSM path %q must name a secret inside %s", secret.Name, key, v.VHSMPath, appSecretsDir)
				}
				data[key] = declaredValue{ValueFrom: &valueFrom{Path: path.Join(prefix, rel), Key: "value"}}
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

type Object struct {
	API    model.APIResource
	Object any
}

// The provider deletes, by Secrets.Name, every object any backend may have
// created, so services outlive a backend switch. A running syncer writes its
// Secrets again, so it goes first; delete the Secrets themselves last.
func SecretAPIsInDeletionOrder() []model.APIResource {
	return []model.APIResource{model.DeploymentAPI, model.RoleBindingAPI, model.RoleAPI, model.ServiceAccountAPI}
}

// SecretObjects returns the objects that keep s in sync with the vHSM, in creation order.
func (c Config) SecretObjects(secrets Secrets) ([]Object, error) {
	return secrets.syncer(c.VHSMURL, c.SecretSyncImage)
}

func (s Secrets) syncer(vhsmURL, image string) ([]Object, error) {
	if s.WorkloadID == "" || vhsmURL == "" || s.Namespace == "" || s.Name == "" || image == "" {
		return nil, errors.New("secret sync needs a workload ID, vHSM URL, namespace, name and image")
	}
	decl, err := s.declaration(vhsmURL)
	if err != nil {
		return nil, err
	}

	meta := func() metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: s.Name, Namespace: s.Namespace, Labels: maps.Clone(s.Labels)}
	}
	secretNames := make([]string, len(s.Secrets))
	for i, secret := range s.Secrets {
		secretNames[i] = secret.Name
	}
	selector := map[string]string{"app": s.Name}
	podLabels := map[string]string{}
	maps.Copy(podLabels, s.Labels)
	maps.Copy(podLabels, selector)
	annotations := NitrideAnnotations(s.WorkloadID, vhsmURL)
	annotations[SecretSyncAnnotation] = decl
	var pullSecrets []corev1.LocalObjectReference
	for _, name := range s.ImagePullSecrets {
		pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: name})
	}
	coreGroup := []string{""}

	return []Object{
		{model.ServiceAccountAPI, &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: meta(),
		}},
		{model.RoleAPI, &rbacv1.Role{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"},
			ObjectMeta: meta(),
			Rules: []rbacv1.PolicyRule{
				{APIGroups: coreGroup, Resources: []string{"secrets"}, Verbs: []string{"create"}},
				{APIGroups: coreGroup, Resources: []string{"secrets"}, ResourceNames: secretNames, Verbs: []string{"get", "update", "patch"}},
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
				Replicas: ptr.To[int32](1),
				Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
				Selector: &metav1.LabelSelector{MatchLabels: selector},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: annotations},
					Spec: corev1.PodSpec{
						Tolerations:        Tolerations(),
						ServiceAccountName: s.Name,
						EnableServiceLinks: ptr.To(false),
						ImagePullSecrets:   pullSecrets,
						Containers: []corev1.Container{{
							Name:            "secret-sync",
							Image:           image,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Env: []corev1.EnvVar{{Name: "SECRET_SYNC_DECLARATION", ValueFrom: &corev1.EnvVarSource{
								FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.annotations['" + SecretSyncAnnotation + "']"},
							}}},
							Ports:          []corev1.ContainerPort{{Name: "health", ContainerPort: 8080}},
							LivenessProbe:  httpProbe("/healthz"),
							ReadinessProbe: httpProbe("/readyz"),
							SecurityContext: &corev1.SecurityContext{
								RunAsNonRoot:             ptr.To(true),
								RunAsUser:                ptr.To[int64](65532),
								RunAsGroup:               ptr.To[int64](65532),
								AllowPrivilegeEscalation: ptr.To(false),
								ReadOnlyRootFilesystem:   ptr.To(true),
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
