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
	Describe("LoadConfig", func() {
		It("reads the environment", func() {
			GinkgoT().Setenv("COCO_VHSM_URL", "https://vhsm.example.com")
			GinkgoT().Setenv("COCO_STORAGE_CLASS", "confidential")

			Expect(coco.LoadConfig()).To(Equal(coco.Config{
				VHSMURL:      "https://vhsm.example.com",
				StorageClass: "confidential",
			}))
		})

		It("has no defaults", func() {
			GinkgoT().Setenv("COCO_VHSM_URL", "")
			GinkgoT().Setenv("COCO_STORAGE_CLASS", "")

			Expect(coco.LoadConfig()).To(Equal(coco.Config{}))
		})
	})

	Describe("Resolve", func() {
		full := coco.Config{VHSMURL: "https://default", StorageClass: "confidential"}

		It("prefers the requested vHSM", func() {
			c, err := full.Resolve(new("https://requested"))

			Expect(err).NotTo(HaveOccurred())
			Expect(c).To(Equal(coco.Config{VHSMURL: "https://requested", StorageClass: "confidential"}))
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
		)
	})
})
