// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/client/mocks"
	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const workloadID = "00000000-0000-4000-8000-000000000001"

var errBoom = errors.New("boom")

var _ = Describe("ApplySecrets", func() {
	var (
		ctx     context.Context
		kube    *mocks.MockKubernetesClient
		config  coco.Config
		secrets coco.Secrets
		created []model.APIResource
		objs    syncerObjects
	)

	BeforeEach(func() {
		ctx = context.Background()
		kube = mocks.NewMockKubernetesClient(GinkgoT())
		created = nil
		objs = syncerObjects{}
		config = coco.Config{VHSMURL: "https://vhsm.example.com", SecretSyncImage: "registry.example.com/secret-sync:1"}
		secrets = coco.Secrets{
			WorkloadID:       workloadID,
			TeamID:           42,
			Namespace:        "ms-ns",
			Name:             "secret-sync-svc-1",
			ImagePullSecrets: []string{"regcred"},
			Labels:           map[string]string{"managed-services.codesphere.com/id": "svc-1"},
			Secrets: []coco.Secret{
				{
					Name:   "svc-1-user",
					Labels: map[string]string{"managed-services.codesphere.com/id": "svc-1"},
					Data: map[string]coco.SecretValue{
						"username": coco.Literal("app"),
						"password": coco.FromVHSM("pg/user"),
					},
				},
				{
					Name: "svc-1-admin",
					Data: map[string]coco.SecretValue{
						"password": coco.FromVHSM("adminPassword"),
						"empty":    coco.Literal(""),
					},
				},
			},
		}
	})

	recordCreates := func(failOn *model.APIResource) {
		kube.EXPECT().Create(ctx, mock.Anything, "ms-ns", mock.Anything).RunAndReturn(
			func(_ context.Context, api model.APIResource, _ string, u *unstructured.Unstructured) (*unstructured.Unstructured, error) {
				if failOn != nil && api == *failOn {
					return nil, errBoom
				}
				created = append(created, api)
				objs.add(api, u)
				return u, nil
			})
	}

	apply := func() {
		recordCreates(nil)
		Expect(config.ApplySecrets(ctx, kube, secrets)).To(Succeed())
	}

	It("declares which vHSM secrets go into which Secrets", func() {
		apply()
		Expect(objs.Deployment.Spec.Template.Annotations[coco.SecretSyncAnnotation]).To(MatchJSON(`{
			"apiVersion": "dyneemes.enclaive.io/v1alpha1",
			"vHSM": {"address": "https://vhsm.example.com", "authMount": "userpass", "namespace": "rg-42"},
			"refreshInterval": "10s",
			"targetNamespace": "ms-ns",
			"secrets": [
				{
					"name": "svc-1-user",
					"labels": {"managed-services.codesphere.com/id": "svc-1"},
					"data": {
						"username": {"value": "app"},
						"password": {"valueFrom": {"path": "buckypaper/data/workloads/00000000-0000-4000-8000-000000000001/app-secrets/pg/user", "key": "value"}}
					}
				},
				{
					"name": "svc-1-admin",
					"data": {
						"empty": {"value": ""},
						"password": {"valueFrom": {"path": "buckypaper/data/workloads/00000000-0000-4000-8000-000000000001/app-secrets/adminPassword", "key": "value"}}
					}
				}
			]
		}`))
	})

	DescribeTable("rejects a value that is not exactly one source inside app-secrets",
		func(v coco.SecretValue) {
			secrets.Secrets[0].Data["password"] = v

			Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(provider.ErrInvalidArgument))
		},
		Entry("neither", coco.SecretValue{}),
		Entry("both", coco.SecretValue{Literal: new("x"), VHSMPath: "x"}),
		Entry("escaping app-secrets", coco.FromVHSM("../other")),
	)

	DescribeTable("rejects a syncer without its required fields",
		func(clear func(*coco.Config, *coco.Secrets)) {
			clear(&config, &secrets)

			Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(provider.ErrInvalidArgument))
		},
		Entry("workload ID", func(_ *coco.Config, s *coco.Secrets) { s.WorkloadID = "" }),
		Entry("vHSM URL", func(c *coco.Config, _ *coco.Secrets) { c.VHSMURL = "" }),
		Entry("namespace", func(_ *coco.Config, s *coco.Secrets) { s.Namespace = "" }),
		Entry("name", func(_ *coco.Config, s *coco.Secrets) { s.Name = "" }),
		Entry("image", func(c *coco.Config, _ *coco.Secrets) { c.SecretSyncImage = "" }),
		Entry("secrets", func(_ *coco.Config, s *coco.Secrets) { s.Secrets = nil }),
	)

	Describe("the syncer", func() {
		meta := metav1.ObjectMeta{
			Name:      "secret-sync-svc-1",
			Namespace: "ms-ns",
			Labels:    map[string]string{"managed-services.codesphere.com/id": "svc-1"},
		}

		BeforeEach(apply)

		It("gives the syncer its own service account", func() {
			Expect(objs.ServiceAccount).To(Equal(&corev1.ServiceAccount{
				TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
				ObjectMeta: meta,
			}))
		})

		It("lets it create Secrets and change only the ones it syncs", func() {
			Expect(objs.Role).To(Equal(&rbacv1.Role{
				TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role"},
				ObjectMeta: meta,
				Rules: []rbacv1.PolicyRule{
					{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create"}},
					{APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{"svc-1-user", "svc-1-admin"}, Verbs: []string{"get", "update", "patch"}},
				},
			}))
			Expect(objs.RoleBinding).To(Equal(&rbacv1.RoleBinding{
				TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
				ObjectMeta: meta,
				Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "secret-sync-svc-1", Namespace: "ms-ns"}},
				RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "secret-sync-svc-1"},
			}))
		})

		It("runs the syncer enclaved, outside the mesh, with the declaration on its pod", func() {
			decl := objs.Deployment.Spec.Template.Annotations[coco.SecretSyncAnnotation]
			probe := func(path string) *corev1.Probe {
				return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString("health")}}}
			}

			Expect(objs.Deployment).To(Equal(&appsv1.Deployment{
				TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
				ObjectMeta: meta,
				Spec: appsv1.DeploymentSpec{
					Replicas: new(int32(1)),
					Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "secret-sync-svc-1"}},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{"managed-services.codesphere.com/id": "svc-1", "app": "secret-sync-svc-1"},
							Annotations: map[string]string{
								"dyneemes.enclaive.io/runtime":     "dyneemes-qemu-sev-snp",
								"nitride.enclaive.io/vhsm":         "https://vhsm.example.com",
								"nitride.enclaive.io/mount":        "nitride",
								"nitride.enclaive.io/provider":     "sev-snp-raw",
								"nitride.enclaive.io/workload":     workloadID,
								"dyneemes.enclaive.io/secret-sync": decl,
							},
						},
						Spec: corev1.PodSpec{
							Tolerations:        coco.Tolerations(),
							ServiceAccountName: "secret-sync-svc-1",
							EnableServiceLinks: new(false),
							ImagePullSecrets:   []corev1.LocalObjectReference{{Name: "regcred"}},
							Containers: []corev1.Container{{
								Name:            "secret-sync",
								Image:           "registry.example.com/secret-sync:1",
								ImagePullPolicy: corev1.PullIfNotPresent,
								Env: []corev1.EnvVar{{Name: "SECRET_SYNC_DECLARATION", ValueFrom: &corev1.EnvVarSource{
									FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.annotations['dyneemes.enclaive.io/secret-sync']"},
								}}},
								Ports:          []corev1.ContainerPort{{Name: "health", ContainerPort: 8080}},
								LivenessProbe:  probe("/healthz"),
								ReadinessProbe: probe("/readyz"),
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
			}))
		})

		It("leaves the caller's labels alone", func() {
			Expect(secrets.Labels).To(Equal(map[string]string{"managed-services.codesphere.com/id": "svc-1"}))
		})
	})

	It("creates the syncer's objects in order", func() {
		apply()

		Expect(created).To(Equal([]model.APIResource{model.ServiceAccountAPI, model.RoleAPI, model.RoleBindingAPI, model.DeploymentAPI}))
	})

	It("removes only what it created when a create fails", func() {
		recordCreates(&model.RoleBindingAPI)
		var deleted []model.APIResource
		kube.EXPECT().Delete(ctx, mock.Anything).RunAndReturn(func(_ context.Context, ref model.ResourceRef) error {
			Expect(ref.Name).To(Equal("secret-sync-svc-1"))
			deleted = append(deleted, ref.APIResource)
			return nil
		})

		Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(errBoom))
		Expect(deleted).To(Equal([]model.APIResource{model.RoleAPI, model.ServiceAccountAPI}))
	})

	It("leaves an existing syncer alone", func() {
		recordCreates(&model.ServiceAccountAPI)

		Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(errBoom))
	})
})

