// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"maps"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/coco"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("Config", func() {
	Describe("Resolve", func() {
		config := coco.Config{
			StorageClass: "confidential",
			ClusterSecretStores: map[string]string{
				"https://vhsm.example.com/":   "vhsm-default",
				"https://other.example.com/a": "vhsm-other",
			},
		}

		DescribeTable("picks the store of the requested vHSM, ignoring case and trailing slashes",
			func(vhsmURL, store string) {
				t, err := config.Resolve(new(vhsmURL))

				Expect(err).NotTo(HaveOccurred())
				Expect(t).To(Equal(coco.Target{VHSMURL: strings.TrimSpace(vhsmURL), StorageClass: "confidential", ClusterSecretStore: store}))
			},
			Entry("same", "https://vhsm.example.com/", "vhsm-default"),
			Entry("no slash", "https://vhsm.example.com", "vhsm-default"),
			Entry("host case", "HTTPS://VHSM.Example.com//", "vhsm-default"),
			Entry("path", " https://other.example.com/a/ ", "vhsm-other"),
			Entry("path case", "https://other.example.com/A", "vhsm-other"),
		)

		DescribeTable("rejects the request when the cluster can't host it",
			func(c coco.Config, vhsmAddress *string, msg string) {
				_, err := c.Resolve(vhsmAddress)

				Expect(err).To(MatchError(provider.ErrInvalidArgument))
				Expect(err).To(MatchError(ContainSubstring(msg)))
			},
			Entry("no vHSM", config, nil, "needs a vhsmAddress"),
			Entry("empty vHSM", config, new(""), "needs a vhsmAddress"),
			Entry("vHSM without a store", config, new("https://unknown.example.com"), "No secret store is configured"),
		)
	})

	Describe("Validate", func() {
		valid := coco.Config{
			ClusterSecretStores: map[string]string{"https://vhsm.example.com/": "vhsm-default", "https://other.example.com": "vhsm.other"},
		}

		It("accepts a store for every vHSM", func() {
			Expect(valid.Validate()).To(Succeed())
		})

		It("accepts a cluster without CoCo", func() {
			Expect(coco.Config{}.Validate()).To(Succeed())
		})

		DescribeTable("rejects stores that would fail requests",
			func(change func(*coco.Config), msg string) {
				config := valid
				config.ClusterSecretStores = maps.Clone(valid.ClusterSecretStores)
				change(&config)

				Expect(config.Validate()).To(MatchError(ContainSubstring(msg)))
			},
			Entry("invalid store name", func(c *coco.Config) { c.ClusterSecretStores["https://third.example.com"] = "Bad_Name" }, `"Bad_Name"`),
			Entry("empty vHSM URL", func(c *coco.Config) { c.ClusterSecretStores[" "] = "vhsm-empty" }, "has no vHSM URL"),
			Entry("same vHSM twice", func(c *coco.Config) { c.ClusterSecretStores["HTTPS://VHSM.example.com"] = "vhsm-dup" }, "are the same"),
			Entry("same vHSM path in another case", func(c *coco.Config) {
				c.ClusterSecretStores["https://third.example.com/a"] = "vhsm-third"
				c.ClusterSecretStores["https://third.example.com/A"] = "vhsm-dup"
			}, "are the same"),
		)
	})
})
