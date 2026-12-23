// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var _ = DescribeTable("HTTPError",
	func(err error, status int, ok bool) {
		got, _, mapped := kube.HTTPError(err)
		Expect(mapped).To(Equal(ok))
		Expect(got).To(Equal(status))
	},
	Entry("missing object", fmt.Errorf("get: %w", apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "p")), http.StatusBadGateway, true),
	Entry("existing object", apierrors.NewAlreadyExists(schema.GroupResource{Resource: "pods"}, "p"), http.StatusConflict, true),
	Entry("update conflict", apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, "p", nil), http.StatusConflict, true),
	Entry("invalid object", apierrors.NewInvalid(schema.GroupKind{Kind: "Pod"}, "p", nil), http.StatusBadGateway, true),
	Entry("other API error", apierrors.NewServiceUnavailable("down"), http.StatusBadGateway, true),
	Entry("not a Kubernetes error", errors.New("boom"), 0, false),
)

var _ = Describe("Helpers", func() {
	Describe("ParseSizeMiB", func() {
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

	deploymentGVK := appsv1.SchemeGroupVersion.WithKind("Deployment")
	key := ctrlclient.ObjectKey{Namespace: "rg-1", Name: "svc-1"}

	var (
		ctx context.Context
		k8s ctrlclient.Client
	)

	deployment := func(namespace, id, providerType string) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
			Name:        id,
			Namespace:   namespace,
			Labels:      map[string]string{kube.ProviderLabel: providerType, kube.ServiceIDLabel: id},
			Annotations: map[string]string{"replicas": "3"},
		}}
	}

	BeforeEach(func() {
		ctx = context.Background()
		k8s = fake.NewClientBuilder().WithObjects(
			deployment("rg-1", "svc-1", "mysvc"),
			deployment("rg-2", "svc-2", "mysvc"),
			deployment("rg-2", "other-1", "other"),
		).Build()
	})

	Describe("FindServiceNamespace", func() {
		It("finds the namespace of the provider's service", func() {
			Expect(kube.FindServiceNamespace(ctx, k8s, deploymentGVK, "mysvc", "svc-2")).To(Equal("rg-2"))
		})

		It("reports a service of another provider as not found", func() {
			_, err := kube.FindServiceNamespace(ctx, k8s, deploymentGVK, "mysvc", "other-1")
			Expect(err).To(MatchError(provider.ErrServiceNotFound))
		})
	})

	Describe("ListByLabel", func() {
		It("returns the service IDs across namespaces", func() {
			Expect(kube.ListByLabel(ctx, k8s, deploymentGVK, kube.ProviderLabel+"=mysvc")).
				To(ConsistOf("svc-1", "svc-2"))
		})

		It("rejects an invalid selector", func() {
			_, err := kube.ListByLabel(ctx, k8s, deploymentGVK, "=")
			Expect(err).To(MatchError(provider.ErrInvalidArgument))
		})
	})

	Describe("StoredReplicas", func() {
		It("reads the annotation", func() {
			Expect(kube.StoredReplicas(ctx, k8s, deploymentGVK, key, "replicas")).To(Equal(3))
		})
	})
})

var _ = Describe("Conventions", func() {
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

var _ = Describe("JSONPatch", func() {
	It("is a JSON patch", func() {
		Expect(kube.JSONPatch{}.Type()).To(Equal(types.JSONPatchType))
	})

	It("sends zero values", func() {
		data, err := kube.JSONPatch{{Op: "replace", Path: "/spec/replicas", Value: 0}}.Data(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(MatchJSON(`[{"op":"replace","path":"/spec/replicas","value":0}]`))
	})

	It("changes the object while its test ops hold, and leaves it alone otherwise", func() {
		ctx := context.Background()
		stored := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: "rg-1", Annotations: map[string]string{"owner": "test"}}}
		stored.Spec.Replicas = new(int32(2))
		k8s := fake.NewClientBuilder().WithObjects(stored).Build()
		key := ctrlclient.ObjectKeyFromObject(stored)
		annotation := "/metadata/annotations/" + kube.EscapeJSONPointer("example.com/replicas")

		dep := &appsv1.Deployment{}
		Expect(k8s.Get(ctx, key, dep)).To(Succeed())
		Expect(k8s.Patch(ctx, dep, kube.JSONPatch{
			{Op: "test", Path: "/spec/replicas", Value: 2},
			{Op: "replace", Path: "/spec/replicas", Value: 0},
			{Op: "add", Path: annotation, Value: "2"},
		})).To(Succeed())
		Expect(dep.Spec.Replicas).To(HaveValue(BeZero()))
		Expect(dep.Annotations).To(HaveKeyWithValue("example.com/replicas", "2"))

		Expect(k8s.Patch(ctx, dep, kube.JSONPatch{
			{Op: "test", Path: "/spec/replicas", Value: 2},
			{Op: "replace", Path: "/spec/replicas", Value: 5},
		})).NotTo(Succeed())
		Expect(k8s.Get(ctx, key, dep)).To(Succeed())
		Expect(dep.Spec.Replicas).To(HaveValue(BeZero()))
	})
})

var _ = Describe("EscapeJSONPointer", func() {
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

var _ = Describe("NewClient", func() {
	It("needs a field owner", func() {
		_, err := kube.NewClient(ctrlclient.Options{})
		Expect(err).To(MatchError(ContainSubstring("FieldOwner")))
	})

	It("builds both clients from KUBECONFIG", func() {
		path := filepath.Join(GinkgoT().TempDir(), "config")
		Expect(os.WriteFile(path, []byte(`apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:6443"}}]
users: [{name: u, user: {token: t}}]
contexts: [{name: x, context: {cluster: c, user: u}}]
current-context: x
`), 0o600)).To(Succeed())
		GinkgoT().Setenv("KUBECONFIG", path)

		k8s, err := kube.NewClient(ctrlclient.Options{FieldOwner: "ms-test"})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8s).NotTo(BeNil())
		clientset, err := kube.NewClientset()
		Expect(err).NotTo(HaveOccurred())
		Expect(clientset).NotTo(BeNil())
	})
})
