// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

// serviceFields are the service-level fields the contract defines on create and
// update payloads, as opposed to the provider's own sections. On update the ID
// comes from the path instead.
type serviceFields struct {
	ID              model.ServiceID `json:"id" binding:"required"`
	Name            *string         `json:"name"`
	TeamID          int             `json:"teamId" binding:"gt=0"`
	CustomSubdomain *string         `json:"customSubdomain"`
	Version         *string         `json:"version"` // a key of the provider's versions; the provider validates it
}

// updateFields are the service-level fields on an update payload. Pause is a
// contract field rather than a provider one, so the library decodes it here and
// passes it to Update; providers don't declare it in their own UpdateParams.
type updateFields struct {
	serviceFields
	Pause   *bool                 `json:"pause"`
	Backups *model.ServiceBackups `json:"backups,omitempty"`
}

// createBody is the create payload: the service fields plus the provider's own
// sections.
type createBody[PlanParams, Config, Secrets any] struct {
	serviceFields
	Plan        model.PlanSpec[PlanParams] `json:"plan"`
	Config      Config                     `json:"config"`
	Secrets     Secrets                    `json:"secrets"`
	RecoverFrom *model.RecoverFrom         `json:"recoverFrom,omitempty"`

	ConfidentialWorkloadID *string `json:"confidentialWorkloadId" binding:"omitnil,uuid"`
	VHSMAddress            *string `json:"vhsmAddress" binding:"omitnil,url,excluded_without=ConfidentialWorkloadID"`
}

type serviceFieldsBackup struct {
	MsID   model.ServiceID `json:"msId" binding:"required"`
	MsName *string         `json:"msName"`
	TeamID int             `json:"teamId" binding:"gt=0"`
}

// backupBody is the backup payload; the backup ID comes from the path.
type backupBody struct {
	serviceFieldsBackup
	Config        model.BackupStoreConfig  `json:"config"`
	Secrets       model.BackupStoreSecrets `json:"secrets"`
	RetentionDays *int                     `json:"retentionDays,omitempty"`

	ConfidentialWorkloadID *string `json:"confidentialWorkloadId" binding:"omitnil,uuid"`
	VHSMAddress            *string `json:"vhsmAddress" binding:"omitnil,url,excluded_without=ConfidentialWorkloadID"`
}

// RegisterRoutes mounts the provider's routes on group: the CRUD routes, the
// backup routes if p implements provider.Backups, and the maintenance route if
// it implements provider.Maintenance. Errors go to HandleError with mappers.
func RegisterRoutes[PlanParams, Config, Secrets, Details, UpdateParams any](
	group *gin.RouterGroup,
	p provider.Provider[PlanParams, Config, Secrets, Details, UpdateParams],
	mappers ...ErrorMapper,
) {
	fail := func(c *gin.Context, err error) { HandleError(c, err, mappers...) }
	registerCRUDRoutes(group, p, fail)
	if b, ok := any(p).(provider.Backups); ok {
		registerBackupRoutes(group, b, fail)
	}
	if m, ok := any(p).(provider.Maintenance); ok {
		registerMaintenanceRoutes(group, m, fail)
	}
}