var _ = Describe("DeleteSecrets", func() {
	var (
		ctx     context.Context
		kube    *mocks.MockKubernetesClient
		deleted []string
	)

	BeforeEach(func() {
		ctx = context.Background()
		kube = mocks.NewMockKubernetesClient(GinkgoT())
		deleted = nil
	})

	expectDeletes := func(err error) {
		kube.EXPECT().Delete(ctx, mock.Anything).RunAndReturn(func(_ context.Context, ref model.ResourceRef) error {
			Expect(ref.Name).To(Equal("secret-sync-svc-1"))
			Expect(ref.Namespace).To(Equal("ms-ns"))
			deleted = append(deleted, ref.Plural)
			return err
		})
		kube.EXPECT().DeleteSecret(ctx, "ms-ns", "svc-1-user").RunAndReturn(func(context.Context, string, string) error {
			deleted = append(deleted, "secret")
			return err
		})
	}

	It("stops the syncer first and deletes its Secrets last", func() {
		expectDeletes(nil)

		Expect(coco.DeleteSecrets(ctx, kube, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
		Expect(deleted).To(Equal([]string{"deployments", "rolebindings", "roles", "serviceaccounts", "secret"}))
	})

	It("skips what is already gone", func() {
		expectDeletes(client.ErrResourceNotFound)

		Expect(coco.DeleteSecrets(ctx, kube, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
	})

	It("tries everything and reports every failure", func() {
		expectDeletes(errBoom)

		err := coco.DeleteSecrets(ctx, kube, "ms-ns", "secret-sync-svc-1", "svc-1-user")
		Expect(err).To(MatchError(errBoom))
		Expect(deleted).To(HaveLen(5))
	})
})

type syncerObjects struct {
	ServiceAccount *corev1.ServiceAccount
	Role           *rbacv1.Role
	RoleBinding    *rbacv1.RoleBinding
	Deployment     *appsv1.Deployment
}

func (s *syncerObjects) add(api model.APIResource, u *unstructured.Unstructured) {
	var obj any
	switch api {
	case model.ServiceAccountAPI:
		s.ServiceAccount = &corev1.ServiceAccount{}
		obj = s.ServiceAccount
	case model.RoleAPI:
		s.Role = &rbacv1.Role{}
		obj = s.Role
	case model.RoleBindingAPI:
		s.RoleBinding = &rbacv1.RoleBinding{}
		obj = s.RoleBinding
	case model.DeploymentAPI:
		s.Deployment = &appsv1.Deployment{}
		obj = s.Deployment
	default:
		Fail("unexpected API " + api.Plural)
	}
	Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, obj)).To(Succeed())
}
