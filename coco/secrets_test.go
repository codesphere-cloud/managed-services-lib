// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"context"
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/client/mocks"
	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const workloadID = "00000000-0000-4000-8000-000000000001"

var _ = Describe("ApplySecrets", func() {
	var (
		ctx     context.Context
		kube    *mocks.MockKubernetesClient
		config  coco.Config
		secrets coco.Secrets
		created map[string]string
	)

	BeforeEach(func() {
		ctx = context.Background()
		kube = mocks.NewMockKubernetesClient(GinkgoT())
		created = map[string]string{}
		config = coco.Config{
			VHSMURL: "https://vhsm.example.com",
			ClusterSecretStores: map[string]string{
				"https://vhsm.example.com/":   "vhsm-default",
				"https://other.example.com/a": "vhsm-other",
			},
		}
		secrets = coco.Secrets{
			WorkloadID: workloadID,
			TeamID:     42,
			Namespace:  "ms-ns",
			Labels:     map[string]string{"managed-services.codesphere.com/id": "svc-1"},
			Secrets: []coco.Secret{
				{
					Name:   "svc-1-user",
					Labels: map[string]string{"cnpg.io/reload": "true"},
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

	recordCreates := func() {
		kube.EXPECT().Create(ctx, model.ExternalSecretAPI, "ms-ns", mock.Anything).RunAndReturn(
			func(_ context.Context, _ model.APIResource, _ string, u *unstructured.Unstructured) (*unstructured.Unstructured, error) {
				b, err := json.Marshal(u.Object)
				Expect(err).NotTo(HaveOccurred())
				created[u.GetName()] = string(b)
				return u, nil
			})
	}

	It("creates an ExternalSecret per Secret, reading through the vHSM's store", func() {
		recordCreates()

		Expect(config.ApplySecrets(ctx, kube, secrets)).To(Succeed())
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
						"metadata": {"labels": {"cnpg.io/reload": "true"}},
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
	})

	It("keeps what already exists, so a retry creates the rest", func() {
		kube.EXPECT().Create(ctx, model.ExternalSecretAPI, "ms-ns", mock.Anything).RunAndReturn(
			func(_ context.Context, _ model.APIResource, _ string, u *unstructured.Unstructured) (*unstructured.Unstructured, error) {
				if u.GetName() == "svc-1-user" {
					return nil, client.ErrResourceConflict
				}
				created[u.GetName()] = ""
				return u, nil
			})

		Expect(config.ApplySecrets(ctx, kube, secrets)).To(Succeed())
		Expect(created).To(HaveKey("svc-1-admin"))
	})

	DescribeTable("matches the store regardless of host case and trailing slashes",
		func(vhsmURL, store string) {
			recordCreates()
			config.VHSMURL = vhsmURL

			Expect(config.ApplySecrets(ctx, kube, secrets)).To(Succeed())
			Expect(created["svc-1-user"]).To(ContainSubstring(`"name":"` + store + `"`))
		},
		Entry("same", "https://vhsm.example.com/", "vhsm-default"),
		Entry("no slash", "https://vhsm.example.com", "vhsm-default"),
		Entry("host case", "HTTPS://VHSM.Example.com//", "vhsm-default"),
		Entry("path", " https://other.example.com/a/ ", "vhsm-other"),
	)

	DescribeTable("rejects what can't be synced before creating anything",
		func(change func(*coco.Config, *coco.Secrets)) {
			change(&config, &secrets)

			Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(provider.ErrInvalidArgument))
		},
		Entry("workload ID", func(_ *coco.Config, s *coco.Secrets) { s.WorkloadID = "" }),
		Entry("vHSM URL", func(c *coco.Config, _ *coco.Secrets) { c.VHSMURL = "" }),
		Entry("namespace", func(_ *coco.Config, s *coco.Secrets) { s.Namespace = "" }),
		Entry("secrets", func(_ *coco.Config, s *coco.Secrets) { s.Secrets = nil }),
		Entry("value with both sources", func(_ *coco.Config, s *coco.Secrets) {
			s.Secrets[1].Data["admin-password"] = coco.SecretValue{Literal: new("x"), VHSMPath: "x"}
		}),
		Entry("vHSM without a store", func(c *coco.Config, _ *coco.Secrets) { c.VHSMURL = "https://unknown.example.com" }),
		Entry("path case differs", func(c *coco.Config, _ *coco.Secrets) { c.VHSMURL = "https://other.example.com/A" }),
		Entry("Secret without a vHSM value", func(_ *coco.Config, s *coco.Secrets) {
			s.Secrets[1].Data = map[string]coco.SecretValue{"username": coco.Literal("app")}
		}),
		Entry("escaping app-secrets", func(_ *coco.Config, s *coco.Secrets) {
			s.Secrets[1].Data["admin-password"] = coco.FromVHSM("../other")
		}),
	)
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
			Expect(ref.Namespace).To(Equal("ms-ns"))
			deleted = append(deleted, ref.Plural+" "+ref.Name)
			return err
		})
		kube.EXPECT().DeleteSecret(ctx, "ms-ns", "svc-1-user").RunAndReturn(func(context.Context, string, string) error {
			deleted = append(deleted, "secret")
			return err
		})
	}

	It("stops whatever fills the Secrets, including a legacy syncer, before deleting them", func() {
		expectDeletes(nil)

		Expect(coco.DeleteSecrets(ctx, kube, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
		Expect(deleted).To(Equal([]string{
			"deployments secret-sync-svc-1",
			"rolebindings secret-sync-svc-1",
			"roles secret-sync-svc-1",
			"serviceaccounts secret-sync-svc-1",
			"externalsecrets svc-1-user",
			"secret",
		}))
	})

	It("skips what is already gone", func() {
		expectDeletes(client.ErrResourceNotFound)

		Expect(coco.DeleteSecrets(ctx, kube, "ms-ns", "secret-sync-svc-1", "svc-1-user")).To(Succeed())
	})
})
