package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/audit"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/repository"
	"github.com/talesmud/talesmud/pkg/service"
)

func TestImportRecordsAuditWithCountsAndBasicAuthActor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	spy := &recordingAuditService{}

	// Seed some pre-existing data so "before" counts are non-zero.
	if _, err := facade.RoomsService().Store(&rooms.Room{Entity: &entities.Entity{ID: "room-old"}, Name: "Old Room"}); err != nil {
		t.Fatalf("seed room: %v", err)
	}
	if _, err := facade.UsersService().Create(testUser("user-old", "auth0|old", "player")); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	h := &ExportHandler{
		RoomsService:      facade.RoomsService(),
		CharactersService: facade.CharactersService(),
		UserService:       facade.UsersService(),
		ItemsService:      facade.ItemsService(),
		ScriptService:     facade.ScriptsService(),
		NPCsService:       facade.NPCsService(),
		DialogsService:    facade.DialogsService(),
		PartiesService:    facade.PartiesService(),
		AuditService:      spy,
	}

	body := `{"rooms":[{"id":"room-1","name":"Imported","detail":"","exits":[],"actions":[]}],"characters":[],"users":[],"items":[],"scripts":[],"npcs":[],"dialogs":[],"parties":[]}`
	rec := performHandlerRequest(http.MethodPost, "/admin/import", body, nil, nil, func(c *gin.Context) {
		c.Set("user", "backup-admin")
		h.Import(c)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if len(spy.records) != 1 {
		t.Fatalf("expected 1 audit record, got %d", len(spy.records))
	}
	entry := spy.records[0]
	if entry.Actor != (service.AuditActor{Name: "backup-admin"}) {
		t.Fatalf("unexpected actor: %+v", entry.Actor)
	}
	if entry.Action != "import" || entry.EntityType != "world-data" || entry.EntityID != "all" {
		t.Fatalf("unexpected audit record: %+v", entry)
	}
	if entry.Source != audit.SourceOps {
		t.Fatalf("expected ops source, got %q", entry.Source)
	}
	if entry.Undoable {
		t.Fatalf("import audit must not be undoable")
	}
	if entry.Summary == "" {
		t.Fatal("expected summary")
	}

	var before map[string]int
	if err := json.Unmarshal(entry.Before, &before); err != nil {
		t.Fatalf("decode before: %v raw=%s", err, entry.Before)
	}
	var after map[string]int
	if err := json.Unmarshal(entry.After, &after); err != nil {
		t.Fatalf("decode after: %v raw=%s", err, entry.After)
	}
	// Before counts reflect seeded state.
	if before["rooms"] != 1 || before["users"] != 1 {
		t.Fatalf("unexpected before counts: %#v", before)
	}
	// After counts reflect imported payload.
	if after["rooms"] != 1 {
		t.Fatalf("expected 1 room after import, got %#v", after)
	}
	if after["users"] != 0 || after["characters"] != 0 || after["items"] != 0 {
		t.Fatalf("unexpected after counts: %#v", after)
	}
	// Ensure only expected keys are present.
	expectedKeys := map[string]bool{"rooms": true, "characters": true, "users": true, "items": true, "scripts": true, "npcs": true, "dialogs": true, "parties": true}
	if len(before) != len(expectedKeys) || len(after) != len(expectedKeys) {
		t.Fatalf("expected only count keys, got before=%v after=%v", before, after)
	}
	for k := range expectedKeys {
		if _, ok := before[k]; !ok {
			t.Fatalf("before missing key %s: %v", k, before)
		}
		if _, ok := after[k]; !ok {
			t.Fatalf("after missing key %s: %v", k, after)
		}
	}

	// No PII / secrets in the audit payload.
	payload, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"auth0|", "passwordHash", "email", "bannedEmail", "sessionVersion", "refid", "token"} {
		if strings.Contains(strings.ToLower(string(payload)), strings.ToLower(secret)) {
			t.Fatalf("audit payload leaked %q: %s", secret, payload)
		}
	}
}

func TestImportInvalidJSONDoesNotRecordAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	spy := &recordingAuditService{}
	h := &ExportHandler{
		RoomsService:      facade.RoomsService(),
		CharactersService: facade.CharactersService(),
		UserService:       facade.UsersService(),
		ItemsService:      facade.ItemsService(),
		ScriptService:     facade.ScriptsService(),
		NPCsService:       facade.NPCsService(),
		DialogsService:    facade.DialogsService(),
		PartiesService:    facade.PartiesService(),
		AuditService:      spy,
	}

	rec := performHandlerRequest(http.MethodPost, "/admin/import", "{", nil, nil, func(c *gin.Context) {
		c.Set("user", "backup-admin")
		h.Import(c)
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
	if len(spy.records) != 0 {
		t.Fatalf("invalid import must not be audited, got %+v", spy.records)
	}
}

func TestImportAuditFailureDoesNotBreakResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	spy := &recordingAuditService{err: errSentinel("audit down")}
	h := &ExportHandler{
		RoomsService:      facade.RoomsService(),
		CharactersService: facade.CharactersService(),
		UserService:       facade.UsersService(),
		ItemsService:      facade.ItemsService(),
		ScriptService:     facade.ScriptsService(),
		NPCsService:       facade.NPCsService(),
		DialogsService:    facade.DialogsService(),
		PartiesService:    facade.PartiesService(),
		AuditService:      spy,
	}

	body := `{"rooms":[],"characters":[],"users":[],"items":[],"scripts":[],"npcs":[],"dialogs":[],"parties":[]}`
	rec := performHandlerRequest(http.MethodPost, "/admin/import", body, nil, nil, func(c *gin.Context) {
		c.Set("user", "backup-admin")
		h.Import(c)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 despite audit failure, got %d body=%s", rec.Code, rec.Body.String())
	}
	if spy.calls != 1 {
		t.Fatalf("expected audit record attempt, got %d calls", spy.calls)
	}
	// Response should not leak audit error.
	if strings.Contains(rec.Body.String(), "audit down") {
		t.Fatalf("response leaked audit error: %s", rec.Body.String())
	}
}

func TestImportAuditUsesAdminFallbackActor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	spy := &recordingAuditService{}
	h := &ExportHandler{
		RoomsService:      facade.RoomsService(),
		CharactersService: facade.CharactersService(),
		UserService:       facade.UsersService(),
		ItemsService:      facade.ItemsService(),
		ScriptService:     facade.ScriptsService(),
		NPCsService:       facade.NPCsService(),
		DialogsService:    facade.DialogsService(),
		PartiesService:    facade.PartiesService(),
		AuditService:      spy,
	}

	body := `{"rooms":[],"characters":[],"users":[],"items":[],"scripts":[],"npcs":[],"dialogs":[],"parties":[]}`
	rec := performHandlerRequest(http.MethodPost, "/admin/import", body, nil, nil, h.Import)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if len(spy.records) != 1 {
		t.Fatalf("expected 1 audit record, got %d", len(spy.records))
	}
	if spy.records[0].Actor.Name != "admin" {
		t.Fatalf("expected fallback actor admin, got %+v", spy.records[0].Actor)
	}
}

type errSentinel string

func (e errSentinel) Error() string { return string(e) }

// compile-time check that we did not accidentally import repository only for side effects in tests.
var _ = repository.ItemsQuery{}
