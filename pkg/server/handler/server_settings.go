package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	"github.com/talesmud/talesmud/pkg/entities/settings"
	"github.com/talesmud/talesmud/pkg/ruleset"
	"github.com/talesmud/talesmud/pkg/service"
)

// ServerSettingsHandler handles server settings HTTP requests.
type ServerSettingsHandler struct {
	Service service.ServerSettingsService
}

// GetServerSettings returns the full server settings (protected).
func (h *ServerSettingsHandler) GetServerSettings(c *gin.Context) {
	result, err := h.Service.Get()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

// UpdateServerSettings updates server settings (protected).
//
// The payload is merged over the stored settings so omitted fields keep their
// current values. This prevents partial/older clients from accidentally wiping
// fields they do not manage (start room, muted health rules, dungeon caps).
// Fields explicitly present in JSON are updated, including intentional zero
// values.
func (h *ServerSettingsHandler) UpdateServerSettings(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if len(body) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is required"})
		return
	}

	var patch map[string]json.RawMessage
	if err := json.Unmarshal(body, &patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(patch) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is required"})
		return
	}

	current, err := h.Service.Get()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	base, err := json.Marshal(current)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var mergedMap map[string]json.RawMessage
	if err := json.Unmarshal(base, &mergedMap); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for k, v := range patch {
		mergedMap[k] = v
	}
	mergedJSON, err := json.Marshal(mergedMap)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var s settings.ServerSettings
	if err := json.Unmarshal(mergedJSON, &s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	log.Info("Updating server settings")

	if err := service.ValidateServerSettings(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Service.Update(&s); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "updated settings"})
}

// GetServerInfo returns minimal public server info (no auth required).
func (h *ServerSettingsHandler) GetServerInfo(c *gin.Context) {
	result, err := h.Service.Get()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	host := os.Getenv("ADMIN_ENV_HOST")
	if host == "" && c.Request != nil {
		host = c.Request.Host
	}
	c.JSON(http.StatusOK, gin.H{
		"serverName":   result.ServerName,
		"envLabel":     os.Getenv("ADMIN_ENV_LABEL"),
		"host":         host,
		"defaultTheme": ruleset.DefaultTheme(),
	})
}
