// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package client_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/client"
)

var utilizationPVCs = map[client.ServiceLocation][]string{
	{Namespace: "rg-1", ID: "id"}: {"data-id"},
}

var _ = Describe("StorageUsedMiB", func() {
	It("queries matching PVCs and reports the fullest replica per namespace and service", func() {
		var query, path string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			query = r.URL.Query().Get("query")
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svc.1-main-0-0-0"},"value":[1,"1572864"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svc.1-main-0-1-0"},"value":[1,"3145728"]},
				{"metric":{"namespace":"rg-2","persistentvolumeclaim":"data-chi-svc.1-main-0-0-0"},"value":[1,"0"]},
				{"metric":{"namespace":"rg-3","persistentvolumeclaim":"data-chi-svc.1-main-0-0-0"},"value":[1,"1572864"]},
				{"metric":{"namespace":"rg-4","persistentvolumeclaim":"data-chi-svc.1-main-0-0-0"},"value":[1,"99999999"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svc.1-main-0-2-0"},"value":[1,"99999999"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svcX1-main-0-0-0"},"value":[1,"99999999"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-other-main-0-0-0"},"value":[1,"99999999"]}
			]}}`)
		}))
		defer server.Close()

		prometheus := client.NewPrometheusClient(server.URL + "/prometheus/")
		used, err := prometheus.StorageUsedMiB(context.Background(), map[client.ServiceLocation][]string{
			{Namespace: "rg-1", ID: "svc.1"}: {"data-chi-svc.1-main-0-0-0", "data-chi-svc.1-main-0-1-0"},
			{Namespace: "rg-2", ID: "svc.1"}: {"data-chi-svc.1-main-0-0-0"},
			{Namespace: "rg-3", ID: "svc.1"}: {"data-chi-svc.1-main-0-0-0"},
			{Namespace: "rg-1", ID: "other"}: {"data-chi-other-main-0-0-0"},
		})

		Expect(err).NotTo(HaveOccurred())
		Expect(path).To(Equal("/prometheus/api/v1/query"))
		Expect(query).To(ContainSubstring(`kubelet_volume_stats_used_bytes`))
		Expect(query).To(ContainSubstring(`data-chi-svc\\.1-main-0-0-0`))
		Expect(query).To(ContainSubstring(`data-chi-svc\\.1-main-0-1-0`))
		Expect(used).To(Equal(map[client.ServiceLocation]float64{
			{Namespace: "rg-1", ID: "svc.1"}: 3,
			{Namespace: "rg-2", ID: "svc.1"}: 0,
			{Namespace: "rg-3", ID: "svc.1"}: 2,
			{Namespace: "rg-1", ID: "other"}: 95,
		}))
	})

	It("returns valid samples alongside errors for invalid matching samples", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-good"},"value":[1,"1048576"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-bad"},"value":[1,"NaN"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-bad"},"value":[1,"+Inf"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-bad"},"value":[1,"-1"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-bad"},"value":[1,42]},
				{"metric":{"persistentvolumeclaim":"data-bad"},"value":[1,"1"]},
				{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-bad"},"value":[]}
			]}}`)
		}))
		defer server.Close()

		used, err := client.NewPrometheusClient(server.URL).StorageUsedMiB(context.Background(), map[client.ServiceLocation][]string{
			{Namespace: "rg-1", ID: "good"}: {"data-good"},
			{Namespace: "rg-1", ID: "bad"}:  {"data-bad"},
		})

		Expect(err).To(HaveOccurred())
		Expect(used).To(Equal(map[client.ServiceLocation]float64{{Namespace: "rg-1", ID: "good"}: 1}))
	})

	It("skips the query when no URL or PVCs are configured", func() {
		used, err := client.NewPrometheusClient("").StorageUsedMiB(context.Background(), utilizationPVCs)
		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(BeNil())
		used, err = client.NewPrometheusClient("not a URL").StorageUsedMiB(context.Background(), nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(BeNil())
		used, err = client.NewPrometheusClient("not a URL").StorageUsedMiB(context.Background(), map[client.ServiceLocation][]string{
			{Namespace: "rg-1", ID: "id"}: nil,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(BeNil())
	})

	It("returns an empty result for a successful empty vector", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
		}))
		defer server.Close()

		used, err := client.NewPrometheusClient(server.URL).StorageUsedMiB(context.Background(), utilizationPVCs)

		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(BeEmpty())
	})

	It("rejects invalid service locations, PVC names, duplicate ownership and URLs", func() {
		for _, test := range []struct {
			url  string
			pvcs map[client.ServiceLocation][]string
		}{
			{"http://example.test", map[client.ServiceLocation][]string{{Namespace: "rg-1"}: {"pvc"}}},
			{"http://example.test", map[client.ServiceLocation][]string{{ID: "id"}: {"pvc"}}},
			{"http://example.test", map[client.ServiceLocation][]string{{Namespace: "rg-1", ID: "id"}: {""}}},
			{"http://example.test", map[client.ServiceLocation][]string{
				{Namespace: "rg-1", ID: "a"}: {"pvc"},
				{Namespace: "rg-1", ID: "b"}: {"pvc"},
			}},
			{"not a URL", utilizationPVCs},
		} {
			_, err := client.NewPrometheusClient(test.url).StorageUsedMiB(context.Background(), test.pvcs)
			Expect(err).To(HaveOccurred())
		}
	})

	It("reports HTTP, API and malformed response errors", func() {
		for _, test := range []struct {
			status int
			body   string
		}{
			{http.StatusBadGateway, "unavailable"},
			{http.StatusOK, `{"status":"error","errorType":"execution","error":"query failed"}`},
			{http.StatusOK, `{"status":"success","data":{"resultType":"matrix","result":[]}}`},
			{http.StatusOK, `{"status":"success","data":{"resultType":"vector"}}`},
			{http.StatusOK, `not json`},
		} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = fmt.Fprint(w, test.body)
			}))
			_, err := client.NewPrometheusClient(server.URL).StorageUsedMiB(context.Background(), utilizationPVCs)
			server.Close()
			Expect(err).To(HaveOccurred())
		}
	})

	It("honors the caller's deadline", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, err := client.NewPrometheusClient(server.URL).StorageUsedMiB(ctx, utilizationPVCs)

		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue(), strings.TrimSpace(fmt.Sprint(err)))
	})

	It("bounds a slow Prometheus query to two seconds", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		start := time.Now()

		_, err := client.NewPrometheusClient(server.URL).StorageUsedMiB(context.Background(), utilizationPVCs)

		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
		Expect(time.Since(start)).To(BeNumerically("<", 3*time.Second))
	})
})
