// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"

	"github.com/codesphere-cloud/managed-services-lib/api"
	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/client/mocks"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

type (
	fakeParams struct {
		Storage int `json:"storage"`
	}

	fakeConfig struct {
		Version string `json:"version"`
	}

	fakeSecrets struct {
		Password string `json:"password"`
	}

	fakeDetails struct {
		Hostname string `json:"hostname"`
		Ready    bool   `json:"ready"`
	}

	fakeUpdate struct {
		Plan *struct {
			Parameters fakeParams `json:"parameters"`
		} `json:"plan"`
		Config *fakeConfig `json:"config"`
	}
)

type (
	createCall = provider.CreateRequest[fakeParams, fakeConfig, fakeSecrets]
	updateCall = provider.UpdateRequest[fakeUpdate]
	backupCall = provider.BackupRequest
)

type fakeProvider struct {
	created  []createCall
	updated  []updateCall
	deleted  []model.ServiceID
	backedUp []backupCall
	// maintained records the ApplyMaintenance calls, which fail with maintenanceErr
	maintained     []model.ServiceID
	maintenanceErr error
	status         map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]
	statusFunc     func(context.Context, []model.ServiceID) (map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails], error)
}

func (f *fakeProvider) Create(_ context.Context, req createCall) error {
	f.created = append(f.created, req)
	return nil
}

func (f *fakeProvider) List(_ context.Context) ([]model.ServiceID, error) {
	return []model.ServiceID{"svc-1", "svc-2"}, nil
}

func (f *fakeProvider) GetStatus(ctx context.Context, ids []model.ServiceID) (map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails], error) {
	if f.statusFunc != nil {
		return f.statusFunc(ctx, ids)
	}
	return f.status, nil
}

func (f *fakeProvider) Update(_ context.Context, req updateCall) error {
	f.updated = append(f.updated, req)
	return nil
}

func (f *fakeProvider) Delete(_ context.Context, id model.ServiceID) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeProvider) TakeBackup(_ context.Context, req backupCall) error {
	f.backedUp = append(f.backedUp, req)
	return nil
}

func (f *fakeProvider) GetBackupStatus(_ context.Context, _ backupCall) (model.BackupStatus, error) {
	return model.BackupStatus{Exists: true}, nil
}

func (f *fakeProvider) DeleteBackup(_ context.Context, _ backupCall) error {
	return nil
}

func (f *fakeProvider) ApplyMaintenance(_ context.Context, id model.ServiceID) error {
	f.maintained = append(f.maintained, id)
	return f.maintenanceErr
}

const backupStoreJSON = `"config": {"type": "s3", "endpointUrl": "https://s3.example.com", "bucket": "b", "accessKeyId": "k"}, "secrets": {"secretKey": "s"}`

var backupStoreConfig = model.BackupStoreConfig{Type: "s3", EndpointURL: "https://s3.example.com", Bucket: "b", AccessKeyID: "k"}

// crudOnly hides the optional capabilities of the provider it wraps.
type crudOnly struct {
	provider.Provider[fakeParams, fakeConfig, fakeSecrets, fakeDetails, fakeUpdate]
}

