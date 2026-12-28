// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"context"
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const workloadID = "00000000-0000-4000-8000-000000000001"

var _ = Describe("ApplySecrets", func() {
	var (
		ctx     context.Context
		k8s     ctrlclient.Client
		target  coco.Target
		secrets coco.Secrets
		created map[string]string
	)

	BeforeEach(func() {
		ctx = context.Background()
		created = map[string]string{}
		target = coco.Target{VHSMURL: "https://vhsm.example.com", StorageClass: "confidential", ClusterSecretStore: "vhsm-default"}
		secrets = coco.Secrets{
			WorkloadID: workloadID,
			TeamID:     42,
			Namespace:  "ms-ns",
			Labels:     map[string]string{"managed-services.codesphere.com/id": "svc-1"},
			Secrets: []coco.Secret{
				{
					Name:   "svc-1-user",
					Type:   corev1.SecretTypeBasicAuth,
					Labels: map[string]string{"example.com/role": "user"},
					Data: map[string]coco.SecretValue{
						"username": coco.Literal(`{{ .password }} "x"`),
						"password": coco.FromVHSM("pg/user"),
					},
				},
				{
					Name: "svc-1-admin",
					Data: map[string]coco.SecretValue{"admin-password": coco.FromVHSM("adminPassword")},
				},
			},
		}
	})

	recordCreates := func(existing string) {
		k8s = fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
			Create: func(_ context.Context, _ ctrlclient.WithWatch, obj ctrlclient.Object, _ ...ctrlclient.CreateOption) error {
				Expect(obj.GetNamespace()).To(Equal("ms-ns"))
				if obj.GetName() == existing {
					return apierrors.NewAlreadyExists(schema.GroupResource{Resource: "externalsecrets"}, existing)
				}
				b, err := json.Marshal(obj)
				Expect(err).NotTo(HaveOccurred())
				created[obj.GetName()] = string(b)
				return nil
			},
		}).Build()
	}

	It("creates an ExternalSecret per Secret, reading through the vHSM's store", func() {
		recordCreates("")

		Expect(target.ApplySecrets(ctx, k8s, secrets)).To(Succeed())
		Expect(created).To(HaveLen(2))
		Expect(created["svc-1-user"]).To(MatchJSON(`{
			"apiVersion": "external-secrets.io/v1",
			"kind": "ExternalSecret",
			"metadata": {
				"name": "svc-1-user",
				"namespace": "ms-ns",
				"labels": {"managed-services.codesphere.com/id": "svc-1"}
			},
			"spec": {
				"refreshInterval": "10s",
				"secretStoreRef": {"kind": "ClusterSecretStore", "name": "vhsm-default"},
				"target": {
					"name": "svc-1-user",
					"creationPolicy": "Owner",
					"deletionPolicy": "Retain",
					"template": {
						"engineVersion": "v2",
						"type": "kubernetes.io/basic-auth",
						"metadata": {"labels": {"managed-services.codesphere.com/id": "svc-1", "example.com/role": "user"}},
						"data": {
							"password": "{{ index . \"password\" }}",
							"username": "{{ \"{{ .password }} \\\"x\\\"\" }}"
						}
					}
				},
				"data": [{
					"secretKey": "password",
					"remoteRef": {
						"key": "rg-42/buckypaper/data/workloads/00000000-0000-4000-8000-000000000001/app-secrets/pg/user",
						"property": "value"
					}
				}]
			}
		}`))
		Expect(created["svc-1-admin"]).To(ContainSubstring(`"admin-password":"{{ index . \"admin-password\" }}"`))
		Expect(created["svc-1-admin"]).NotTo(ContainSubstring(`"type"`))
		Expect(created["svc-1-admin"]).To(ContainSubstring(`"metadata":{"labels":{"managed-services.codesphere.com/id":"svc-1"}}`))
	})

	It("lets a Secret's own labels win over the service labels", func() {
		recordCreates("")
		secrets.Secrets[1].Labels = map[string]string{"managed-services.codesphere.com/id": "other"}

		Expect(target.ApplySecrets(ctx, k8s, secrets)).To(Succeed())
		Expect(created["svc-1-admin"]).To(ContainSubstring(`"metadata":{"labels":{"managed-services.codesphere.com/id":"other"}}`))
	})

	It("keeps what already exists, so a retry creates the rest", func() {
		recordCreates("svc-1-user")

		Expect(target.ApplySecrets(ctx, k8s, secrets)).To(Succeed())
		Expect(created).To(HaveKey("svc-1-admin"))
	})

	DescribeTable("rejects what can't be synced before creating anything",
		func(change func(*coco.Target, *coco.Secrets)) {
			recordCreates("")
			change(&target, &secrets)

			Expect(target.ApplySecrets(ctx, k8s, secrets)).To(MatchError(provider.ErrInvalidArgument))
			Expect(created).To(BeEmpty())
		},
		Entry("workload ID", func(_ *coco.Target, s *coco.Secrets) { s.WorkloadID = "" }),
		Entry("store", func(t *coco.Target, _ *coco.Secrets) { t.ClusterSecretStore = "" }),
		Entry("namespace", func(_ *coco.Target, s *coco.Secrets) { s.Namespace = "" }),
		Entry("secrets", func(_ *coco.Target, s *coco.Secrets) { s.Secrets = nil }),
		Entry("empty value", func(_ *coco.Target, s *coco.Secrets) {
			s.Secrets[1].Data["admin-password"] = coco.SecretValue{}
		}),
		Entry("Secret without a vHSM value", func(_ *coco.Target, s *coco.Secrets) {
			s.Secrets[1].Data = map[string]coco.SecretValue{"username": coco.Literal("app")}
		}),
		Entry("escaping app-secrets", func(_ *coco.Target, s *coco.Secrets) {
			s.Secrets[1].Data["admin-password"] = coco.FromVHSM("../other")
		}),
	)
})

