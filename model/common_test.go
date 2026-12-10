// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package model_test

import (
	"strings"

	"github.com/gin-gonic/gin/binding"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/model"
)

var _ = Describe("BackupStoreConfig", func() {
	valid := func() model.BackupStoreConfig {
		return model.BackupStoreConfig{
			Type:        "s3",
			EndpointURL: "https://s3.example.com",
			Bucket:      "backups",
			Prefix:      "team/7",
			AccessKeyID: "key",
		}
	}

	It("accepts a valid store", func() {
		Expect(binding.Validator.ValidateStruct(valid())).To(Succeed())
	})

	DescribeTable("rejects an invalid store",
		func(mutate func(*model.BackupStoreConfig)) {
			store := valid()
			mutate(&store)
			Expect(binding.Validator.ValidateStruct(store)).NotTo(Succeed())
		},
		Entry("unsupported type", func(s *model.BackupStoreConfig) { s.Type = "gcs" }),
		Entry("endpoint not a URL", func(s *model.BackupStoreConfig) { s.EndpointURL = "s3.example.com" }),
		Entry("bucket too long", func(s *model.BackupStoreConfig) { s.Bucket = strings.Repeat("a", 256) }),
		Entry("prefix with leading slash", func(s *model.BackupStoreConfig) { s.Prefix = "/team" }),
		Entry("prefix with trailing slash", func(s *model.BackupStoreConfig) { s.Prefix = "team/" }),
		Entry("missing access key", func(s *model.BackupStoreConfig) { s.AccessKeyID = "" }),
	)

	It("rejects secrets without a secret key", func() {
		Expect(binding.Validator.ValidateStruct(model.BackupStoreSecrets{})).NotTo(Succeed())
	})

	DescribeTable("validates the optional encryption key",
		func(key string, valid bool) {
			err := binding.Validator.ValidateStruct(model.BackupStoreSecrets{SecretKey: "s", EncryptionKey: key})
			if valid {
				Expect(err).To(Succeed())
			} else {
				Expect(err).NotTo(Succeed())
			}
		},
		Entry("absent", "", true),
		Entry("16 characters", strings.Repeat("k", 16), true),
		Entry("too short", strings.Repeat("k", 15), false),
	)

	DescribeTable("Path",
		func(prefix, want string) {
			store := valid()
			store.Prefix = prefix
			Expect(store.Path()).To(Equal(want))
		},
		Entry("bucket only", "", "backups"),
		Entry("bucket and prefix", "team/7", "backups/team/7"),
		Entry("prefix is not cleaned", "team/../other", "backups/team/../other"),
	)
})