var _ = Describe("Routes", func() {
	var (
		p      *fakeProvider
		router *gin.Engine
	)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		var req *http.Request
		if body == "" {
			req = httptest.NewRequest(method, path, nil)
		} else {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	BeforeEach(func() {
		gin.SetMode(gin.TestMode)
		p = &fakeProvider{}
		router = gin.New()
		api.RegisterRoutes(router.Group("/api/v1/fake"), p)
	})

	Describe("POST /", func() {
		const body = `{
			"id": "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
			"name": "my-service",
			"teamId": 7,
			"customSubdomain": "my-db",
			"plan": {"parameters": {"storage": 1000}},
			"config": {"version": "14.2"},
			"secrets": {"password": "super-secret-password"}
		}`

		It("passes each service-level field as its own argument", func() {
			w := do(http.MethodPost, "/api/v1/fake", body)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created).To(HaveLen(1))
			Expect(p.created[0].ID).To(Equal(model.ServiceID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11")))
			Expect(p.created[0].TeamID).To(Equal(7))
			Expect(p.created[0].CustomSubdomain).To(HaveValue(Equal("my-db")))
			Expect(p.created[0].Name).To(HaveValue(Equal("my-service")))
		})

		It("leaves name nil when it is not sent", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7}`)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created).To(HaveLen(1))
			Expect(p.created[0].Name).To(BeNil())
		})

		It("unwraps plan.parameters into the provider's params type", func() {
			do(http.MethodPost, "/api/v1/fake", body)

			Expect(p.created[0].Plan).To(Equal(fakeParams{Storage: 1000}))
		})

		It("decodes the provider's own config and secrets sections", func() {
			do(http.MethodPost, "/api/v1/fake", body)

			Expect(p.created[0].Config).To(Equal(fakeConfig{Version: "14.2"}))
			Expect(p.created[0].Secrets).To(Equal(fakeSecrets{Password: "super-secret-password"}))
		})

		It("decodes the top-level version apart from the provider's config", func() {
			do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7, "version": "1.0.0", "config": {"version": "14.2"}}`)
			do(http.MethodPost, "/api/v1/fake", body)

			Expect(p.created[0].Version).To(HaveValue(Equal("1.0.0")))
			Expect(p.created[0].Config).To(Equal(fakeConfig{Version: "14.2"}))
			Expect(p.created[1].Version).To(BeNil())
		})

		It("rejects a malformed body", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"plan": "not-an-object"}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.created).To(BeEmpty())
		})

		It("rejects a body without an id", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"teamId": 7}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.created).To(BeEmpty())
		})

		It("rejects a body without a teamId", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1"}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.created).To(BeEmpty())
		})

		It("decodes recoverFrom into the backup store contract", func() {
			w := do(http.MethodPost, "/api/v1/fake",
				`{"id": "svc-1", "teamId": 7, "recoverFrom": {"id": "backup-1", `+backupStoreJSON+`}}`)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created[0].RecoverFrom).To(HaveValue(Equal(model.RecoverFrom{
				ID:      "backup-1",
				Config:  backupStoreConfig,
				Secrets: model.BackupStoreSecrets{SecretKey: "s"},
			})))
		})

		It("decodes a point-in-time recoverFrom", func() {
			w := do(http.MethodPost, "/api/v1/fake",
				`{"id": "svc-1", "teamId": 7, "recoverFrom": {"msId": "svc-0", "time": "2026-04-01T15:00:00.000Z", `+backupStoreJSON+`}}`)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created[0].RecoverFrom).To(HaveValue(Equal(model.RecoverFrom{
				MsID:    "svc-0",
				Time:    new(time.Date(2026, 4, 1, 15, 0, 0, 0, time.UTC)),
				Config:  backupStoreConfig,
				Secrets: model.BackupStoreSecrets{SecretKey: "s"},
			})))
		})

		DescribeTable("rejects a recoverFrom that is neither a backup nor a point in time",
			func(ref string) {
				w := do(http.MethodPost, "/api/v1/fake",
					`{"id": "svc-1", "teamId": 7, "recoverFrom": {`+ref+backupStoreJSON+`}}`)

				Expect(w.Code).To(Equal(http.StatusBadRequest))
				Expect(p.created).To(BeEmpty())
			},
			Entry("neither", ``),
			Entry("both", `"id": "backup-1", "msId": "svc-0", "time": "2026-04-01T15:00:00Z", `),
			Entry("msId without time", `"msId": "svc-0", `),
			Entry("time without msId", `"id": "backup-1", "time": "2026-04-01T15:00:00Z", `),
		)

		DescribeTable("rejects a recoverFrom without config or secrets",
			func(rf string) {
				w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7, "recoverFrom": `+rf+`}`)

				Expect(w.Code).To(Equal(http.StatusBadRequest))
				Expect(p.created).To(BeEmpty())
			},
			Entry("no config", `{"id": "backup-1", "secrets": {"secretKey": "s"}}`),
			Entry("no secrets", `{"id": "backup-1", "config": {"type": "s3", "endpointUrl": "https://s3.example.com", "bucket": "b", "accessKeyId": "k"}}`),
		)

		It("decodes the confidential workload and its vHSM", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7,
				"confidentialWorkloadId": "00000000-0000-4000-8000-000000000001", "vhsmAddress": "https://vhsm.example.com"}`)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created[0].ConfidentialWorkloadID).To(HaveValue(Equal("00000000-0000-4000-8000-000000000001")))
			Expect(p.created[0].VHSMAddress).To(HaveValue(Equal("https://vhsm.example.com")))
		})

		It("accepts a confidential workload without a vHSM address", func() {
			w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7, "confidentialWorkloadId": "00000000-0000-4000-8000-000000000001"}`)

			Expect(w.Code).To(Equal(http.StatusCreated))
			Expect(p.created[0].VHSMAddress).To(BeNil())
		})

		It("leaves a service that is not confidential without workload or vHSM", func() {
			do(http.MethodPost, "/api/v1/fake", body)

			Expect(p.created[0].ConfidentialWorkloadID).To(BeNil())
			Expect(p.created[0].VHSMAddress).To(BeNil())
		})

		DescribeTable("rejects an invalid confidential workload",
			func(fields string) {
				w := do(http.MethodPost, "/api/v1/fake", `{"id": "svc-1", "teamId": 7, `+fields+`}`)

				Expect(w.Code).To(Equal(http.StatusBadRequest))
				Expect(p.created).To(BeEmpty())
			},
			Entry("workload ID not a UUID", `"confidentialWorkloadId": "not-a-uuid"`),
			Entry("empty workload ID", `"confidentialWorkloadId": ""`),
			Entry("vHSM address not a URL", `"confidentialWorkloadId": "00000000-0000-4000-8000-000000000001", "vhsmAddress": "not a url"`),
			Entry("relative vHSM address", `"confidentialWorkloadId": "00000000-0000-4000-8000-000000000001", "vhsmAddress": "/vhsm"`),
			Entry("vHSM address without a workload", `"vhsmAddress": "https://vhsm.example.com"`),
		)

		It("rejects a recoverFrom with an invalid backup store", func() {
			w := do(http.MethodPost, "/api/v1/fake",
				`{"id": "svc-1", "teamId": 7, "recoverFrom": {"id": "backup-1", "config": {"type": "s3"}}}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.created).To(BeEmpty())
		})
	})

	Describe("PATCH /:id", func() {
		It("takes the ID from the path and decodes the service fields alongside the partial payload", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1",
				`{"id": "svc-1", "name": "my-service", "teamId": 7, "customSubdomain": "my-db", "plan": {"parameters": {"storage": 2000}}}`)

			Expect(w.Code).To(Equal(http.StatusNoContent))
			Expect(p.updated).To(HaveLen(1))
			Expect(p.updated[0].ID).To(Equal(model.ServiceID("svc-1")))
			Expect(p.updated[0].TeamID).To(Equal(7))
			Expect(p.updated[0].CustomSubdomain).To(HaveValue(Equal("my-db")))
			Expect(p.updated[0].Name).To(HaveValue(Equal("my-service")))
			Expect(p.updated[0].Params.Plan).NotTo(BeNil())
			Expect(p.updated[0].Params.Plan.Parameters).To(Equal(fakeParams{Storage: 2000}))
		})

		It("leaves name nil when it is not sent", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7}`)

			Expect(w.Code).To(Equal(http.StatusNoContent))
			Expect(p.updated[0].Name).To(BeNil())
		})

		It("rejects a body whose id does not match the path", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-2", "teamId": 7}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.updated).To(BeEmpty())
		})

		It("rejects a body without a teamId", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1"}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.updated).To(BeEmpty())
		})

		It("decodes pause as a contract field", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "pause": true}`)

			Expect(w.Code).To(Equal(http.StatusNoContent))
			Expect(p.updated[0].Pause).To(HaveValue(BeTrue()))
		})

		It("distinguishes resuming from leaving pause alone", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "pause": false}`)
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7}`)

			Expect(p.updated).To(HaveLen(2))
			Expect(p.updated[0].Pause).To(HaveValue(BeFalse()))
			Expect(p.updated[1].Pause).To(BeNil())
		})

		It("distinguishes a version change from leaving the version alone", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "version": "1.1.0"}`)
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7}`)

			Expect(p.updated).To(HaveLen(2))
			Expect(p.updated[0].Version).To(HaveValue(Equal("1.1.0")))
			Expect(p.updated[1].Version).To(BeNil())
		})

		It("decodes backups.enabled=false as a contract field", func() {
			w := do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "backups": {"enabled": false}}`)

			Expect(w.Code).To(Equal(http.StatusNoContent))
			Expect(p.updated[0].Backups).NotTo(BeNil())
			Expect(p.updated[0].Backups.Enabled).To(HaveValue(BeFalse()))
		})

		It("decodes backups.enabled=true as a contract field", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "backups": {"enabled": true}}`)

			Expect(p.updated[0].Backups).NotTo(BeNil())
			Expect(p.updated[0].Backups.Enabled).To(HaveValue(BeTrue()))
		})

		It("distinguishes disabling backups from leaving them alone", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "backups": {"enabled": false}}`)
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7}`)

			Expect(p.updated).To(HaveLen(2))
			Expect(p.updated[0].Backups).To(HaveField("Enabled", HaveValue(BeFalse())))
			Expect(p.updated[1].Backups).To(BeNil())
		})

		It("leaves backups.enabled nil when the backups section is empty", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "backups": {}}`)

			Expect(p.updated[0].Backups).NotTo(BeNil())
			Expect(p.updated[0].Backups.Enabled).To(BeNil())
		})

		It("ignores a top-level enabled that is not nested under backups", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1", `{"id": "svc-1", "teamId": 7, "enabled": false}`)

			Expect(p.updated[0].Backups).To(BeNil())
		})

		It("leaves sections the request omits unset", func() {
			do(http.MethodPatch, "/api/v1/fake/svc-1",
				`{"id": "svc-1", "teamId": 7, "customSubdomain": "my-db", "plan": {"parameters": {"storage": 2000}}}`)

			Expect(p.updated[0].Params.Config).To(BeNil())
		})
	})

	Describe("GET /", func() {
		It("lists service IDs when no id is given", func() {
			w := do(http.MethodGet, "/api/v1/fake", "")

			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(w.Body.String()).To(Equal(`["svc-1","svc-2"]`))
		})

		It("exposes the wrapped plan parameters to the provider that built it", func() {
			status := provider.NewServiceStatus(
				fakeParams{Storage: 1000},
				fakeConfig{Version: "14.2"},
				fakeDetails{Ready: true},
				nil,
				nil,
				nil,
			)

			Expect(status.Plan.Parameters).To(Equal(fakeParams{Storage: 1000}))
		})

		It("re-wraps plan parameters in the status response", func() {
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": provider.NewServiceStatus(
					fakeParams{Storage: 1000},
					fakeConfig{Version: "14.2"},
					fakeDetails{Hostname: "10.0.0.5", Ready: true},
					nil,
					nil,
					nil,
				),
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

			Expect(w.Code).To(Equal(http.StatusOK))
			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(string(got["svc-1"]["plan"])).To(MatchJSON(`{"parameters":{"storage":1000}}`))
			Expect(string(got["svc-1"]["config"])).To(MatchJSON(`{"version":"14.2"}`))
			Expect(string(got["svc-1"]["details"])).To(MatchJSON(`{"hostname":"10.0.0.5","ready":true}`))
		})

		It("reports pause at the top level of the status response", func() {
			paused := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, new(true), nil, nil)
			running := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, new(false), nil, nil)
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": paused,
				"svc-2": running,
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1&id=svc-2", "")

			Expect(w.Code).To(Equal(http.StatusOK))
			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(string(got["svc-1"]["pause"])).To(Equal(`true`))
			Expect(string(got["svc-2"]["pause"])).To(Equal(`false`))
		})

		It("reports backups at the top level of the status response", func() {
			enabled := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil)
			enabled.Backups = &model.ServiceBackups{Enabled: new(true)}
			disabled := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil)
			disabled.Backups = &model.ServiceBackups{Enabled: new(false)}
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": enabled,
				"svc-2": disabled,
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1&id=svc-2", "")

			Expect(w.Code).To(Equal(http.StatusOK))
			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(string(got["svc-1"]["backups"])).To(MatchJSON(`{"enabled":true}`))
			Expect(string(got["svc-2"]["backups"])).To(MatchJSON(`{"enabled":false}`))
		})

		It("reports health and utilization in the status response", func() {
			status := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil,
				&model.Health{Status: model.HealthDegraded, Message: "1 of 3 replicas down"})
			status.Utilization = map[string]float64{"storage": 512}
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": status,
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(string(got["svc-1"]["conditions"])).To(MatchJSON(`{"health":{"status":"degraded","message":"1 of 3 replicas down"}}`))
			Expect(string(got["svc-1"]["utilization"])).To(MatchJSON(`{"storage":512}`))
		})

		It("reports Prometheus storage for existing services without adding missing ones", func() {
			prometheus := mocks.NewMockPrometheusClient(GinkgoT())
			prometheus.EXPECT().StorageUsedMiBMatching(mock.Anything, map[client.ServiceLocation]string{
				{Namespace: "rg-1", ID: "svc-1"}:   `data-svc-1-[0-9]+`,
				{Namespace: "rg-1", ID: "missing"}: `data-missing-[0-9]+`,
			}).Return(map[client.ServiceLocation]float64{
				{Namespace: "rg-1", ID: "svc-1"}:   5,
				{Namespace: "rg-1", ID: "missing"}: 1,
			}, nil).Once()
			p.statusFunc = func(ctx context.Context, ids []model.ServiceID) (map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails], error) {
				patterns := make(map[client.ServiceLocation]string, len(ids))
				for _, id := range ids {
					patterns[client.ServiceLocation{Namespace: "rg-1", ID: id}] = "data-" + regexp.QuoteMeta(string(id)) + "-[0-9]+"
				}
				used, err := prometheus.StorageUsedMiBMatching(ctx, patterns)
				Expect(err).NotTo(HaveOccurred())
				status := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil)
				if value, ok := used[client.ServiceLocation{Namespace: "rg-1", ID: "svc-1"}]; ok {
					status.Utilization = map[string]float64{"storage": value}
				}
				return map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{"svc-1": status}, nil
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1&id=missing", "")

			Expect(w.Code).To(Equal(http.StatusOK))
			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(got).To(HaveLen(1))
			Expect(string(got["svc-1"]["utilization"])).To(MatchJSON(`{"storage":5}`))
		})

		It("reports the version set by the provider at the top level of the status response", func() {
			status := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil)
			status.Version = "1.0.0"
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{"svc-1": status}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(string(got["svc-1"]["version"])).To(MatchJSON(`"1.0.0"`))
		})

		It("omits conditions and utilization when the provider does not set them", func() {
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil),
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(got["svc-1"]).NotTo(HaveKey("conditions"))
			Expect(got["svc-1"]).NotTo(HaveKey("utilization"))
			Expect(got["svc-1"]).NotTo(HaveKey("maintenance"))
			Expect(got["svc-1"]).NotTo(HaveKey("version"))
		})

		DescribeTable("reports the maintenance set by the provider in the status response",
			func(maintenance []model.MaintenanceItem, want string) {
				status := provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil)
				status.Maintenance = maintenance
				p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{"svc-1": status}

				w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

				var got map[string]map[string]json.RawMessage
				Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
				Expect(string(got["svc-1"]["maintenance"])).To(MatchJSON(want))
			},
			Entry("nothing pending", []model.MaintenanceItem{}, `[]`),
			Entry("pending items",
				[]model.MaintenanceItem{{Status: model.MaintenancePending, Description: "Nodes restart one at a time."}},
				`[{"status":"pending","description":"Nodes restart one at a time."}]`),
		)

		It("omits backups from the status response when the provider does not set them", func() {
			p.status = map[model.ServiceID]model.ServiceStatus[fakeParams, fakeConfig, fakeDetails]{
				"svc-1": provider.NewServiceStatus(fakeParams{}, fakeConfig{}, fakeDetails{}, nil, nil, nil),
			}

			w := do(http.MethodGet, "/api/v1/fake?id=svc-1", "")

			var got map[string]map[string]json.RawMessage
			Expect(json.Unmarshal(w.Body.Bytes(), &got)).To(Succeed())
			Expect(got["svc-1"]).NotTo(HaveKey("backups"))
		})
	})

	Describe("DELETE /:id", func() {
		It("passes the path ID through", func() {
			w := do(http.MethodDelete, "/api/v1/fake/svc-1", "")

			Expect(w.Code).To(Equal(http.StatusNoContent))
			Expect(p.deleted).To(Equal([]model.ServiceID{"svc-1"}))
		})
	})

	Describe("PUT /backups/:id", func() {
		It("takes the backup ID from the path and the service ID from msId", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"msId": "svc-1", "teamId": 7, `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusAccepted))
			Expect(p.backedUp).To(Equal([]backupCall{{
				ServiceInfoBackup: model.ServiceInfoBackup{MsID: "svc-1", TeamID: 7},
				BackupID:          "backup-1",
				Config:            backupStoreConfig,
				Secrets:           model.BackupStoreSecrets{SecretKey: "s"},
			}}))
		})

		It("passes the service name through", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"msId": "svc-1", "msName": "my db", "teamId": 7, `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusAccepted))
			Expect(p.backedUp).To(HaveLen(1))
			Expect(p.backedUp[0].MsName).To(HaveValue(Equal("my db")))
		})

		It("rejects a body without an msId", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"teamId": 7, `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.backedUp).To(BeEmpty())
		})

		It("rejects a body without a teamId", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"msId": "svc-1", `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.backedUp).To(BeEmpty())
		})

		It("decodes the confidential workload and its vHSM", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"msId": "svc-1", "teamId": 7, `+backupStoreJSON+`,
				"confidentialWorkloadId": "00000000-0000-4000-8000-000000000001", "vhsmAddress": "https://vhsm.example.com"}`)

			Expect(w.Code).To(Equal(http.StatusAccepted))
			Expect(p.backedUp[0].ConfidentialWorkloadID).To(HaveValue(Equal("00000000-0000-4000-8000-000000000001")))
			Expect(p.backedUp[0].VHSMAddress).To(HaveValue(Equal("https://vhsm.example.com")))
		})

		DescribeTable("rejects an invalid confidential workload",
			func(fields string) {
				w := do(http.MethodPut, "/api/v1/fake/backups/backup-1", `{"msId": "svc-1", "teamId": 7, `+backupStoreJSON+`, `+fields+`}`)

				Expect(w.Code).To(Equal(http.StatusBadRequest))
				Expect(p.backedUp).To(BeEmpty())
			},
			Entry("workload not a UUID", `"confidentialWorkloadId": "nope"`),
			Entry("vHSM without workload", `"vhsmAddress": "https://vhsm.example.com"`),
		)

		It("rejects an invalid backup store", func() {
			w := do(http.MethodPut, "/api/v1/fake/backups/backup-1",
				`{"msId": "svc-1", "teamId": 7, "config": {"type": "s3", "bucket": "b"}, "secrets": {"secretKey": "s"}}`)

			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(p.backedUp).To(BeEmpty())
		})
	})

	Describe("POST /backups/:id/status", func() {
		It("returns the backup status contract", func() {
			w := do(http.MethodPost, "/api/v1/fake/backups/backup-1/status", `{"msId": "svc-1", "teamId": 7, `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(w.Body.String()).To(MatchJSON(`{"exists":true}`))
		})
	})

	Describe("POST /:id/maintenance", func() {
		It("applies the maintenance of the service in the path and accepts", func() {
			w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

			Expect(w.Code).To(Equal(http.StatusAccepted))
			Expect(p.maintained).To(Equal([]model.ServiceID{"svc-1"}))
		})

		DescribeTable("maps the provider's error",
			func(err error, code int) {
				p.maintenanceErr = err

				w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

				Expect(w.Code).To(Equal(code))
			},
			Entry("unknown service", provider.ErrServiceNotFound, http.StatusNotFound),
			Entry("busy or changed service", fmt.Errorf("%w: backup running", provider.ErrConflict), http.StatusConflict),
			Entry("unhealthy service", fmt.Errorf("%w: red", provider.ErrServiceUnavailable), http.StatusServiceUnavailable),
			Entry("unknown error", errors.New("boom"), http.StatusInternalServerError),
		)

		Context("with error mappers", func() {
			var first, second error

			mapTo := func(target error, status int, message string) api.ErrorMapper {
				return func(err error) (int, string, bool) {
					if errors.Is(err, target) {
						return status, message, true
					}
					return 0, "", false
				}
			}

			BeforeEach(func() {
				first = errors.New("backend a")
				second = errors.New("backend b")
				router = gin.New()
				api.RegisterRoutes(router.Group("/api/v1/fake"), p,
					mapTo(second, http.StatusTooManyRequests, "slow down"),
					mapTo(first, http.StatusGone, "gone"),
					mapTo(first, http.StatusTeapot, "too late"),
				)
			})

			It("passes an error a mapper does not map on to the next one", func() {
				p.maintenanceErr = fmt.Errorf("apply: %w", second)

				w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

				Expect(w.Code).To(Equal(http.StatusTooManyRequests))
				Expect(w.Body.String()).To(MatchJSON(`{"error":"slow down"}`))
			})

			It("answers with the first mapper that maps the error", func() {
				p.maintenanceErr = fmt.Errorf("apply: %w", first)

				w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

				Expect(w.Code).To(Equal(http.StatusGone))
				Expect(w.Body.String()).To(MatchJSON(`{"error":"gone"}`))
			})

			It("answers 500 when no mapper maps the error", func() {
				p.maintenanceErr = errors.New("boom")

				w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

				Expect(w.Code).To(Equal(http.StatusInternalServerError))
				Expect(w.Body.String()).To(MatchJSON(`{"error":"internal server error"}`))
			})

			It("answers provider errors before any mapper sees them", func() {
				p.maintenanceErr = fmt.Errorf("%w: %w", provider.ErrConflict, first)

				w := do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "")

				Expect(w.Code).To(Equal(http.StatusConflict))
			})
		})

		It("keeps the backup routes reachable next to it", func() {
			w := do(http.MethodPost, "/api/v1/fake/backups/backup-1/status", `{"msId": "svc-1", "teamId": 7, `+backupStoreJSON+`}`)

			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(p.maintained).To(BeEmpty())
		})
	})

	Context("for a provider without backups or maintenance", func() {
		BeforeEach(func() {
			router = gin.New()
			api.RegisterRoutes(router.Group("/api/v1/fake"), crudOnly{p})
		})

		It("mounts the CRUD routes only", func() {
			Expect(do(http.MethodGet, "/api/v1/fake", "").Code).To(Equal(http.StatusOK))
			Expect(do(http.MethodPost, "/api/v1/fake/svc-1/maintenance", "").Code).To(Equal(http.StatusNotFound))
			Expect(do(http.MethodPost, "/api/v1/fake/backups/backup-1/status", `{}`).Code).To(Equal(http.StatusNotFound))
		})
	})
})