var _ = Describe("DeleteSecrets", func() {
	var (
		ctx     context.Context
		k8s     ctrlclient.Client
		deleted []string
	)

	BeforeEach(func() {
		ctx = context.Background()
		deleted = nil
	})

	expectDeletes := func(result func(kind string) error) {
		k8s = fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(_ context.Context, _ ctrlclient.WithWatch, obj ctrlclient.Object, _ ...ctrlclient.DeleteOption) error {
				Expect(obj.GetNamespace()).To(Equal("ms-ns"))
				deleted = append(deleted, obj.GetObjectKind().GroupVersionKind().GroupKind().String()+" "+obj.GetName())
				return result(obj.GetObjectKind().GroupVersionKind().Kind)
			},
		}).Build()
	}

	It("stops whatever fills the Secrets, including a legacy syncer, before deleting them", func() {
		expectDeletes(func(string) error { return nil })

		Expect(coco.DeleteSecrets(ctx, k8s, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
		Expect(deleted).To(Equal([]string{
			"Deployment.apps secret-sync-svc-1",
			"RoleBinding.rbac.authorization.k8s.io secret-sync-svc-1",
			"Role.rbac.authorization.k8s.io secret-sync-svc-1",
			"ServiceAccount secret-sync-svc-1",
			"ExternalSecret.external-secrets.io svc-1-user",
			"Secret svc-1-user",
		}))
	})

	It("skips what is already gone", func() {
		expectDeletes(func(string) error { return apierrors.NewNotFound(schema.GroupResource{}, "gone") })

		Expect(coco.DeleteSecrets(ctx, k8s, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
	})

	It("deletes the Secrets where the ExternalSecret CRD isn't installed", func() {
		expectDeletes(func(kind string) error {
			if kind == "ExternalSecret" {
				return &meta.NoKindMatchError{}
			}
			return nil
		})

		Expect(coco.DeleteSecrets(ctx, k8s, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
		Expect(deleted).To(ContainElement("Secret svc-1-user"))
	})
})
