// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"

	"github.com/codesphere-cloud/managed-services-lib/confidential"
)

var _ = Describe("Pods", func() {
	It("enclaves a pod with the workload's vHSM", func() {
		Expect(confidential.NitrideAnnotations("wl-1", "https://vhsm")).To(Equal(map[string]string{
			"dyneemes.enclaive.io/runtime": "dyneemes-qemu-sev-snp",
			"nitride.enclaive.io/vhsm":     "https://vhsm",
			"nitride.enclaive.io/mount":    "nitride",
			"nitride.enclaive.io/provider": "sev-snp-raw",
			"nitride.enclaive.io/workload": "wl-1",
		}))
	})

	Describe("MeshAnnotations", func() {
		It("always skips 443 outbound and merges the extra ports", func() {
			Expect(confidential.MeshAnnotations([]int32{8000}, []int32{8000, 443})).To(Equal(map[string]string{
				"linkerd.io/inject":                         "enabled",
				"config.linkerd.io/default-inbound-policy":  "all-authenticated",
				"config.linkerd.io/default-outbound-policy": "all-authenticated",
				"config.linkerd.io/skip-outbound-ports":     "443,8000",
				"config.linkerd.io/skip-inbound-ports":      "8000",
			}))
		})

		It("leaves out skip-inbound-ports when there are none", func() {
			a := confidential.MeshAnnotations(nil, nil)

			Expect(a).To(HaveKeyWithValue("config.linkerd.io/skip-outbound-ports", "443"))
			Expect(a).NotTo(HaveKey("config.linkerd.io/skip-inbound-ports"))
		})

		It("does not modify the caller's ports", func() {
			ports := []int32{9000, 8000}
			confidential.MeshAnnotations(ports, ports)

			Expect(ports).To(Equal([]int32{9000, 8000}))
		})
	})

	It("tolerates the confidential compute taint", func() {
		Expect(confidential.Tolerations()).To(Equal([]corev1.Toleration{{
			Key:      "codesphere.com/confidential-compute",
			Operator: corev1.TolerationOpExists,
			Effect:   corev1.TaintEffectNoSchedule,
		}}))
	})
})
