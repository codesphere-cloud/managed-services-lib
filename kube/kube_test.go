// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	gomegatypes "github.com/onsi/gomega/types"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

var (
	errBoom    = errors.New("boom")
	errInvalid = apierrors.NewInvalid(schema.GroupKind{Kind: "Deployment"}, "svc-1",
		field.ErrorList{field.Invalid(field.NewPath("spec", "replicas"), -1, "must be >= 0")})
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
	Entry("missing namespace", fmt.Errorf("create: %w", apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "rg-1")), http.StatusNotFound, true),
	Entry("missing CRD", fmt.Errorf("list: %w", &meta.NoKindMatchError{}), http.StatusBadGateway, true),
	Entry("not a Kubernetes error", errBoom, 0, false),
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
				To(ConsistOf(model.ServiceID("svc-1"), model.ServiceID("svc-2")))
		})

		It("rejects an invalid selector", func() {
			_, err := kube.ListByLabel(ctx, k8s, deploymentGVK, "=")
			Expect(err).To(MatchError(provider.ErrInvalidArgument))
		})
	})

	Describe("DeleteIfExists", func() {
		It("deletes the object, and accepts that it is gone", func() {
			ref := kube.Ref(deploymentGVK, "rg-1", "svc-1")
			Expect(kube.DeleteIfExists(ctx, k8s, ref)).To(Succeed())
			Expect(apierrors.IsNotFound(k8s.Get(ctx, key, &appsv1.Deployment{}))).To(BeTrue())
			Expect(kube.DeleteIfExists(ctx, k8s, ref)).To(Succeed())
		})

		DescribeTable("errors", func(err error, matcher gomegatypes.GomegaMatcher) {
			k8s = interceptor.NewClient(fake.NewFakeClient(), interceptor.Funcs{
				Delete: func(context.Context, ctrlclient.WithWatch, ctrlclient.Object, ...ctrlclient.DeleteOption) error {
					return err
				},
			})
			Expect(kube.DeleteIfExists(ctx, k8s, kube.Ref(deploymentGVK, "rg-1", "svc-1"))).To(matcher)
		},
			Entry("accepts a missing CRD", &meta.NoKindMatchError{}, Succeed()),
			Entry("passes others on", errBoom, MatchError(errBoom)),
		)
	})

	Describe("PatchUnchanged", func() {
		patch := kube.JSONPatch{{Op: "replace", Path: "/spec/replicas", Value: 5}}

		var read *appsv1.Deployment
		BeforeEach(func() {
			read = deployment("rg-1", "svc-1", "mysvc")
			read.UID, read.Generation, read.Spec.Replicas = "uid-1", 7, new(int32(1))
			k8s = fake.NewClientBuilder().WithObjects(read.DeepCopy()).Build()
		})
		replicas := func() int32 {
			dep := &appsv1.Deployment{}
			ExpectWithOffset(1, k8s.Get(ctx, key, dep)).To(Succeed())
			return *dep.Spec.Replicas
		}

		It("patches the object it was given", func() {
			Expect(kube.PatchUnchanged(ctx, k8s, deploymentGVK, read, patch)).To(Succeed())
			Expect(replicas()).To(BeEquivalentTo(5))
		})

		DescribeTable("leaves an object alone that", func(change func()) {
			change()
			Expect(kube.PatchUnchanged(ctx, k8s, deploymentGVK, read, patch)).NotTo(Succeed())
			Expect(replicas()).To(BeEquivalentTo(1))
		},
			Entry("was recreated", func() { read.UID = "uid-0" }),
			Entry("has a new spec", func() { read.Generation = 6 }),
		)

		// The fake client has no API error for a failed test op.
		DescribeTable("maps the API server's answer", func(err, want error) {
			k8s = interceptor.NewClient(fake.NewFakeClient(), interceptor.Funcs{
				Patch: func(context.Context, ctrlclient.WithWatch, ctrlclient.Object, ctrlclient.Patch, ...ctrlclient.PatchOption) error {
					return err
				},
			})
			Expect(kube.PatchUnchanged(ctx, k8s, deploymentGVK, read, patch)).To(MatchError(want))
		},
			Entry("a failed test op as Invalid", apierrors.NewInvalid(schema.GroupKind{}, "svc-1", nil), provider.ErrConflict),
			Entry("a failed test op as Conflict", apierrors.NewConflict(schema.GroupResource{}, "svc-1", nil), provider.ErrConflict),
			Entry("a patch that breaks the schema", errInvalid, errInvalid),
			Entry("a deleted object", apierrors.NewNotFound(schema.GroupResource{}, "svc-1"), provider.ErrServiceNotFound),
			Entry("any other error", errBoom, errBoom),
		)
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

	useCluster := func(server string) {
		path := filepath.Join(GinkgoT().TempDir(), "config")
		Expect(os.WriteFile(path, []byte(`apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "`+server+`"}}]
users: [{name: u, user: {token: t}}]
contexts: [{name: x, context: {cluster: c, user: u}}]
current-context: x
`), 0o600)).To(Succeed())
		GinkgoT().Setenv("KUBECONFIG", path)
	}

	It("logs the API server's warnings", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Warning", `299 - "unknown field \"spec.foo\""`)
			w.WriteHeader(http.StatusNotFound)
		}))
		DeferCleanup(server.Close)
		useCluster(server.URL)
		logs := gbytes.NewBuffer()
		DeferCleanup(slog.SetDefault, slog.Default())
		slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))

		k8s, err := kube.NewClient(ctrlclient.Options{FieldOwner: "ms-test"})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8s.List(context.Background(), &appsv1.DeploymentList{})).NotTo(Succeed())
		Expect(logs).To(gbytes.Say("spec.foo"))
	})

	It("maps an unreachable API server to 502", func() {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		useCluster(server.URL)

		k8s, err := kube.NewClient(ctrlclient.Options{FieldOwner: "ms-test"})
		Expect(err).NotTo(HaveOccurred())
		status, _, _ := kube.HTTPError(k8s.List(context.Background(), &appsv1.DeploymentList{}))
		Expect(status).To(Equal(http.StatusBadGateway))
	})

	It("builds both clients from KUBECONFIG", func() {
		useCluster("https://127.0.0.1:6443")

		k8s, err := kube.NewClient(ctrlclient.Options{FieldOwner: "ms-test"})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8s).NotTo(BeNil())
		clientset, err := kube.NewClientset()
		Expect(err).NotTo(HaveOccurred())
		Expect(clientset).NotTo(BeNil())
	})
})
