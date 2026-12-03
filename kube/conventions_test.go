// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/kube"
)

var _ = Describe("Conventions", func() {
	Describe("EscapeJSONPointer", func() {
		It("escapes / per RFC 6901", func() {
			Expect(kube.EscapeJSONPointer("managed-services.codesphere.com/replicas")).
				To(Equal("managed-services.codesphere.com~1replicas"))
		})

		It("escapes ~ before /", func() {
			Expect(kube.EscapeJSONPointer("a~b/c")).To(Equal("a~0b~1c"))
		})

		It("leaves plain segments untouched", func() {
			Expect(kube.EscapeJSONPointer("plain")).To(Equal("plain"))
		})
	})

	Describe("ReplicasFromAnnotation", func() {
		It("returns the stored replica count when present", func() {
			Expect(kube.ReplicasFromAnnotation(map[string]string{"k": "5"}, "k")).To(Equal(5))
		})

		It("falls back to DefaultPausedReplicas when the annotation is missing", func() {
			Expect(kube.ReplicasFromAnnotation(map[string]string{}, "k")).
				To(Equal(kube.DefaultPausedReplicas))
		})

		It("falls back to DefaultPausedReplicas when the annotation is not an integer", func() {
			Expect(kube.ReplicasFromAnnotation(map[string]string{"k": "abc"}, "k")).
				To(Equal(kube.DefaultPausedReplicas))
		})
	})
})
