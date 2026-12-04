package repository

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/talesmud/talesmud/pkg/db/sqlite"
	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
)

func newDungeonInstancesFactory(t *testing.T) Factory {
	t.Helper()
	client, err := sqlite.Open(filepath.Join(t.TempDir(), "dungeon-instances.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return NewSQLiteFactory(client)
}

func TestDungeonInstanceRepositoryCRUDAndActiveLookup(t *testing.T) {
	repo := newDungeonInstancesFactory(t).DungeonInstances()
	now := time.Now().UTC().Truncate(time.Second)
	room := &rooms.Room{Entity: &entities.Entity{ID: "dungeon:d1:0:0~inst-1"}, Name: "Entry"}
	chars := rooms.Characters{"hero"}
	room.Characters = &chars

	created, err := repo.Create(&dungeons.DungeonInstance{
		DungeonID:   "d1",
		EntryRoomID: room.ID,
		RoomIDs:     []string{room.ID},
		Rooms:       []*rooms.Room{room},
		Occupants:   []string{"hero"},
		ReturnRooms: map[string]string{"hero": "R0001"},
		CreatedAt:   now,
		ExpiresAt:   now.Add(time.Hour),
		Spawns:      []dungeons.DungeonSpawn{{RoomID: room.ID, TemplateID: "skeleton", Count: 2}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" || created.Status != dungeons.InstanceStatusActive {
		t.Fatalf("unexpected created instance: %+v", created)
	}

	got, err := repo.FindByID(created.ID)
	if err != nil {
		t.Fatalf("find by id: %v", err)
	}
	if got.DungeonID != "d1" || len(got.RoomIDs) != 1 || !got.HasOccupant("hero") {
		t.Fatalf("unexpected instance: %+v", got)
	}
	if len(got.Rooms) != 1 || got.Rooms[0].Characters == nil || len(*got.Rooms[0].Characters) != 1 {
		t.Fatalf("room snapshot was not preserved: %+v", got.Rooms)
	}
	if got.ReturnRooms["hero"] != "R0001" || len(got.Spawns) != 1 {
		t.Fatalf("effect payload was not preserved: %+v", got)
	}

	byDungeon, err := repo.FindByDungeonID("d1")
	if err != nil || len(byDungeon) != 1 {
		t.Fatalf("find by dungeon: %v len=%d", err, len(byDungeon))
	}
	active, err := repo.FindActive()
	if err != nil || len(active) != 1 {
		t.Fatalf("find active: %v len=%d", err, len(active))
	}

	got.Status = dungeons.InstanceStatusExpired
	got.Occupants = nil
	if err := repo.Update(got.ID, got); err != nil {
		t.Fatalf("update: %v", err)
	}
	active, err = repo.FindActive()
	if err != nil || len(active) != 0 {
		t.Fatalf("expired instance must not be active: %v len=%d", err, len(active))
	}
	updated, err := repo.FindByID(got.ID)
	if err != nil || updated.Status != dungeons.InstanceStatusExpired {
		t.Fatalf("unexpected updated instance: %+v %v", updated, err)
	}

	if err := repo.Delete(got.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.FindByID(got.ID); err == nil {
		t.Fatal("expected find after delete to fail")
	}
}
