package handler

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	e "github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/exporter"
	"github.com/talesmud/talesmud/pkg/repository"
	"github.com/talesmud/talesmud/pkg/service"
)

// ExportHandler ...
type ExportHandler struct {
	RoomsService      service.RoomsService
	CharactersService service.CharactersService
	UserService       service.UsersService
	ItemsService      service.ItemsService
	ScriptService     service.ScriptsService
	NPCsService       service.NPCsService
	DialogsService    service.DialogsService
	PartiesService    service.PartiesService
	AuditService      service.AuditService
}

// Export Exports all data structures as JSON
func (handler *ExportHandler) Export(c *gin.Context) {

	d := exporter.Data{}

	d.Rooms, _ = handler.RoomsService.FindAll()
	d.Characters, _ = handler.CharactersService.FindAll()
	if c.Query("includeUsers") == "1" {
		if users, err := handler.UserService.FindAll(); err == nil {
			redacted := make([]*e.User, 0, len(users))
			for _, user := range users {
				redacted = append(redacted, user.RedactedCopy())
			}
			d.Users = redacted
		}
	}
	d.Items, _ = handler.ItemsService.FindAll(repository.ItemsQuery{}) // Gets all items (templates + instances)
	d.Scripts, _ = handler.ScriptService.FindAll()
	d.NPCs, _ = handler.NPCsService.FindAll()
	d.Dialogs, _ = handler.DialogsService.FindAll()
	d.Parties, _ = handler.PartiesService.FindAll()

	c.IndentedJSON(http.StatusOK, d)
}

// Import Imports all data structures
func (handler *ExportHandler) Import(c *gin.Context) {

	var data exporter.Data
	if err := c.ShouldBindJSON(&data); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	before := handler.importCounts()

	// drop all collections before importing
	handler.RoomsService.Drop()
	handler.CharactersService.Drop()
	handler.UserService.Drop()
	handler.ItemsService.Drop()
	handler.ScriptService.Drop()
	handler.NPCsService.Drop()
	handler.DialogsService.Drop()
	handler.PartiesService.Drop()

	for _, room := range data.Rooms {
		handler.RoomsService.Import(room)
	}

	for _, character := range data.Characters {
		handler.CharactersService.Import(character)
	}

	for _, user := range data.Users {
		handler.UserService.Import(user)
	}

	for _, item := range data.Items {
		handler.ItemsService.Import(item)
	}

	for _, script := range data.Scripts {
		handler.ScriptService.Import(script)
	}
	for _, npc := range data.NPCs {
		handler.NPCsService.Import(npc)
	}
	for _, dialog := range data.Dialogs {
		handler.DialogsService.Import(dialog)
	}
	for _, party := range data.Parties {
		handler.PartiesService.Store(party)
	}

	handler.recordImportAudit(c, before)

	c.JSON(http.StatusOK, gin.H{"status": "Import successful"})
}

func (handler *ExportHandler) recordImportAudit(c *gin.Context, before map[string]int) {
	if handler.AuditService == nil {
		return
	}

	actorName := c.GetString("user")
	if actorName == "" {
		actorName = "admin"
	}

	after := handler.importCounts()
	beforeRaw, err := json.Marshal(before)
	if err != nil {
		log.WithError(err).Error("admin import audit: marshal before counts failed")
		return
	}
	afterRaw, err := json.Marshal(after)
	if err != nil {
		log.WithError(err).Error("admin import audit: marshal after counts failed")
		return
	}

	if _, err := handler.AuditService.Record(service.AuditRecord{
		Actor:      service.AuditActor{Name: actorName},
		Action:     "import",
		EntityType: "world-data",
		EntityID:   "all",
		Source:     audit.SourceOps,
		Undoable:   false,
		Summary:    "import world data",
		Before:     beforeRaw,
		After:      afterRaw,
	}); err != nil {
		log.WithError(err).WithFields(log.Fields{
			"action":     "import",
			"entityType": "world-data",
			"entityID":   "all",
		}).Error("admin import audit record failed")
	}
}

// importCounts returns non-sensitive entity counts for audit snapshots.
// It must never include emails, hashes, tokens, or other PII.
func (handler *ExportHandler) importCounts() map[string]int {
	counts := map[string]int{
		"rooms":      0,
		"characters": 0,
		"users":      0,
		"items":      0,
		"scripts":    0,
		"npcs":       0,
		"dialogs":    0,
		"parties":    0,
	}
	if handler.RoomsService != nil {
		if v, err := handler.RoomsService.FindAll(); err == nil {
			counts["rooms"] = len(v)
		}
	}
	if handler.CharactersService != nil {
		if v, err := handler.CharactersService.FindAll(); err == nil {
			counts["characters"] = len(v)
		}
	}
	if handler.UserService != nil {
		if v, err := handler.UserService.FindAll(); err == nil {
			counts["users"] = len(v)
		}
	}
	if handler.ItemsService != nil {
		if v, err := handler.ItemsService.FindAll(repository.ItemsQuery{}); err == nil {
			counts["items"] = len(v)
		}
	}
	if handler.ScriptService != nil {
		if v, err := handler.ScriptService.FindAll(); err == nil {
			counts["scripts"] = len(v)
		}
	}
	if handler.NPCsService != nil {
		if v, err := handler.NPCsService.FindAll(); err == nil {
			counts["npcs"] = len(v)
		}
	}
	if handler.DialogsService != nil {
		if v, err := handler.DialogsService.FindAll(); err == nil {
			counts["dialogs"] = len(v)
		}
	}
	if handler.PartiesService != nil {
		if v, err := handler.PartiesService.FindAll(); err == nil {
			counts["parties"] = len(v)
		}
	}
	return counts
}
