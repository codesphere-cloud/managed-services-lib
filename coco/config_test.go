// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"maps"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("Config", func() {
	Describe("Resolve", func() {
		full := coco.Config{VHSMURL: "https://default", StorageClass: "confidential"}

		It("prefers the requested vHSM", func() {
			c, err := full.Resolve(new("https://requested"))

			Expect(err).NotTo(HaveOccurred())
			want := full
			want.VHSMURL = "https://requested"
			Expect(c).To(Equal(want))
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

	Describe("Validate", func() {
		eso := coco.Config{
			VHSMURL:             "https://vhsm.example.com",
			UseESO:              true,
			ClusterSecretStores: map[string]string{"https://vhsm.example.com/": "vhsm-default", "https://other.example.com": "vhsm.other"},
		}

		It("accepts ESO with a store for every vHSM", func() {
			Expect(eso.Validate()).To(Succeed())
		})

		It("accepts the syncer without stores", func() {
			Expect(coco.Config{VHSMURL: "https://vhsm.example.com"}.Validate()).To(Succeed())
		})

		It("accepts ESO without a default vHSM", func() {
			config := eso
			config.VHSMURL = ""

			Expect(config.Validate()).To(Succeed())
		})

		DescribeTable("rejects ESO stores that would fail requests",
			func(change func(*coco.Config), msg string) {
				config := eso
				config.ClusterSecretStores = maps.Clone(eso.ClusterSecretStores)
				change(&config)

				Expect(config.Validate()).To(MatchError(ContainSubstring(msg)))
			},
			Entry("none", func(c *coco.Config) { c.ClusterSecretStores = nil }, "at least one ClusterSecretStore"),
			Entry("no store for the default vHSM", func(c *coco.Config) { c.VHSMURL = "https://unknown.example.com" }, "default vHSM https://unknown.example.com"),
			Entry("invalid store name", func(c *coco.Config) { c.ClusterSecretStores["https://third.example.com"] = "Bad_Name" }, `"Bad_Name"`),
			Entry("empty vHSM URL", func(c *coco.Config) { c.ClusterSecretStores[" "] = "vhsm-empty" }, "has no vHSM URL"),
			Entry("same vHSM twice", func(c *coco.Config) { c.ClusterSecretStores["HTTPS://VHSM.example.com"] = "vhsm-dup" }, "are the same"),
		)
	})
})
