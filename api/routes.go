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

// RegisterRoutes registers CRUD routes for a managed service provider on the given router group.
func RegisterRoutes[PlanParams, Config, Secrets, Details, UpdateParams any](
	group *gin.RouterGroup,
	p provider.Provider[PlanParams, Config, Secrets, Details, UpdateParams],
) {
	// GET / - List all service IDs or get detailed status
	group.GET("", func(c *gin.Context) {
		ids := c.QueryArray("id")
		if len(ids) == 0 {
			// List mode - return all service IDs
			serviceIDs, err := p.List(c.Request.Context())
			if err != nil {
				HandleError(c, err)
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
			HandleError(c, err)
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
			HandleError(c, err)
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
			HandleError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	// DELETE /:id - Delete a service
	group.DELETE("/:id", func(c *gin.Context) {
		id := model.ServiceID(c.Param("id"))
		if err := p.Delete(c.Request.Context(), id); err != nil {
			HandleError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

// RegisterBackupRoutes mounts backup endpoints.
func RegisterBackupRoutes(
	group *gin.RouterGroup,
	b provider.Backups,
) {
	// PUT /backups/:id - Take a backup
	group.PUT("/backups/:id", func(c *gin.Context) {
		req, err := parseBackup(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := b.TakeBackup(c.Request.Context(), req); err != nil {
			HandleError(c, err)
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
			HandleError(c, err)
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
			HandleError(c, err)
			return
		}
		c.Status(http.StatusAccepted)
	})
}

// RegisterMaintenanceRoutes mounts the maintenance endpoint.
func RegisterMaintenanceRoutes(
	group *gin.RouterGroup,
	m provider.Maintenance,
) {
	// POST /:id/maintenance - Apply the pending maintenance
	group.POST("/:id/maintenance", func(c *gin.Context) {
		if err := m.ApplyMaintenance(c.Request.Context(), model.ServiceID(c.Param("id"))); err != nil {
			HandleError(c, err)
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

// HandleError handles provider errors and returns appropriate HTTP responses.
// Domain errors (from providers) pass through their message since providers
// craft safe, user-facing text. Infrastructure errors use generic messages
// to avoid leaking Kubernetes internals.
func HandleError(c *gin.Context, err error) {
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
		slog.Error("internal error", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
	}
}
