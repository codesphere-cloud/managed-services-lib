// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

const (
	// A webhook sets runtimeClassName from it; pods must not set it themselves.
	runtimeAnnotation  = "dyneemes.enclaive.io/runtime"
	vhsmAnnotation     = "nitride.enclaive.io/vhsm"
	mountAnnotation    = "nitride.enclaive.io/mount"
	providerAnnotation = "nitride.enclaive.io/provider"
	WorkloadAnnotation = "nitride.enclaive.io/workload"

	LinkerdInjectAnnotation            = "linkerd.io/inject"
	linkerdInboundPolicyAnnotation     = "config.linkerd.io/default-inbound-policy"
	linkerdOutboundPolicyAnnotation    = "config.linkerd.io/default-outbound-policy"
	LinkerdSkipInboundPortsAnnotation  = "config.linkerd.io/skip-inbound-ports"
	linkerdSkipOutboundPortsAnnotation = "config.linkerd.io/skip-outbound-ports"

	tolerationKey = "codesphere.com/confidential-compute"
)

// The kata agent pulls images before the linkerd proxy runs.
const imagePullPort = 443

func NitrideAnnotations(workloadID, vhsmURL string) map[string]string {
	return map[string]string{
		runtimeAnnotation:  "dyneemes-qemu-sev-snp",
		vhsmAnnotation:     vhsmURL,
		mountAnnotation:    "nitride",
		providerAnnotation: "sev-snp-raw",
		WorkloadAnnotation: workloadID,
	}
}

func MeshAnnotations(skipInbound, skipOutbound []int32) map[string]string {
	annotations := map[string]string{
		LinkerdInjectAnnotation:            "enabled",
		linkerdInboundPolicyAnnotation:     "all-authenticated",
		linkerdOutboundPolicyAnnotation:    "all-authenticated",
		linkerdSkipOutboundPortsAnnotation: portList(append([]int32{imagePullPort}, skipOutbound...)),
	}
	if len(skipInbound) > 0 {
		annotations[LinkerdSkipInboundPortsAnnotation] = portList(skipInbound)
	}
	return annotations
}

func portList(ports []int32) string {
	ports = slices.Clone(ports)
	slices.Sort(ports)
	ports = slices.Compact(ports)
	formatted := make([]string, len(ports))
	for i, port := range ports {
		formatted[i] = strconv.Itoa(int(port))
	}
	return strings.Join(formatted, ",")
}

func Tolerations() []corev1.Toleration {
	return []corev1.Toleration{{
		Key:      tolerationKey,
		Operator: corev1.TolerationOpExists,
		Effect:   corev1.TaintEffectNoSchedule,
	}}
}
