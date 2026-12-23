// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package example_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/codesphere-cloud/managed-services-lib/api"
	"github.com/codesphere-cloud/managed-services-lib/config"
	"github.com/codesphere-cloud/managed-services-lib/internal/example"
	"github.com/codesphere-cloud/managed-services-lib/kube"
)

func TestExample(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Example provider")
}

// The provider behind the server that Main builds, on fake clients.
var _ = Describe("A provider wired like the downstream providers", func() {
	var (
		ctx      context.Context
		k8s      ctrlclient.Client
		applyErr error
		handler  http.Handler
	)

	BeforeEach(func() {
		ctx = context.Background()
		applyErr = nil
		k8s = ctrlclient.WithFieldOwner(fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
			Apply: func(ctx context.Context, c ctrlclient.WithWatch, obj runtime.ApplyConfiguration, opts ...ctrlclient.ApplyOption) error {
				if applyErr != nil {
					return applyErr
				}
				return c.Apply(ctx, obj, opts...)
			},
		}).Build(), example.FieldOwner)
		p := example.NewProvider(k8s, k8sfake.NewClientset().CoreV1())
		server, err := api.NewServer(&config.Config{Environment: "development"}, example.Routes(p))
		Expect(err).NotTo(HaveOccurred())
		handler = server.Handler()
	})

	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/example"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	status := func(id string) map[string]any {
		rec := call(http.MethodGet, "?id="+id, "")
		Expect(rec.Code).To(Equal(http.StatusOK))
		var all map[string]map[string]any
		Expect(json.Unmarshal(rec.Body.Bytes(), &all)).To(Succeed())
		return all[id]
	}
	deployment := func() *appsv1.Deployment {
		dep := &appsv1.Deployment{}
		Expect(k8s.Get(ctx, ctrlclient.ObjectKey{Namespace: "rg-7", Name: "svc-1"}, dep)).To(Succeed())
		return dep
	}
	const create = `{"id": "svc-1", "teamId": 7, "name": "My Service",
		"plan": {"parameters": {"replicas": 2}}, "config": {"image": "app:1"}, "secrets": {}}`
	const backup = `{"msId": "svc-1", "teamId": 7,
		"config": {"type": "s3", "endpointUrl": "https://s3.example.com", "bucket": "b", "accessKeyId": "k"},
		"secrets": {"secretKey": "shh"}}`

	It("creates, lists, pauses, resumes and deletes a service", func() {
		Expect(call(http.MethodPost, "", create).Code).To(Equal(http.StatusCreated))
		Expect(deployment().Labels).To(SatisfyAll(
			HaveKeyWithValue(kube.ServiceIDLabel, "svc-1"),
			HaveKeyWithValue(kube.ProviderLabel, example.ProviderType),
			HaveKeyWithValue(kube.NameLabel, "My-Service"),
		))

		rec := call(http.MethodGet, "", "")
		Expect(rec.Code).To(Equal(http.StatusOK))
		Expect(rec.Body.String()).To(MatchJSON(`["svc-1"]`))
		Expect(status("svc-1")).To(HaveKeyWithValue("plan", HaveKeyWithValue("parameters", HaveKeyWithValue("replicas", BeEquivalentTo(2)))))

		Expect(call(http.MethodPatch, "/svc-1", `{"id": "svc-1", "teamId": 7, "pause": true}`).Code).To(Equal(http.StatusNoContent))
		Expect(deployment().Spec.Replicas).To(HaveValue(BeZero()))
		Expect(status("svc-1")).To(SatisfyAll(
			HaveKeyWithValue("pause", true),
			HaveKeyWithValue("plan", HaveKeyWithValue("parameters", HaveKeyWithValue("replicas", BeEquivalentTo(2)))),
		))

		Expect(call(http.MethodPatch, "/svc-1", `{"id": "svc-1", "teamId": 7, "pause": false}`).Code).To(Equal(http.StatusNoContent))
		Expect(deployment().Spec.Replicas).To(HaveValue(BeEquivalentTo(2)))

		Expect(call(http.MethodPost, "/svc-1/maintenance", "").Code).To(Equal(http.StatusAccepted))

		Expect(call(http.MethodDelete, "/svc-1", "").Code).To(Equal(http.StatusNoContent))
		Expect(status("svc-1")).To(BeNil())
		Expect(call(http.MethodDelete, "/svc-1", "").Code).To(Equal(http.StatusNotFound))
	})

	It("runs a backup as a labelled Job and reports its status", func() {
		Expect(call(http.MethodPost, "/backups/bkp-1/status", backup).Code).To(Equal(http.StatusNotFound))

		Expect(call(http.MethodPut, "/backups/bkp-1", backup).Code).To(Equal(http.StatusAccepted))
		job := &batchv1.Job{}
		Expect(k8s.Get(ctx, ctrlclient.ObjectKey{Namespace: "rg-7", Name: kube.BackupJobName("bkp-1")}, job)).To(Succeed())
		Expect(job.Labels).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-1"))

		rec := call(http.MethodPost, "/backups/bkp-1/status", backup)
		Expect(rec.Code).To(Equal(http.StatusOK))
		Expect(rec.Body.String()).To(MatchJSON(`{"exists": false}`))

		Expect(call(http.MethodDelete, "/backups/bkp-1", backup).Code).To(Equal(http.StatusAccepted))
		Expect(k8s.Get(ctx, ctrlclient.ObjectKeyFromObject(job), job)).NotTo(Succeed())
	})

	DescribeTable("answers Kubernetes errors through kube.HTTPError",
		func(err error, code int) {
			applyErr = err
			Expect(call(http.MethodPost, "", create).Code).To(Equal(code))
		},
		Entry("a conflict", apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, "svc-1", errors.New("changed")), http.StatusConflict),
		Entry("any other API error", apierrors.NewInternalError(errors.New("boom")), http.StatusBadGateway),
	)
})
