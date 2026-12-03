// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential

import (
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

const (
	// RuntimeAnnotation makes a webhook set the pod's runtimeClassName, so
	// enclaved pods must not set runtimeClassName themselves.
	RuntimeAnnotation  = "dyneemes.enclaive.io/runtime"
	VHSMAnnotation     = "nitride.enclaive.io/vhsm"
	MountAnnotation    = "nitride.enclaive.io/mount"
	ProviderAnnotation = "nitride.enclaive.io/provider"
	// WorkloadAnnotation holds the confidential workload ID; its presence marks
	// a pod as confidential.
	WorkloadAnnotation = "nitride.enclaive.io/workload"

	LinkerdInjectAnnotation            = "linkerd.io/inject"
	LinkerdInboundPolicyAnnotation     = "config.linkerd.io/default-inbound-policy"
	LinkerdOutboundPolicyAnnotation    = "config.linkerd.io/default-outbound-policy"
	LinkerdSkipInboundPortsAnnotation  = "config.linkerd.io/skip-inbound-ports"
	LinkerdSkipOutboundPortsAnnotation = "config.linkerd.io/skip-outbound-ports"

	TolerationKey = "codesphere.com/confidential-compute"
)

// imagePullPort is skipped because the kata agent pulls images before the
// linkerd proxy runs.
const imagePullPort = 443

// NitrideAnnotations enclave a pod and give it access to the workload's vHSM.
func NitrideAnnotations(workloadID, vhsmURL string) map[string]string {
	return map[string]string{
		RuntimeAnnotation:  "dyneemes-qemu-sev-snp",
		VHSMAnnotation:     vhsmURL,
		MountAnnotation:    "nitride",
		ProviderAnnotation: "sev-snp-raw",
		WorkloadAnnotation: workloadID,
	}
}

// MeshAnnotations put an enclaved pod in the mesh with authenticated traffic
// only. Ports the proxy can't handle yet, such as startup probes, go in the
// skip lists.
func MeshAnnotations(skipInbound, skipOutbound []int32) map[string]string {
	a := map[string]string{
		LinkerdInjectAnnotation:            "enabled",
		LinkerdInboundPolicyAnnotation:     "all-authenticated",
		LinkerdOutboundPolicyAnnotation:    "all-authenticated",
		LinkerdSkipOutboundPortsAnnotation: portList(append([]int32{imagePullPort}, skipOutbound...)),
	}
	if len(skipInbound) > 0 {
		a[LinkerdSkipInboundPortsAnnotation] = portList(skipInbound)
	}
	return a
}

func portList(ports []int32) string {
	ports = slices.Clone(ports)
	slices.Sort(ports)
	ports = slices.Compact(ports)
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(int(p))
	}
	return strings.Join(s, ",")
}

// Tolerations let a pod onto the confidential compute nodes.
func Tolerations() []corev1.Toleration {
	return []corev1.Toleration{{
		Key:      TolerationKey,
		Operator: corev1.TolerationOpExists,
		Effect:   corev1.TaintEffectNoSchedule,
	}}
}
