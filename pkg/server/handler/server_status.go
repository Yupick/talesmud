package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/mudserver/game"
	"github.com/talesmud/talesmud/pkg/service"
	"github.com/talesmud/talesmud/pkg/worldindex"
)

var serverStartedAt = time.Now()

// ServerStatusHandler serves read-only runtime metrics and the audited
// world-index reload for server admins. It never exposes env vars or secrets.
type ServerStatusHandler struct {
	Facade       service.Facade
	Game         *game.Game
	GuestService service.GuestService
	AuditService service.AuditService
}

// Metrics returns safe runtime counters for the admin Server view.
func (h *ServerStatusHandler) Metrics(c *gin.Context) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	live := gin.H{"available": false}
	if h != nil && h.Game != nil {
		counts := gin.H{
			"onlineCharacters": 0,
			"liveNPCs":         0,
			"liveInstances":    0,
		}
		callErr := h.Game.Call(func() {
			if chars, err := h.Game.LiveCharacters(game.LiveQuery{OnlineOnly: true}); err == nil {
				counts["onlineCharacters"] = len(chars)
			}
			if npcs, err := h.Game.LiveNPCs("", ""); err == nil {
				counts["liveNPCs"] = len(npcs)
			}
			if instances, err := h.Game.LiveInstances(); err == nil {
				counts["liveInstances"] = len(instances)
			}
		})
		if callErr == nil {
			live["available"] = true
			for k, v := range counts {
				live[k] = v
			}
		}
	}
	if h != nil && h.GuestService != nil {
		live["activeGuests"] = h.GuestService.CountActiveGuests()
	}

	c.JSON(http.StatusOK, gin.H{
		"status":          "ok",
		"uptimeSeconds":   int64(time.Since(serverStartedAt).Seconds()),
		"goVersion":       runtime.Version(),
		"numCPU":          runtime.NumCPU(),
		"goroutines":      runtime.NumGoroutine(),
		"memAllocBytes":   mem.Alloc,
		"memSysBytes":     mem.Sys,
		"worldIndexLoads": worldindex.Live.Loads(),
		"live":            live,
	})
}

// ReloadWorld rebuilds the cached creator world/reference index from the
// current stored content and records an audit entry. It does not reimport
// content packs or restart the process. Requires confirm:true.
func (h *ServerStatusHandler) ReloadWorld(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil || len(body) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON"})
		return
	}
	var probe struct {
		Confirm bool `json:"confirm"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON"})
		return
	}
	if !probe.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"error": "confirm:true is required"})
		return
	}
	if h == nil || h.Facade == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "world index is not available"})
		return
	}

	worldindex.Live.Invalidate()
	ix, err := loadWorldIndex(h.Facade)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	snap := ix.Snapshot()
	counts := gin.H{
		"rooms":              len(snap.Rooms),
		"npcs":               len(snap.NPCs),
		"items":              len(snap.Items),
		"lootTables":         len(snap.LootTables),
		"spawners":           len(snap.Spawners),
		"dialogs":            len(snap.Dialogs),
		"quests":             len(snap.Quests),
		"scripts":            len(snap.Scripts),
		"skills":             len(snap.Skills),
		"characterTemplates": len(snap.CharacterTemplates),
		"classes":            len(snap.Classes),
	}
	after, _ := json.Marshal(counts)

	var auditID string
	if h.AuditService != nil {
		entry, err := h.AuditService.Record(service.AuditRecord{
			Actor:      actorFrom(c),
			Action:     "reload-world",
			EntityType: "world-index",
			EntityID:   "live",
			After:      after,
			Source:     audit.SourceOps,
			Summary:    "reload world index",
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "the operation succeeded but the audit log failed"})
			return
		}
		auditID = entry.ID
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "reloaded",
		"loads":   worldindex.Live.Loads(),
		"counts":  counts,
		"auditId": auditID,
		"summary": "World index rebuilt from current stored content.",
		"note":    "This does not restart the server or reimport content packs.",
	})
}
