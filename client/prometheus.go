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
	// StorageUsedMiB queries kubelet volume usage and returns the fullest matching
	// PVC with an available sample for each service, rounded to whole MiB. pvcs
	// maps each service to the full names of its PVCs in the service's namespace.
	// A PVC must not belong to multiple services. An empty URL or no PVCs disables
	// the query. Missing and invalid samples are omitted, so the maximum may not
	// include every PVC; errors can accompany partial results and should be logged
	// without failing status.
	StorageUsedMiB(ctx context.Context, pvcs map[ServiceLocation][]string) (map[ServiceLocation]float64, error)
}

type prometheusClient struct {
	url string
}

// NewPrometheusClient creates a client for the given Prometheus URL. An empty
// URL disables utilization reporting.
func NewPrometheusClient(prometheusURL string) PrometheusClient {
	return &prometheusClient{url: prometheusURL}
}

func (c *prometheusClient) StorageUsedMiB(ctx context.Context, pvcs map[ServiceLocation][]string) (map[ServiceLocation]float64, error) {
	if c.url == "" || len(pvcs) == 0 {
		return nil, nil
	}
	type pvcLocation struct {
		namespace string
		name      string
	}
	owners := make(map[pvcLocation]ServiceLocation)
	names := make(map[string]struct{})
	for service, pvcNames := range pvcs {
		if service.Namespace == "" || service.ID == "" {
			return nil, errors.New("service namespace and ID must not be empty")
		}
		for _, name := range pvcNames {
			if name == "" {
				return nil, errors.New("PVC name must not be empty")
			}
			key := pvcLocation{namespace: service.Namespace, name: name}
			if owner, ok := owners[key]; ok && owner != service {
				return nil, fmt.Errorf("PVC %q in namespace %q belongs to multiple services", name, service.Namespace)
			}
			owners[key] = service
			names[name] = struct{}{}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	escapedNames := make([]string, 0, len(names))
	for name := range names {
		escapedNames = append(escapedNames, regexp.QuoteMeta(name))
	}
	sort.Strings(escapedNames)
	pattern := strings.Join(escapedNames, "|")

	u, err := url.Parse(c.url)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid Prometheus URL %q", c.url)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/query"
	u.RawPath = ""
	query := `max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_used_bytes{persistentvolumeclaim=~` +
		strconv.Quote(pattern) + `})`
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
		if _, ok := names[pvc]; !ok {
			continue
		}
		if namespace == "" {
			sampleErrors = append(sampleErrors, fmt.Errorf("invalid storage sample for PVC %q", pvc))
			continue
		}
		key, ok := owners[pvcLocation{namespace: namespace, name: pvc}]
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
