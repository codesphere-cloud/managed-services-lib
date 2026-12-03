// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"errors"
	"log/slog"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/kube/mocks"
	"github.com/codesphere-cloud/managed-services-lib/model"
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
		k8s  *mocks.MockKubernetesClient
		base *kube.Base
	)

	BeforeEach(func() {
		k8s = mocks.NewMockKubernetesClient(GinkgoT())
		base = kube.NewBase(k8s, slog.New(slog.DiscardHandler))
	})

	ctx := context.Background()
	ref := model.ResourceRef{Name: "svc", Namespace: "rg-1"}
	obj := &metav1.ObjectMeta{UID: "uid-1", Generation: 3}
	change := []model.K8sPatch{{Op: "replace", Path: "/spec/image", Value: "new"}}

	It("tests the UID and generation it read before the change", func() {
		k8s.EXPECT().Patch(ctx, ref, []model.K8sPatch{
			{Op: "test", Path: "/metadata/uid", Value: types.UID("uid-1")},
			{Op: "test", Path: "/metadata/generation", Value: int64(3)},
			{Op: "replace", Path: "/spec/image", Value: "new"},
		}).Return(nil).Once()

		Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(Succeed())
	})

	DescribeTable("reports a failed check as a conflict",
		func(patchErr error) {
			k8s.EXPECT().Patch(ctx, ref, mock.Anything).Return(patchErr).Once()

			Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(MatchError(provider.ErrConflict))
		},
		Entry("as invalid", client.ErrResourceInvalid),
		Entry("as a conflict", client.ErrResourceConflict),
	)

	It("passes any other failure on", func() {
		boom := errors.New("boom")
		k8s.EXPECT().Patch(ctx, ref, mock.Anything).Return(boom).Once()

		Expect(base.PatchUnchanged(ctx, ref, obj, change)).To(MatchError(boom))
	})
})
