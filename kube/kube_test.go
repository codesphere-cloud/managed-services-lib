// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"encoding/json"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/kube/mocks"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = Describe("ParseSizeMiB", func() {
	It("parses Gi quantities into MiB", func() {
		Expect(kube.ParseSizeMiB("5Gi")).To(Equal(5120))
	})

	It("parses Mi quantities into MiB", func() {
		Expect(kube.ParseSizeMiB("1024Mi")).To(Equal(1024))
	})

	It("returns 0 for an empty string", func() {
		Expect(kube.ParseSizeMiB("")).To(Equal(0))
	})

	It("returns 0 for an unparseable string", func() {
		Expect(kube.ParseSizeMiB("not-a-size")).To(Equal(0))
	})
})

var _ = Describe("PatchUnchanged", func() {
	var (
		k8s *mocks.MockKubernetesClient
	)

	BeforeEach(func() {
		k8s = mocks.NewMockKubernetesClient(GinkgoT())
	})

	ctx := context.Background()
	ref := kube.ResourceRef{Name: "svc", Namespace: "rg-1"}
	obj := &metav1.ObjectMeta{UID: "uid-1", Generation: 3}
	change := []kube.PatchOp{{Op: "replace", Path: "/spec/image", Value: "new"}}

	It("tests the UID and generation it read before the change", func() {
		k8s.EXPECT().Patch(ctx, ref, []kube.PatchOp{
			{Op: "test", Path: "/metadata/uid", Value: types.UID("uid-1")},
			{Op: "test", Path: "/metadata/generation", Value: int64(3)},
			{Op: "replace", Path: "/spec/image", Value: "new"},
		}).Return(nil).Once()

		Expect(kube.PatchUnchanged(ctx, k8s, ref, obj, change)).To(Succeed())
	})

	DescribeTable("reports a failed check as a conflict",
		func(patchErr error) {
			k8s.EXPECT().Patch(ctx, ref, mock.Anything).Return(patchErr).Once()

			Expect(kube.PatchUnchanged(ctx, k8s, ref, obj, change)).To(MatchError(provider.ErrConflict))
		},
		Entry("as invalid", client.ErrResourceInvalid),
		Entry("as a conflict", client.ErrResourceConflict),
	)

	It("passes any other failure on", func() {
		boom := errors.New("boom")
		k8s.EXPECT().Patch(ctx, ref, mock.Anything).Return(boom).Once()

		Expect(kube.PatchUnchanged(ctx, k8s, ref, obj, change)).To(MatchError(boom))
	})
})

var _ = Describe("Conventions", func() {
	Describe("PatchOp", func() {
		It("sends zero values", func() {
			data, err := json.Marshal(kube.PatchOp{Op: "replace", Path: "/spec/replicas", Value: 0})
			Expect(err).NotTo(HaveOccurred())
			Expect(data).To(MatchJSON(`{"op":"replace","path":"/spec/replicas","value":0}`))
		})
	})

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
