// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package client_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/client"
)

var utilizationPVCs = map[client.ServiceLocation]string{
	{Namespace: "rg-1", ID: "id"}: "data-id",
}

var _ = Describe("StorageUsedMiBMatching response handling", func() {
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
		used, err := prometheus.StorageUsedMiBMatching(context.Background(), map[client.ServiceLocation]string{
			{Namespace: "rg-1", ID: "svc.1"}: `data-chi-svc\.1-main-0-(0|1)-0`,
			{Namespace: "rg-2", ID: "svc.1"}: `data-chi-svc\.1-main-0-0-0`,
			{Namespace: "rg-3", ID: "svc.1"}: `data-chi-svc\.1-main-0-0-0`,
			{Namespace: "rg-1", ID: "other"}: `data-chi-other-main-0-0-0`,
		})

		Expect(err).NotTo(HaveOccurred())
		Expect(path).To(Equal("/prometheus/api/v1/query"))
		Expect(query).To(ContainSubstring(`kubelet_volume_stats_used_bytes`))
		Expect(query).To(ContainSubstring(`data-chi-svc\\.1-main-0-(0|1)-0`))
		Expect(used).To(Equal(map[client.ServiceLocation]float64{
			{Namespace: "rg-1", ID: "svc.1"}: 3,
			{Namespace: "rg-2", ID: "svc.1"}: 0,
			{Namespace: "rg-3", ID: "svc.1"}: 2,
			{Namespace: "rg-1", ID: "other"}: 95,
		}))
	})

	Context("matching service PVCs", func() {
		It("limits the Prometheus namespace selector to unique literal requested namespaces", func() {
			var query string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query().Get("query")
				_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
			}))
			defer server.Close()
			patterns := map[client.ServiceLocation]string{
				{Namespace: "rg.1", ID: "first"}:  `data-cluster-nodes-[0-9]+`,
				{Namespace: "rg.1", ID: "second"}: `data-other-nodes-[0-9]+`,
				{Namespace: "rg-2", ID: "third"}:  `data-cluster-nodes-[0-9]+`,
			}

			_, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), patterns)

			Expect(err).NotTo(HaveOccurred())
			selector := regexp.MustCompile(`namespace=~("(?:\\.|[^"\\])*")`)
			match := selector.FindStringSubmatch(query)
			Expect(match).To(HaveLen(2))
			namespacePattern, err := strconv.Unquote(match[1])
			Expect(err).NotTo(HaveOccurred())
			Expect(namespacePattern).To(Equal(`rg-2|rg\.1`))
			matches := regexp.MustCompile(`\A(?:` + namespacePattern + `)\z`)
			Expect(matches.MatchString("rg.1")).To(BeTrue())
			Expect(matches.MatchString("rg-2")).To(BeTrue())
			Expect(matches.MatchString("rgX1")).To(BeFalse())
			Expect(matches.MatchString("rg-3")).To(BeFalse())
			Expect(matches.MatchString("")).To(BeFalse())
			Expect(query).To(ContainSubstring(`persistentvolumeclaim=~`))
		})

		It("discovers all matching ClickHouse and OpenSearch replicas by namespace and service", func() {
			var query string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query().Get("query")
				_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
						{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svc.1-main-0-0-0"},"value":[1,"1572864"]},
						{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svc.1-main-0-19-0"},"value":[1,"5242880"]},
						{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-chi-svcX1-main-0-0-0"},"value":[1,"99999999"]},
						{"metric":{"namespace":"rg-2","persistentvolumeclaim":"data-os-cluster-a-nodes-0"},"value":[1,"1048576"]},
						{"metric":{"namespace":"rg-2","persistentvolumeclaim":"data-os-cluster-a-nodes-12"},"value":[1,"3145728"]},
						{"metric":{"namespace":"rg-2","persistentvolumeclaim":"data-os-cluster-a-nodes-12-extra"},"value":[1,"99999999"]},
						{"metric":{"namespace":"rg-3","persistentvolumeclaim":"data-os-cluster-a-nodes-1"},"value":[1,"2097152"]},
						{"metric":{"namespace":"rg-4","persistentvolumeclaim":"data-os-cluster-a-nodes-2"},"value":[1,"99999999"]}
					]}}`)
			}))
			defer server.Close()
			patterns := map[client.ServiceLocation]string{
				{Namespace: "rg-1", ID: "svc.1"}: `data-chi-` + regexp.QuoteMeta("svc.1") + `-main-0-[0-9]+-0`,
				{Namespace: "rg-2", ID: "os-id"}: `data-` + regexp.QuoteMeta("os-cluster-a") + `-nodes-[0-9]+`,
				{Namespace: "rg-3", ID: "os-id"}: `data-` + regexp.QuoteMeta("os-cluster-a") + `-nodes-[0-9]+`,
			}

			used, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), patterns)

			Expect(err).NotTo(HaveOccurred())
			Expect(used).To(Equal(map[client.ServiceLocation]float64{
				{Namespace: "rg-1", ID: "svc.1"}: 5,
				{Namespace: "rg-2", ID: "os-id"}: 3,
				{Namespace: "rg-3", ID: "os-id"}: 2,
			}))
			start := strings.Index(query, "persistentvolumeclaim=~")
			Expect(start).To(BeNumerically(">=", 0))
			literal := strings.TrimSuffix(strings.TrimPrefix(query[start:], "persistentvolumeclaim=~"), `})`)
			combined, err := strconv.Unquote(literal)
			Expect(err).NotTo(HaveOccurred())
			re, err := regexp.Compile(`\A(?:` + combined + `)\z`)
			Expect(err).NotTo(HaveOccurred())
			Expect(re.MatchString("data-chi-svc.1-main-0-19-0")).To(BeTrue())
			Expect(re.MatchString("data-chi-svcX1-main-0-19-0")).To(BeFalse())
			Expect(re.MatchString("data-os-cluster-a-nodes-12")).To(BeTrue())
			Expect(re.MatchString("data-os-cluster-a-nodes-12-extra")).To(BeFalse())
		})

		It("omits ambiguous samples while returning unambiguous partial results and errors", func() {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
						{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-a-0"},"value":[1,"1048576"]},
						{"metric":{"namespace":"rg-1","persistentvolumeclaim":"data-a-1"},"value":[1,"5242880"]},
						{"metric":{"namespace":"rg-2","persistentvolumeclaim":"data-a-1"},"value":[1,"2097152"]},
						{"metric":{"persistentvolumeclaim":"data-a-0"},"value":[1,"1048576"]}
					]}}`)
			}))
			defer server.Close()
			used, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), map[client.ServiceLocation]string{
				{Namespace: "rg-1", ID: "a"}: `data-a-[0-9]+`,
				{Namespace: "rg-1", ID: "b"}: `data-a-1`,
				{Namespace: "rg-2", ID: "c"}: `data-a-1`,
			})

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("matches multiple services"))
			Expect(err.Error()).To(ContainSubstring("invalid storage sample"))
			Expect(used).To(Equal(map[client.ServiceLocation]float64{
				{Namespace: "rg-1", ID: "a"}: 1,
				{Namespace: "rg-2", ID: "c"}: 2,
			}))
		})

		It("rejects invalid expressions and service locations before querying", func() {
			for _, patterns := range []map[client.ServiceLocation]string{
				{{Namespace: "rg-1", ID: "id"}: `[`},
				{{Namespace: "rg-1", ID: "id"}: ``},
				{{Namespace: "rg-1"}: `data-.+`},
				{{ID: "id"}: `data-.+`},
			} {
				_, err := client.NewPrometheusClient("http://example.test").StorageUsedMiBMatching(context.Background(), patterns)
				Expect(err).To(HaveOccurred())
			}
		})

		It("skips requests with an empty URL or no patterns", func() {
			used, err := client.NewPrometheusClient("").StorageUsedMiBMatching(context.Background(), map[client.ServiceLocation]string{{}: "["})
			Expect(err).NotTo(HaveOccurred())
			Expect(used).To(BeNil())
			used, err = client.NewPrometheusClient("not a URL").StorageUsedMiBMatching(context.Background(), nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(used).To(BeNil())
		})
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

		used, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), map[client.ServiceLocation]string{
			{Namespace: "rg-1", ID: "good"}: "data-good",
			{Namespace: "rg-1", ID: "bad"}:  "data-bad",
		})

		Expect(err).To(HaveOccurred())
		Expect(used).To(Equal(map[client.ServiceLocation]float64{{Namespace: "rg-1", ID: "good"}: 1}))
	})

	It("returns an empty result for a successful empty vector", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
		}))
		defer server.Close()

		used, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), utilizationPVCs)

		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(BeEmpty())
	})

	It("rejects an invalid URL", func() {
		_, err := client.NewPrometheusClient("not a URL").StorageUsedMiBMatching(context.Background(), utilizationPVCs)
		Expect(err).To(HaveOccurred())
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
			_, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), utilizationPVCs)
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

		_, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(ctx, utilizationPVCs)

		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue(), strings.TrimSpace(fmt.Sprint(err)))
	})

	It("bounds a slow Prometheus query to two seconds", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		start := time.Now()

		_, err := client.NewPrometheusClient(server.URL).StorageUsedMiBMatching(context.Background(), utilizationPVCs)

		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
		Expect(time.Since(start)).To(BeNumerically("<", 3*time.Second))
	})
})
