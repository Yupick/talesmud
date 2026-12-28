package handler

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	e "github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/service"
)

// UserManagementHandler handles admin user management endpoints.
type UserManagementHandler struct {
	Service      service.UsersService
	AuditService service.AuditService
	// OnBan runs after a ban is stored. It closes live SSH sessions for that user id.
	OnBan func(userID string)
}

// userAuditSnapshot holds only non-sensitive fields for the audit log.
// It must never include email, password hash, tokens, refid, or other PII.
type userAuditSnapshot struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	IsBanned bool   `json:"isBanned"`
}

func userAuditSnapshotFromUser(user *e.User, userID string) json.RawMessage {
	if user == nil {
		return nil
	}
	raw, err := json.Marshal(userAuditSnapshot{
		ID:       userID,
		Role:     user.GetRole(),
		IsBanned: user.IsBanned,
	})
	if err != nil {
		return nil
	}
	return raw
}

func userAuditSnapshotFromService(svc service.UsersService, userID string) json.RawMessage {
	user, err := svc.FindByID(userID)
	if err != nil {
		return nil
	}
	return userAuditSnapshotFromUser(user, userID)
}

// recordAudit appends an ops audit row for a successful admin user mutation.
// A missing or failing audit service never changes the operation's response.
func (h *UserManagementHandler) recordAudit(c *gin.Context, action, userID string, before, after json.RawMessage) {
	if h.AuditService == nil {
		return
	}
	if _, err := h.AuditService.Record(service.AuditRecord{
		Actor:      actorFrom(c),
		Action:     action,
		EntityType: "users",
		EntityID:   userID,
		Before:     before,
		After:      after,
		Source:     audit.SourceOps,
		Summary:    action + " users " + userID,
	}); err != nil {
		log.WithError(err).WithFields(log.Fields{
			"action":     action,
			"entityType": "users",
			"entityID":   userID,
		}).Error("user management audit record failed")
	}
}

// GetAllUsers returns all users (admin only).
func (h *UserManagementHandler) GetAllUsers(c *gin.Context) {
	users, err := h.Service.FindAll()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load users"})
		return
	}
	out := make([]*e.User, 0, len(users))
	for _, user := range users {
		out = append(out, user.RedactedCopy())
	}
	c.JSON(http.StatusOK, out)
}

// roleRequest is the JSON body for role update requests.
type roleRequest struct {
	Role string `json:"role" binding:"required"`
}

// UpdateUserRole changes a user's role (admin only).
func (h *UserManagementHandler) UpdateUserRole(c *gin.Context) {
	userID := c.Param("id")

	var req roleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: role is required"})
		return
	}

	var before json.RawMessage
	if h.AuditService != nil {
		before = userAuditSnapshotFromService(h.Service, userID)
	}
	if err := h.Service.SetRole(userID, req.Role); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var after json.RawMessage
	if h.AuditService != nil {
		after = userAuditSnapshotFromService(h.Service, userID)
	}
	h.recordAudit(c, "update-role", userID, before, after)

	c.JSON(http.StatusOK, gin.H{"message": "Role updated"})
}

// BanUser bans a user by ID (admin only).
func (h *UserManagementHandler) BanUser(c *gin.Context) {
	userID := c.Param("id")

	if err := h.Service.BanUser(userID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.AuditService != nil {
		h.recordAudit(c, "ban", userID, nil, userAuditSnapshotFromService(h.Service, userID))
	}
	if h.OnBan != nil {
		h.OnBan(userID)
	}

	c.JSON(http.StatusOK, gin.H{"message": "User banned"})
}

// UnbanUser removes a ban from a user by ID (admin only).
func (h *UserManagementHandler) UnbanUser(c *gin.Context) {
	userID := c.Param("id")

	if err := h.Service.UnbanUser(userID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.AuditService != nil {
		h.recordAudit(c, "unban", userID, nil, userAuditSnapshotFromService(h.Service, userID))
	}

	c.JSON(http.StatusOK, gin.H{"message": "User unbanned"})
}

// DeleteUser permanently removes a user record (admin only).
func (h *UserManagementHandler) DeleteUser(c *gin.Context) {
	userID := c.Param("id")

	user, err := h.Service.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	if user.IsAdmin() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot delete the admin"})
		return
	}

	var before json.RawMessage
	if h.AuditService != nil {
		before = userAuditSnapshotFromUser(user, userID)
	}
	if err := h.Service.Delete(userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete user"})
		return
	}
	h.recordAudit(c, "delete", userID, before, nil)

	c.JSON(http.StatusOK, gin.H{"message": "User deleted"})
}
