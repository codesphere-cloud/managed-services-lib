// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	"github.com/codesphere-cloud/managed-services-lib/confidential"
)

const workloadID = "0b7f6b57-6f2e-4d5f-9a39-3c6f1c2f8a10"

var _ = Describe("SecretSync", func() {
	var sync confidential.SecretSync

	BeforeEach(func() {
		sync = confidential.SecretSync{
			WorkloadID:       workloadID,
			VHSMURL:          "https://vhsm.example.com",
			TeamID:           42,
			Namespace:        "ms-ns",
			Name:             "secret-sync-svc-1",
			Image:            "registry.example.com/secret-sync:1",
			ImagePullSecrets: []string{"regcred"},
			Labels:           map[string]string{"managed-services.codesphere.com/id": "svc-1"},
			Secrets: []confidential.SyncedSecret{
				{
					Name:   "svc-1-user",
					Labels: map[string]string{"managed-services.codesphere.com/id": "svc-1"},
					Data: map[string]confidential.SecretValue{
						"username": confidential.Literal("app"),
						"password": confidential.FromVHSM("pg/user"),
					},
				},
				{
					Name: "svc-1-admin",
					Data: map[string]confidential.SecretValue{
						"password": confidential.FromVHSM("adminPassword"),
						"empty":    confidential.Literal(""),
					},
				},
			},
		}
	})

	It("declares which vHSM secrets go into which Secrets", func() {
		Expect(sync.Declaration()).To(Equal(`{"apiVersion":"dyneemes.enclaive.io/v1alpha1",` +
			`"vHSM":{"address":"https://vhsm.example.com","authMount":"userpass","namespace":"rg-42"},` +
			`"refreshInterval":"10s","targetNamespace":"ms-ns","secrets":[` +
			`{"name":"svc-1-user","labels":{"managed-services.codesphere.com/id":"svc-1"},"data":{` +
			`"password":{"valueFrom":{"path":"buckypaper/data/workloads/` + workloadID + `/app-secrets/pg/user","key":"value"}},` +
			`"username":{"value":"app"}}},` +
			`{"name":"svc-1-admin","data":{` +
			`"empty":{"value":""},` +
			`"password":{"valueFrom":{"path":"buckypaper/data/workloads/` + workloadID + `/app-secrets/adminPassword","key":"value"}}}}]}`))
	})

	DescribeTable("rejects a value that is not exactly one source inside app-secrets",
		func(v confidential.SecretValue) {
			sync.Secrets[0].Data["password"] = v

			_, err := sync.Declaration()
			Expect(err).To(HaveOccurred())
			_, err = sync.Objects()
			Expect(err).To(HaveOccurred())
		},
		Entry("neither", confidential.SecretValue{}),
		Entry("both", confidential.SecretValue{Literal: new("x"), VHSMPath: "x"}),
		Entry("escaping app-secrets", confidential.FromVHSM("../other")),
	)

	DescribeTable("rejects a syncer without its required fields",
		func(clear func(*confidential.SecretSync)) {
			clear(&sync)

			_, err := sync.Objects()
			Expect(err).To(HaveOccurred())
		},
		Entry("workload ID", func(s *confidential.SecretSync) { s.WorkloadID = "" }),
		Entry("vHSM URL", func(s *confidential.SecretSync) { s.VHSMURL = "" }),
		Entry("namespace", func(s *confidential.SecretSync) { s.Namespace = "" }),
		Entry("name", func(s *confidential.SecretSync) { s.Name = "" }),
		Entry("image", func(s *confidential.SecretSync) { s.Image = "" }),
	)

	Describe("Objects", func() {
		var objs confidential.SecretSyncObjects

		meta := metav1.ObjectMeta{
			Name:      "secret-sync-svc-1",
			Namespace: "ms-ns",
			Labels:    map[string]string{"managed-services.codesphere.com/id": "svc-1"},
		}

		BeforeEach(func() {
			var err error
			objs, err = sync.Objects()
			Expect(err).NotTo(HaveOccurred())
		})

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
			decl, err := sync.Declaration()
			Expect(err).NotTo(HaveOccurred())
			probe := func(path string) *corev1.Probe {
				return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString("health")}}}
			}

			Expect(objs.Deployment).To(Equal(&appsv1.Deployment{
				TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
				ObjectMeta: meta,
				Spec: appsv1.DeploymentSpec{
					Replicas: ptr.To[int32](1),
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
							Tolerations:        confidential.Tolerations(),
							ServiceAccountName: "secret-sync-svc-1",
							EnableServiceLinks: ptr.To(false),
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
			}))
		})

		It("does not share label maps between objects or with the caller", func() {
			objs.ServiceAccount.Labels["x"] = "y"

			Expect(objs.Role.Labels).NotTo(HaveKey("x"))
			Expect(sync.Labels).NotTo(HaveKey("x"))
			Expect(sync.Labels).NotTo(HaveKey("app"))
		})

		It("converts to unstructured with apiVersion and kind", func() {
			u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(objs.Deployment)

			Expect(err).NotTo(HaveOccurred())
			Expect(u).To(HaveKeyWithValue("apiVersion", "apps/v1"))
			Expect(u).To(HaveKeyWithValue("kind", "Deployment"))
		})
	})

	It("recognises Secrets written by a syncer", func() {
		Expect(confidential.OwnedBySecretSyncer(map[string]string{"dyneemes.enclaive.io/secret-sync-owned": ""})).To(BeTrue())
		Expect(confidential.OwnedBySecretSyncer(map[string]string{"other": "x"})).To(BeFalse())
		Expect(confidential.OwnedBySecretSyncer(nil)).To(BeFalse())
	})
})
