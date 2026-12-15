package handler

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/entities/settings"
)

func TestUpdateServerSettingsMergesAndPreservesOmittedFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)

	initial := settings.NewDefaultServerSettings()
	initial.ServerName = "Alpha"
	initial.About = "Original"
	initial.StartRoomID = "R_START"
	initial.MutedHealthRuleIDs = []string{"rule.a", "rule.b"}
	initial.MaxDungeonInstances = 7
	initial.MaxDungeonPlayersPerInstance = 3
	initial.DungeonInstanceTTLMinutes = 45
	if err := facade.ServerSettingsService().Update(initial); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	h := &ServerSettingsHandler{Service: facade.ServerSettingsService()}
	rec := performHandlerRequest(http.MethodPut, "/api/settings", map[string]any{
		"serverName":       "Renamed",
		"guestsAllowed":    false,
		"maxGuestAccounts": 5,
	}, nil, nil, h.UpdateServerSettings)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	got, err := facade.ServerSettingsService().Get()
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if got.ServerName != "Renamed" {
		t.Fatalf("serverName not updated: %q", got.ServerName)
	}
	if got.About != "Original" {
		t.Fatalf("about was wiped: %q", got.About)
	}
	if got.StartRoomID != "R_START" {
		t.Fatalf("startRoomID was wiped: %q", got.StartRoomID)
	}
	if len(got.MutedHealthRuleIDs) != 2 || got.MutedHealthRuleIDs[0] != "rule.a" {
		t.Fatalf("mutedHealthRuleIDs was wiped: %#v", got.MutedHealthRuleIDs)
	}
	if got.MaxDungeonInstances != 7 || got.MaxDungeonPlayersPerInstance != 3 || got.DungeonInstanceTTLMinutes != 45 {
		t.Fatalf("dungeon caps were wiped: instances=%d players=%d ttl=%d", got.MaxDungeonInstances, got.MaxDungeonPlayersPerInstance, got.DungeonInstanceTTLMinutes)
	}
	if got.GuestsAllowed != false || got.MaxGuestAccounts != 5 {
		t.Fatalf("guest fields not updated: allowed=%v max=%d", got.GuestsAllowed, got.MaxGuestAccounts)
	}
}

func TestUpdateServerSettingsAllowsExplicitZeroValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)

	initial := settings.NewDefaultServerSettings()
	initial.MaxDungeonInstances = 8
	initial.MaxDungeonPlayersPerInstance = 4
	initial.GuestsAllowed = true
	initial.MaxGuestAccounts = 20
	if err := facade.ServerSettingsService().Update(initial); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	h := &ServerSettingsHandler{Service: facade.ServerSettingsService()}
	rec := performHandlerRequest(http.MethodPut, "/api/settings", map[string]any{
		"guestsAllowed":                false,
		"maxGuestAccounts":             0,
		"maxDungeonInstances":          0,
		"maxDungeonPlayersPerInstance": 0,
	}, nil, nil, h.UpdateServerSettings)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	got, err := facade.ServerSettingsService().Get()
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if got.GuestsAllowed != false || got.MaxGuestAccounts != 0 {
		t.Fatalf("explicit zero guest values not preserved: allowed=%v max=%d", got.GuestsAllowed, got.MaxGuestAccounts)
	}
	if got.MaxDungeonInstances != 0 || got.MaxDungeonPlayersPerInstance != 0 {
		t.Fatalf("explicit zero dungeon caps not preserved: instances=%d players=%d", got.MaxDungeonInstances, got.MaxDungeonPlayersPerInstance)
	}
}

func TestUpdateServerSettingsRejectsInvalidBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	facade := testFacade(t)
	h := &ServerSettingsHandler{Service: facade.ServerSettingsService()}

	rec := performHandlerRequest(http.MethodPut, "/api/settings", "{", nil, nil, h.UpdateServerSettings)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}
