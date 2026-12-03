// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package provider_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/client/mocks"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

func TestProvider(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Provider Suite")
}

var _ = Describe("Shared helpers", func() {
	Describe("EscapeJSONPointer", func() {
		It("escapes / per RFC 6901", func() {
			Expect(provider.EscapeJSONPointer("managed-services.codesphere.com/replicas")).
				To(Equal("managed-services.codesphere.com~1replicas"))
		})

		It("escapes ~ before /", func() {
			Expect(provider.EscapeJSONPointer("a~b/c")).To(Equal("a~0b~1c"))
		})

		It("leaves plain segments untouched", func() {
			Expect(provider.EscapeJSONPointer("plain")).To(Equal("plain"))
		})
	})

	Describe("ParseSizeMiB", func() {
		It("parses Gi quantities into MiB", func() {
			Expect(provider.ParseSizeMiB("5Gi")).To(Equal(5120))
		})

		It("parses Mi quantities into MiB", func() {
			Expect(provider.ParseSizeMiB("1024Mi")).To(Equal(1024))
		})

		It("returns 0 for an empty string", func() {
			Expect(provider.ParseSizeMiB("")).To(Equal(0))
		})

		It("returns 0 for an unparseable string", func() {
			Expect(provider.ParseSizeMiB("not-a-size")).To(Equal(0))
		})
	})

	Describe("ReplicasFromAnnotation", func() {
		It("returns the stored replica count when present", func() {
			Expect(provider.ReplicasFromAnnotation(map[string]string{"k": "5"}, "k")).To(Equal(5))
		})

		It("falls back to DefaultPausedReplicas when the annotation is missing", func() {
			Expect(provider.ReplicasFromAnnotation(map[string]string{}, "k")).
				To(Equal(provider.DefaultPausedReplicas))
		})

		It("falls back to DefaultPausedReplicas when the annotation is not an integer", func() {
			Expect(provider.ReplicasFromAnnotation(map[string]string{"k": "abc"}, "k")).
				To(Equal(provider.DefaultPausedReplicas))
		})
	})
})

var _ = Describe("PatchUnchanged", func() {
	var (
		kube *mocks.MockKubernetesClient
		base *provider.Base
	)

	BeforeEach(func() {
		kube = mocks.NewMockKubernetesClient(GinkgoT())
		base = provider.NewBase(kube, slog.New(slog.DiscardHandler))
	})

	ctx := context.Background()
	ref := model.ResourceRef{Name: "svc", Namespace: "rg-1"}
	obj := &metav1.ObjectMeta{UID: "uid-1", Generation: 3}
	change := []model.K8sPatch{{Op: "replace", Path: "/spec/image", Value: "new"}}

	It("tests the UID and generation it read before the change", func() {
		kube.EXPECT().Patch(ctx, ref, []model.K8sPatch{
			{Op: "test", Path: "/metadata/uid", Value: types.UID("uid-1")},
			{Op: "test", Path: "/metadata/generation", Value: int64(3)},
			{Op: "replace", Path: "/spec/image", Value: "new"},
		}).Return(nil).Once()

		Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(Succeed())
	})

	DescribeTable("reports a failed check as a conflict",
		func(patchErr error) {
			kube.EXPECT().Patch(ctx, ref, mock.Anything).Return(patchErr).Once()

			Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(MatchError(provider.ErrConflict))
		},
		Entry("as invalid", client.ErrResourceInvalid),
		Entry("as a conflict", client.ErrResourceConflict),
	)

	It("passes any other failure on", func() {
		boom := errors.New("boom")
		kube.EXPECT().Patch(ctx, ref, mock.Anything).Return(boom).Once()

		Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(MatchError(boom))
	})
})
