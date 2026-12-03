// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/confidential"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("Config", func() {
	Describe("LoadConfig", func() {
		It("reads the environment", func() {
			GinkgoT().Setenv("COCO_VHSM_URL", "https://vhsm.example.com")
			GinkgoT().Setenv("COCO_STORAGE_CLASS", "confidential")
			GinkgoT().Setenv("COCO_SECRET_SYNC_IMAGE", "registry.example.com/secret-sync:1")

			Expect(confidential.LoadConfig()).To(Equal(confidential.Config{
				VHSMURL:         "https://vhsm.example.com",
				StorageClass:    "confidential",
				SecretSyncImage: "registry.example.com/secret-sync:1",
			}))
		})

		It("defaults the secret sync image only", func() {
			GinkgoT().Setenv("COCO_VHSM_URL", "")
			GinkgoT().Setenv("COCO_STORAGE_CLASS", "")
			GinkgoT().Setenv("COCO_SECRET_SYNC_IMAGE", "")

			Expect(confidential.LoadConfig()).To(Equal(confidential.Config{
				SecretSyncImage: "ghcr.io/codesphere-cloud/docker/harbor.enclaive.cloud/dyneemes/secret-sync:v1.4.3-rc.18.2-labels",
			}))
		})
	})

	Describe("ResolveVHSMURL", func() {
		It("prefers the requested address", func() {
			url, err := confidential.Config{VHSMURL: "https://default"}.ResolveVHSMURL(new("https://requested"))

			Expect(err).NotTo(HaveOccurred())
			Expect(url).To(Equal("https://requested"))
		})

		It("falls back to the default", func() {
			url, err := confidential.Config{VHSMURL: "https://default"}.ResolveVHSMURL(nil)

			Expect(err).NotTo(HaveOccurred())
			Expect(url).To(Equal("https://default"))
		})

		It("rejects the request when there is neither", func() {
			_, err := confidential.Config{}.ResolveVHSMURL(nil)

			Expect(err).To(MatchError(provider.ErrInvalidArgument))
			Expect(err).To(MatchError(ContainSubstring("Please specify a vhsmAddress")))
		})
	})

	Describe("ResolveStorageClass", func() {
		It("returns the configured class", func() {
			Expect(confidential.Config{StorageClass: "confidential"}.ResolveStorageClass()).To(Equal("confidential"))
		})

		It("rejects the request when none is configured", func() {
			_, err := confidential.Config{}.ResolveStorageClass()

			Expect(err).To(MatchError(provider.ErrInvalidArgument))
			Expect(err).To(MatchError(ContainSubstring("Confidential storage class not defined")))
		})
	})

	It("names the team's vHSM namespace", func() {
		Expect(confidential.VHSMNamespace(42)).To(Equal("rg-42"))
	})
})
