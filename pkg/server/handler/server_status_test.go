package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/worldindex"
)

func TestServerMetricsReturnsSafeRuntimeCounters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	h := &ServerStatusHandler{
		Facade:       facade,
		GuestService: facade.GuestService(),
		AuditService: facade.AuditService(),
	}

	rec := performHandlerRequest(http.MethodGet, "/api/admin/server/metrics", nil, nil, nil, h.Metrics)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	decodeJSONBody(t, rec, &body)
	if body["status"] != "ok" {
		t.Fatalf("unexpected status: %v", body["status"])
	}
	for _, key := range []string{"uptimeSeconds", "goVersion", "numCPU", "goroutines", "memAllocBytes", "memSysBytes", "worldIndexLoads", "live"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("missing metric %q in %v", key, body)
		}
	}
	live, ok := body["live"].(map[string]any)
	if !ok {
		t.Fatalf("live is not an object: %v", body["live"])
	}
	if _, ok := live["activeGuests"]; !ok {
		t.Fatalf("missing activeGuests in %v", live)
	}
}

func TestReloadWorldRequiresConfirm(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	h := &ServerStatusHandler{Facade: facade, AuditService: facade.AuditService()}

	rec := performHandlerRequest(http.MethodPost, "/api/admin/server/reload-world", gin.H{}, nil, nil, h.ReloadWorld)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestReloadWorldRebuildsIndexAndAudits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	room := &rooms.Room{
		Entity: &entities.Entity{ID: "R_METRICS"},
		Name:   "Server Metrics Hall",
	}
	if _, err := facade.RoomsService().Store(room); err != nil {
		t.Fatalf("store room: %v", err)
	}

	h := &ServerStatusHandler{Facade: facade, AuditService: facade.AuditService()}
	before := worldindex.Live.Loads()
	admin := testUser("admin-1", "auth0|admin-1", entities.RoleAdmin)
	rec := performHandlerRequest(http.MethodPost, "/api/admin/server/reload-world", gin.H{
		"confirm": true,
	}, admin, nil, h.ReloadWorld)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	decodeJSONBody(t, rec, &body)
	if body["status"] != "reloaded" {
		t.Fatalf("unexpected status: %v", body["status"])
	}
	if worldindex.Live.Loads() != before+1 {
		t.Fatalf("expected index reload %d -> %d, got %d", before, before+1, worldindex.Live.Loads())
	}
	counts, ok := body["counts"].(map[string]any)
	if !ok || counts["rooms"].(float64) < 1 {
		t.Fatalf("expected at least one room in snapshot, got %v", body["counts"])
	}

	rows, err := facade.AuditService().List("world-index", "live", 10)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if len(rows) == 0 || rows[0].Action != "reload-world" || rows[0].Source != "ops" {
		t.Fatalf("expected reload-world ops audit row, got %#v", rows)
	}
}

func decodeJSONBody(t *testing.T, rec *httptest.ResponseRecorder, out any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("decode body %s: %v", rec.Body.String(), err)
	}
}
