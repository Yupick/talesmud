package game

import (
	"testing"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/instances"
)

func TestReconcilePrunesStaleOccupantsBeforeHydration(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	setTestStartRoom(t, facade, "start")
	hero := runtimeTestCharacter(t, facade, "hero", "start")
	outside := runtimeTestCharacter(t, facade, "outside", "start")
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(hero, "user-hero", spawned.InstanceID); err != nil {
		t.Fatalf("enter hero: %v", err)
	}

	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	rec.Occupants = append(rec.Occupants, "ghost", outside.ID)
	if rec.ReturnRooms == nil {
		rec.ReturnRooms = map[string]string{}
	}
	rec.ReturnRooms["ghost"] = "start"
	rec.ReturnRooms[outside.ID] = "start"
	if err := facade.DungeonInstancesService().Update(rec); err != nil {
		t.Fatalf("seed stale occupants: %v", err)
	}

	cfg, _ := facade.ServerSettingsService().Get()
	cfg.MaxDungeonPlayersPerInstance = 2
	if err := facade.ServerSettingsService().Update(cfg); err != nil {
		t.Fatalf("set capacity: %v", err)
	}

	restarted := New(facade)
	restarted.ReconcileDungeonInstances()

	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || len(rec.Occupants) != 1 || !rec.HasOccupant(hero.ID) {
		t.Fatalf("reconcile should keep only live occupants, got %+v", rec)
	}
	if _, ok := rec.ReturnRooms["ghost"]; ok {
		t.Fatal("reconcile kept a return room for a missing character")
	}
	if _, ok := rec.ReturnRooms[outside.ID]; ok {
		t.Fatal("reconcile kept a return room for a character outside the instance")
	}
	if len(rec.ReturnRooms) != 1 || rec.ReturnRooms[hero.ID] != "start" {
		t.Fatalf("reconcile should trim return rooms to live occupants: %+v", rec.ReturnRooms)
	}
	if _, ok := restarted.RoomInstances.mgr.DungeonMembership(hero.ID); !ok {
		t.Fatal("reconcile did not restore the live occupant")
	}
	if _, ok := restarted.RoomInstances.mgr.DungeonMembership(outside.ID); ok {
		t.Fatal("reconcile registered a stale occupant")
	}
	if _, ok := restarted.RoomInstances.mgr.DungeonMembership("ghost"); ok {
		t.Fatal("reconcile registered a missing occupant")
	}

	// Capacity is checked against the pruned occupant list. With capacity 2 and
	// one live occupant the stale entries must not make the instance look full.
	newcomer := runtimeTestCharacter(t, facade, "newcomer", "start")
	if _, _, err := restarted.EnterDungeon(newcomer, "user-new", spawned.InstanceID); err != nil {
		t.Fatalf("expected one free slot after pruning stale occupants: %v", err)
	}
	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || len(rec.Occupants) != 2 || !rec.HasOccupant(newcomer.ID) {
		t.Fatalf("new occupant not persisted after stale pruning: %+v", rec)
	}
}

func TestReconcileRestoresDungeonAndSweepKeepsLiveRooms(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "start")
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(ch, "user-1", spawned.InstanceID); err != nil {
		t.Fatalf("enter: %v", err)
	}

	staleID := instances.CloneID("monster", spawned.InstanceID)
	stale := &npc.NPC{Entity: &entities.Entity{ID: staleID}, Name: "stale encounter"}
	stale.CurrentRoomID = spawned.RoomIDs[0]
	stale.SpawnRoomID = spawned.RoomIDs[0]
	if _, err := facade.NPCsService().Store(stale); err != nil {
		t.Fatalf("store stale npc: %v", err)
	}

	restarted := New(facade)
	restarted.ReconcileDungeonInstances()

	if _, ok := restarted.RoomInstances.mgr.DungeonMembership(ch.ID); !ok {
		t.Fatal("reconcile did not restore live membership")
	}
	if _, ok := restarted.RoomInstances.mgr.DungeonInstanceByID(spawned.InstanceID); !ok {
		t.Fatal("reconcile did not register the instance")
	}
	if _, err := facade.NPCsService().FindByID(staleID); err == nil {
		t.Fatal("reconcile kept a stale encounter copy from the previous process")
	}
	for _, roomID := range spawned.RoomIDs {
		if _, err := facade.RoomsService().FindByID(roomID); err != nil {
			t.Fatalf("reconcile lost room %s: %v", roomID, err)
		}
	}

	stats := restarted.SweepInstanceRooms()
	if stats.RoomsDeleted != 0 {
		t.Fatalf("sweep deleted %d live dungeon rooms", stats.RoomsDeleted)
	}
	for _, roomID := range spawned.RoomIDs {
		if _, err := facade.RoomsService().FindByID(roomID); err != nil {
			t.Fatalf("sweep deleted live room %s: %v", roomID, err)
		}
	}
	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.Status != dungeons.InstanceStatusActive {
		t.Fatalf("live instance changed during sweep: %+v", rec)
	}
}