func registerCRUDRoutes[PlanParams, Config, Secrets, Details, UpdateParams any](
	group *gin.RouterGroup,
	p provider.Provider[PlanParams, Config, Secrets, Details, UpdateParams],
	fail func(*gin.Context, error),
) {
	// GET / - List all service IDs or get detailed status
	group.GET("", func(c *gin.Context) {
		ids := c.QueryArray("id")
		if len(ids) == 0 {
			// List mode - return all service IDs
			serviceIDs, err := p.List(c.Request.Context())
			if err != nil {
				fail(c, err)
				return
			}
			c.JSON(http.StatusOK, serviceIDs)
			return
		}

		// Detail mode - return status for specified IDs
		// Services that don't exist are simply omitted from the result
		modelIDs := make([]model.ServiceID, len(ids))
		for i, id := range ids {
			modelIDs[i] = model.ServiceID(id)
		}
		status, err := p.GetStatus(c.Request.Context(), modelIDs)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, status)
	})

	// POST / - Create a new service
	group.POST("", func(c *gin.Context) {
		var body createBody[PlanParams, Config, Secrets]
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		service := model.ServiceInfo{
			ID:      body.ID,
			Name:    body.Name,
			TeamID:  body.TeamID,
			Version: body.Version,
		}

		if err := p.Create(c.Request.Context(), provider.CreateRequest[PlanParams, Config, Secrets]{
			ServiceInfo:     service,
			CustomSubdomain: body.CustomSubdomain,
			Plan:            body.Plan.Parameters,
			Config:          body.Config,
			Secrets:         body.Secrets,
			RecoverFrom:     body.RecoverFrom,

			ConfidentialWorkloadID: body.ConfidentialWorkloadID,
			VHSMAddress:            body.VHSMAddress,
		}); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusCreated)
	})

	// PATCH /:id - Update an existing service
	group.PATCH("/:id", func(c *gin.Context) {
		var fields updateFields
		if err := c.ShouldBindBodyWithJSON(&fields); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		var args UpdateParams
		if err := c.ShouldBindBodyWithJSON(&args); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		id := model.ServiceID(c.Param("id"))
		if fields.ID != id {
			c.JSON(http.StatusBadRequest, gin.H{"error": "id in body must match path"})
			return
		}

		service := model.ServiceInfo{
			ID:      id,
			Name:    fields.Name,
			TeamID:  fields.TeamID,
			Version: fields.Version,
		}

		if err := p.Update(c.Request.Context(), provider.UpdateRequest[UpdateParams]{
			ServiceInfo:     service,
			CustomSubdomain: fields.CustomSubdomain,
			Pause:           fields.Pause,
			Backups:         fields.Backups,
			Params:          args,
		}); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	// DELETE /:id - Delete a service
	group.DELETE("/:id", func(c *gin.Context) {
		id := model.ServiceID(c.Param("id"))
		if err := p.Delete(c.Request.Context(), id); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func registerBackupRoutes(group *gin.RouterGroup, b provider.Backups, fail func(*gin.Context, error)) {
	// PUT /backups/:id - Take a backup
	group.PUT("/backups/:id", func(c *gin.Context) {
		req, err := parseBackup(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := b.TakeBackup(c.Request.Context(), req); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusAccepted)
	})

	// POST /backups/:id/status - Get backup status
	group.POST("/backups/:id/status", func(c *gin.Context) {
		req, err := parseBackup(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		status, err := b.GetBackupStatus(c.Request.Context(), req)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, status)
	})

	// DELETE /backups/:id - Delete a backup
	group.DELETE("/backups/:id", func(c *gin.Context) {
		req, err := parseBackup(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := b.DeleteBackup(c.Request.Context(), req); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusAccepted)
	})
}

func registerMaintenanceRoutes(group *gin.RouterGroup, m provider.Maintenance, fail func(*gin.Context, error)) {
	// POST /:id/maintenance - Apply the pending maintenance
	group.POST("/:id/maintenance", func(c *gin.Context) {
		if err := m.ApplyMaintenance(c.Request.Context(), model.ServiceID(c.Param("id"))); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusAccepted)
	})
}

func parseBackup(c *gin.Context) (provider.BackupRequest, error) {
	var body backupBody
	if err := c.ShouldBindJSON(&body); err != nil {
		return provider.BackupRequest{}, err
	}

	serviceInfo := model.ServiceInfoBackup{
		MsID:   body.MsID,
		MsName: body.MsName,
		TeamID: body.TeamID,
	}

	return provider.BackupRequest{
		ServiceInfoBackup: serviceInfo,
		BackupID:          model.BackupId(c.Param("id")),
		Config:            body.Config,
		Secrets:           body.Secrets,
		RetentionDays:     body.RetentionDays,

		ConfidentialWorkloadID: body.ConfidentialWorkloadID,
		VHSMAddress:            body.VHSMAddress,
	}, nil
}

// HandleError answers the provider errors with their own message, since
// providers craft safe, user-facing text. Any other error is answered by the
// first of mappers that maps it, else with a generic 500, so backend internals
// don't leak. RegisterRoutes calls it for every route; call it from routes of
// your own.
func HandleError(c *gin.Context, err error, mappers ...ErrorMapper) {
	switch {
	case errors.Is(err, provider.ErrServiceNotFound):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrBackupNotFound):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrInvalidArgument):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrServiceNotHealthy):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrNamespaceNotFound):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrConflict):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrServiceUnavailable):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	case errors.Is(err, provider.ErrNotImplemented):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusNotImplemented, gin.H{"error": err.Error()})
	case errors.Is(err, client.ErrResourceNotFound):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusNotFound, gin.H{"error": "resource not found"})
	case errors.Is(err, client.ErrResourceConflict):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusConflict, gin.H{"error": "resource already exists"})
	case errors.Is(err, client.ErrResourceInvalid):
		slog.Warn("client error", "error", err)
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "resource invalid"})
	case errors.Is(err, client.ErrKubernetesRequestFailed):
		slog.Error("upstream error", "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "upstream service error"})
	default:
		_ = c.Error(err)
		status, message := mapError(err, mappers)
		c.JSON(status, gin.H{"error": message})
	}
}

// ErrorMapper picks the response for an error HandleError does not know, such
// as one from a backend's client. ok is false to leave err to the next mapper.
type ErrorMapper func(err error) (status int, message string, ok bool)

func mapError(err error, mappers []ErrorMapper) (status int, message string) {
	for _, m := range mappers {
		status, message, ok := m(err)
		if !ok {
			continue
		}
		if status >= http.StatusInternalServerError {
			slog.Error("upstream error", "error", err)
		} else {
			slog.Warn("client error", "error", err)
		}
		return status, message
	}
	slog.Error("internal error", "error", err)
	return http.StatusInternalServerError, "internal server error"
}
