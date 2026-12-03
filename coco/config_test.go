// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("Config", func() {
	Describe("Resolve", func() {
		full := coco.Config{VHSMURL: "https://default", StorageClass: "confidential", SecretSyncImage: "registry.example.com/secret-sync:1"}

		It("prefers the requested vHSM", func() {
			c, err := full.Resolve(new("https://requested"))

			Expect(err).NotTo(HaveOccurred())
			Expect(c).To(Equal(coco.Config{VHSMURL: "https://requested", StorageClass: "confidential", SecretSyncImage: "registry.example.com/secret-sync:1"}))
		})

		It("falls back to the default vHSM", func() {
			Expect(full.Resolve(nil)).To(Equal(full))
		})

		DescribeTable("rejects the request when the cluster isn't set up",
			func(unset func(*coco.Config), msg string) {
				config := full
				unset(&config)

				_, err := config.Resolve(nil)

				Expect(err).To(MatchError(provider.ErrInvalidArgument))
				Expect(err).To(MatchError(ContainSubstring(msg)))
			},
			Entry("vHSM", func(c *coco.Config) { c.VHSMURL = "" }, "Please specify a vhsmAddress"),
			Entry("storage class", func(c *coco.Config) { c.StorageClass = "" }, "Confidential storage class not defined"),
			Entry("secret sync image", func(c *coco.Config) { c.SecretSyncImage = "" }, "Secret sync image not defined"),
		)
	})
})
