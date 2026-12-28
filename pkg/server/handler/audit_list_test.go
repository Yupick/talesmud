package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/service"
)

func seedAuditEntry(t *testing.T, svc service.AuditService, in service.AuditRecord) *audit.Entry {
	t.Helper()
	entry, err := svc.Record(in)
	if err != nil {
		t.Fatalf("seed audit entry: %v", err)
	}
	return entry
}

func TestListAuditFiltersOpsRowsForNonAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	svc := facade.AuditService()

	creatorEntry := seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{UserID: "u-creator", Name: "Creator"},
		Action:     "update",
		EntityType: "rooms",
		EntityID:   "room-1",
		Source:     audit.SourceCreator,
		Summary:    "update rooms room-1",
	})
	opsEntry := seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{UserID: "admin-1", Name: "Admin"},
		Action:     "import",
		EntityType: "world-data",
		EntityID:   "all",
		Source:     audit.SourceOps,
		Summary:    "import world data",
		After:      json.RawMessage(`{"rooms":1,"users":2}`),
	})

	creatorUser := testUser("creator-user", "auth0|creator-user", entities.RoleCreator)
	rec := performHandlerRequest(http.MethodGet, "/api/audit", nil, creatorUser, nil, ListAudit(svc))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row for creator, got %d: %s", len(rows), rec.Body.String())
	}
	if rows[0]["id"] != creatorEntry.ID {
		t.Fatalf("expected creator row %s, got %v", creatorEntry.ID, rows[0]["id"])
	}
	if rows[0]["source"] != audit.SourceCreator {
		t.Fatalf("expected source creator, got %v", rows[0]["source"])
	}
	// Ensure the ops row is not present.
	for _, row := range rows {
		if row["id"] == opsEntry.ID {
			t.Fatalf("ops row leaked to creator: %s", rec.Body.String())
		}
	}
}

func TestListAuditReturnsAllRowsForAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	svc := facade.AuditService()

	creatorEntry := seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{UserID: "u-creator", Name: "Creator"},
		Action:     "update",
		EntityType: "rooms",
		EntityID:   "room-1",
		Source:     audit.SourceCreator,
		Summary:    "update rooms room-1",
	})
	opsEntry := seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{UserID: "admin-1", Name: "Admin"},
		Action:     "import",
		EntityType: "world-data",
		EntityID:   "all",
		Source:     audit.SourceOps,
		Summary:    "import world data",
	})

	admin := testUser("admin-user", "auth0|admin-user", entities.RoleAdmin)
	rec := performHandlerRequest(http.MethodGet, "/api/audit", nil, admin, nil, ListAudit(svc))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows for admin, got %d: %s", len(rows), rec.Body.String())
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if id, _ := row["id"].(string); id != "" {
			seen[id] = true
		}
	}
	if !seen[creatorEntry.ID] || !seen[opsEntry.ID] {
		t.Fatalf("expected both rows, got ids=%v body=%s", seen, rec.Body.String())
	}
}

func TestListAuditPreservesFiltersForNonAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	svc := facade.AuditService()

	seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{Name: "Creator"},
		Action:     "update",
		EntityType: "rooms",
		EntityID:   "room-1",
		Source:     audit.SourceCreator,
	})
	match := seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{Name: "Creator"},
		Action:     "update",
		EntityType: "items",
		EntityID:   "item-42",
		Source:     audit.SourceCreator,
	})
	seedAuditEntry(t, svc, service.AuditRecord{
		Actor:      service.AuditActor{Name: "Admin"},
		Action:     "ban",
		EntityType: "items",
		EntityID:   "item-42",
		Source:     audit.SourceOps,
	})

	creatorUser := testUser("creator-user", "auth0|creator-user", entities.RoleCreator)
	rec := performHandlerRequest(http.MethodGet, "/api/audit?entityType=items&entityId=item-42&limit=10", nil, creatorUser, nil, ListAudit(svc))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(rows) != 1 || rows[0]["id"] != match.ID {
		t.Fatalf("expected only matching creator row %s, got %s", match.ID, rec.Body.String())
	}
}
