// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/codesphere-cloud/managed-services-lib/model"
)

const prometheusQueryTimeout = 2 * time.Second

// ServiceLocation identifies a service within a Kubernetes namespace.
type ServiceLocation struct {
	Namespace string
	ID        model.ServiceID
}

// PrometheusClient reads storage utilization from Prometheus.
type PrometheusClient interface {
	// StorageUsedMiBMatching discovers PVCs using a full-name RE2 expression for
	// each service and returns the fullest available sample rounded to MiB.
	// An empty URL or no patterns disables the query. Missing and invalid
	// samples are omitted, so the maximum may not include every PVC. Errors can
	// accompany partial results and should be logged without failing status.
	// A sample matching multiple services in its namespace is omitted and
	// reported as an error. Escape literal names embedded in expressions.
	StorageUsedMiBMatching(ctx context.Context, patterns map[ServiceLocation]string) (map[ServiceLocation]float64, error)
}

type prometheusClient struct {
	url string
}

// NewPrometheusClient creates a client for the given Prometheus URL. An empty
// URL disables utilization reporting.
func NewPrometheusClient(prometheusURL string) PrometheusClient {
	return &prometheusClient{url: prometheusURL}
}

func (c *prometheusClient) StorageUsedMiBMatching(ctx context.Context, patterns map[ServiceLocation]string) (map[ServiceLocation]float64, error) {
	if c.url == "" || len(patterns) == 0 {
		return nil, nil
	}
	type matcher struct {
		service ServiceLocation
		pattern *regexp.Regexp
	}
	matchers := make([]matcher, 0, len(patterns))
	queryPatterns := make([]string, 0, len(patterns))
	namespaces := make(map[string]struct{}, len(patterns))
	for service, pattern := range patterns {
		if service.Namespace == "" || service.ID == "" {
			return nil, errors.New("service namespace and ID must not be empty")
		}
		if pattern == "" {
			return nil, errors.New("PVC pattern must not be empty")
		}
		re, err := regexp.Compile(`\A(?:` + pattern + `)\z`)
		if err != nil {
			return nil, fmt.Errorf("invalid PVC pattern for service %q in namespace %q: %w", service.ID, service.Namespace, err)
		}
		matchers = append(matchers, matcher{service: service, pattern: re})
		queryPatterns = append(queryPatterns, "(?:"+pattern+")")
		namespaces[service.Namespace] = struct{}{}
	}
	sort.Strings(queryPatterns)
	return c.queryStorageUsedMiB(ctx, strings.Join(queryPatterns, "|"), namespaces, func(namespace, pvc string) (ServiceLocation, bool, error) {
		var service ServiceLocation
		found := false
		for _, matcher := range matchers {
			if (namespace == "" || matcher.service.Namespace == namespace) && matcher.pattern.MatchString(pvc) {
				if namespace == "" {
					return ServiceLocation{}, false, fmt.Errorf("invalid storage sample for PVC %q", pvc)
				}
				if found && service != matcher.service {
					return ServiceLocation{}, false, fmt.Errorf("PVC %q in namespace %q matches multiple services", pvc, namespace)
				}
				service = matcher.service
				found = true
			}
		}
		return service, found, nil
	})
}

func (c *prometheusClient) queryStorageUsedMiB(ctx context.Context, pattern string, namespaces map[string]struct{}, owner func(string, string) (ServiceLocation, bool, error)) (map[ServiceLocation]float64, error) {
	u, err := url.Parse(c.url)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid Prometheus URL")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/query"
	u.RawPath = ""
	namespacePatterns := make([]string, 0, len(namespaces))
	for namespace := range namespaces {
		namespacePatterns = append(namespacePatterns, regexp.QuoteMeta(namespace))
	}
	sort.Strings(namespacePatterns)
	query := `max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_used_bytes{namespace=~` +
		strconv.Quote(strings.Join(namespacePatterns, "|")) + `,persistentvolumeclaim=~` + strconv.Quote(pattern) + `})`
	params := url.Values{}
	params.Set("query", query)
	u.RawQuery = params.Encode()

	ctx, cancel := context.WithTimeout(ctx, prometheusQueryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("creating Prometheus request: %w", err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("querying Prometheus: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 512))
		if readErr != nil {
			return nil, fmt.Errorf("reading Prometheus error response: %w", readErr)
		}
		return nil, fmt.Errorf("prometheus answered %d: %s", res.StatusCode, body)
	}
	var response struct {
		Status    string `json:"status"`
		ErrorType string `json:"errorType"`
		Error     string `json:"error"`
		Data      struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("decoding Prometheus response: %w", err)
	}
	if response.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed (%s): %s", response.ErrorType, response.Error)
	}
	if response.Data.ResultType != "vector" || response.Data.Result == nil {
		return nil, errors.New("prometheus response does not contain a result vector")
	}
	used := make(map[ServiceLocation]float64)
	var sampleErrors []error
	for _, sample := range response.Data.Result {
		pvc := sample.Metric["persistentvolumeclaim"]
		namespace := sample.Metric["namespace"]
		key, ok, err := owner(namespace, pvc)
		if err != nil {
			sampleErrors = append(sampleErrors, err)
			continue
		}
		if !ok {
			continue
		}
		if len(sample.Value) != 2 {
			sampleErrors = append(sampleErrors, fmt.Errorf("invalid storage sample for PVC %q", pvc))
			continue
		}
		var value string
		if err := json.Unmarshal(sample.Value[1], &value); err != nil {
			sampleErrors = append(sampleErrors, fmt.Errorf("invalid storage sample for PVC %q: %w", pvc, err))
			continue
		}
		bytes, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(bytes) || math.IsInf(bytes, 0) || bytes < 0 {
			sampleErrors = append(sampleErrors, fmt.Errorf("invalid storage value for PVC %q: %q", pvc, value))
			continue
		}
		mib := math.Round(bytes / (1 << 20))
		if previous, ok := used[key]; !ok || mib > previous {
			used[key] = mib
		}
	}
	return used, errors.Join(sampleErrors...)
}
