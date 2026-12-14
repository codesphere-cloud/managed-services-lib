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

	"github.com/codesphere-cloud/managed-services-lib/client/mocks"
	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("ApplySecrets with ESO", func() {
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
			UseESO:  true,
			ClusterSecretStores: map[string]string{
				"https://vhsm.example.com/":   "vhsm-default",
				"https://other.example.com/a": "vhsm-other",
			},
		}
		secrets = coco.Secrets{
			WorkloadID: workloadID,
			TeamID:     42,
			Namespace:  "ms-ns",
			Name:       "secret-sync-svc-1",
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

	It("needs no syncer image", func() {
		recordCreates()
		config.SecretSyncImage = ""

		Expect(config.ApplySecrets(ctx, kube, secrets)).To(Succeed())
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

	DescribeTable("rejects what ESO can't sync before creating anything",
		func(change func(*coco.Config, *coco.Secrets)) {
			change(&config, &secrets)

			Expect(config.ApplySecrets(ctx, kube, secrets)).To(MatchError(provider.ErrInvalidArgument))
		},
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
