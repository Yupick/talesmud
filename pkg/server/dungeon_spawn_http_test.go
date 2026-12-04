package server_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/db/sqlite"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/repository"
	"github.com/talesmud/talesmud/pkg/server"
	"github.com/talesmud/talesmud/pkg/server/handler"
	"github.com/talesmud/talesmud/pkg/service"
)

func newDungeonSpawnHTTP(t *testing.T, spawner func(*dungeons.DungeonDefinition) (*handler.DungeonSpawnResultDTO, error)) (*gin.Engine, *handler.DungeonsHandler, *dungeons.DungeonDefinition) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	client, err := sqlite.Open(filepath.Join(t.TempDir(), "dungeon-spawn.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	facade := service.NewFacade(repository.NewSQLiteFactory(client), nil)
	def, err := facade.DungeonsService().Create(&dungeons.DungeonDefinition{
		Name:       "Spawn Test",
		GridWidth:  2,
		GridHeight: 1,
		Definition: json.RawMessage(`{"grid":{"width":2,"height":1},"cells":[[{"type":"entrance"},{"type":"exit"}]]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &handler.DungeonsHandler{Service: facade.DungeonsService(), Spawner: spawner}

	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		role := c.GetHeader("X-Role")
		if role == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set("user", &entities.User{Entity: &entities.Entity{ID: "user-1"}, Role: role})
		c.Next()
	})
	creator := api.Group("")
	creator.Use(server.CreatorMiddleware())
	creator.POST("dungeons/:id/spawn", h.Spawn)
	return r, h, def
}

func TestDungeonSpawnHTTPMapsRuntimeResultAndErrors(t *testing.T) {
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	spawner := func(def *dungeons.DungeonDefinition) (*handler.DungeonSpawnResultDTO, error) {
		return &handler.DungeonSpawnResultDTO{
			InstanceID:  "inst-1",
			EntryRoomID: "room-entry",
			RoomIDs:     []string{"room-entry", "room-exit"},
			ExpiresAt:   expires,
		}, nil
	}
	r, h, def := newDungeonSpawnHTTP(t, spawner)
	path := "/api/dungeons/" + def.ID + "/spawn"

	rec := doJSON(r, http.MethodPost, path, entities.RolePlayer, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("player spawn: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(r, http.MethodPost, path, entities.RoleCreator, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("creator spawn: %d %s", rec.Code, rec.Body.String())
	}
	var out handler.DungeonSpawnResultDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode spawn: %v", err)
	}
	if out.InstanceID != "inst-1" || out.EntryRoomID != "room-entry" || len(out.RoomIDs) != 2 {
		t.Fatalf("unexpected spawn response: %+v", out)
	}

	rec = doJSON(r, http.MethodPost, "/api/dungeons/missing/spawn", entities.RoleCreator, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing dungeon: %d %s", rec.Code, rec.Body.String())
	}

	h.Spawner = func(*dungeons.DungeonDefinition) (*handler.DungeonSpawnResultDTO, error) {
		return nil, service.NewDungeonRuntimeError(http.StatusConflict, "dungeon instance is full")
	}
	rec = doJSON(r, http.MethodPost, path, entities.RoleCreator, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("runtime conflict: %d %s", rec.Code, rec.Body.String())
	}

	h.Spawner = nil
	rec = doJSON(r, http.MethodPost, path, entities.RoleCreator, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled runtime: %d %s", rec.Code, rec.Body.String())
	}
}
