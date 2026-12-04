package game

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/characters"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/entities/traits"
	"github.com/talesmud/talesmud/pkg/mudserver/game/commands"
	"github.com/talesmud/talesmud/pkg/mudserver/game/messages"
	"github.com/talesmud/talesmud/pkg/service"
)

const runtimeDungeonJSON = `{
  "version": 1,
  "grid": {"width": 3, "height": 1},
  "cells": [[{"type":"entrance"},{"type":"room"},{"type":"exit"}]],
  "encounters": []
}`

func runtimeTestDungeon(t *testing.T, facade service.Facade) *dungeons.DungeonDefinition {
	t.Helper()
	def, err := facade.DungeonsService().Create(&dungeons.DungeonDefinition{
		Name:       "Runtime Crypt",
		GridWidth:  3,
		GridHeight: 1,
		Definition: json.RawMessage(runtimeDungeonJSON),
	})
	if err != nil {
		t.Fatalf("create dungeon: %v", err)
	}
	return def
}

func runtimeTestCharacter(t *testing.T, facade service.Facade, id, roomID string) *characters.Character {
	t.Helper()
	ch := &characters.Character{
		Entity:      &entities.Entity{ID: id},
		Name:        id,
		CurrentRoom: traits.CurrentRoom{CurrentRoomID: roomID},
	}
	if _, err := facade.CharactersService().Store(ch); err != nil {
		t.Fatalf("store character: %v", err)
	}
	return ch
}

func TestSpawnEnterAndLeaveDungeonInstance(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "start")
	user := &entities.User{Entity: &entities.Entity{ID: "user-1"}}
	def := runtimeTestDungeon(t, facade)

	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if spawned.InstanceID == "" || spawned.EntryRoomID == "" || len(spawned.RoomIDs) != 3 {
		t.Fatalf("unexpected spawn result: %+v", spawned)
	}
	rec, err := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if err != nil || rec == nil || rec.Status != dungeons.InstanceStatusActive {
		t.Fatalf("instance not persisted: %+v %v", rec, err)
	}

	instanceID, entryRoomID, err := g.EnterDungeon(ch, user.ID, spawned.InstanceID)
	if err != nil {
		t.Fatalf("enter: %v", err)
	}
	if instanceID != spawned.InstanceID || entryRoomID != spawned.EntryRoomID {
		t.Fatalf("enter returned %s/%s", instanceID, entryRoomID)
	}
	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != spawned.EntryRoomID {
		t.Fatalf("character room = %s, want %s", fresh.CurrentRoomID, spawned.EntryRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); !ok {
		t.Fatal("expected live dungeon membership")
	}
	rec, _ = facade.DungeonInstancesService().FindByID(instanceID)
	if !rec.HasOccupant(ch.ID) || rec.ReturnRooms[ch.ID] != "start" {
		t.Fatalf("membership not persisted: %+v", rec)
	}

	// Moving between rooms of the same instance keeps membership.
	roomTwo := spawned.RoomIDs[1]
	if _, ok := g.RelocateCharacter(fresh, user.ID, roomTwo); !ok {
		t.Fatal("could not move inside dungeon")
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); !ok {
		t.Fatal("still inside the dungeon after internal move")
	}

	left, err := g.LeaveDungeon(fresh, user.ID)
	if err != nil || left != instanceID {
		t.Fatalf("leave: %s %v", left, err)
	}
	fresh, _ = facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("character should return to start, got %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("membership should be gone")
	}
	if _, err := facade.RoomsService().FindByID(entryRoomID); err == nil {
		t.Fatal("empty dungeon rooms should be deleted")
	}
	rec, _ = facade.DungeonInstancesService().FindByID(instanceID)
	if rec == nil || rec.Status != dungeons.InstanceStatusClosed {
		t.Fatalf("closed instance not persisted: %+v", rec)
	}
}

func TestDungeonSpawnLimitAndCapacity(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	def := runtimeTestDungeon(t, facade)

	cfg, _ := facade.ServerSettingsService().Get()
	cfg.MaxDungeonInstances = 1
	cfg.MaxDungeonPlayersPerInstance = 1
	if err := facade.ServerSettingsService().Update(cfg); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	first, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("first spawn: %v", err)
	}
	if _, err := g.SpawnDungeon(def); err == nil {
		t.Fatal("expected instance limit error")
	}

	a := runtimeTestCharacter(t, facade, "hero-a", "start")
	b := runtimeTestCharacter(t, facade, "hero-b", "start")
	if _, _, err := g.EnterDungeon(a, "user-a", first.InstanceID); err != nil {
		t.Fatalf("enter a: %v", err)
	}
	if _, _, err := g.EnterDungeon(b, "user-b", first.InstanceID); err == nil {
		t.Fatal("expected instance full error")
	}
}

func setTestStartRoom(t *testing.T, facade service.Facade, roomID string) {
	t.Helper()
	cfg, err := facade.ServerSettingsService().Get()
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	cfg.StartRoomID = roomID
	if err := facade.ServerSettingsService().Update(cfg); err != nil {
		t.Fatalf("update settings: %v", err)
	}
}

func setTestCharacterUser(t *testing.T, facade service.Facade, id, userID string) {
	t.Helper()
	if err := facade.CharactersService().Modify(id, func(ch *characters.Character) error {
		ch.BelongsUserID = userID
		return nil
	}); err != nil {
		t.Fatalf("set character user: %v", err)
	}
}

func TestExpireDungeonMovesOccupantsAndCleansRooms(t *testing.T) {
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
	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	rec.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	if err := facade.DungeonInstancesService().Update(rec); err != nil {
		t.Fatalf("expire update: %v", err)
	}

	g.expireDungeonInstances(time.Now().UTC())

	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("expired character should return to start, got %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("expired instance should have no membership")
	}
	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.Status != dungeons.InstanceStatusClosed {
		t.Fatalf("evicting the last occupant should leave a coherent closed instance, got %+v", rec)
	}
	if len(rec.Occupants) != 0 {
		t.Fatalf("closed instance should have no occupants, got %v", rec.Occupants)
	}
	if _, ok := rec.ReturnRooms[ch.ID]; ok {
		t.Fatal("closed instance should not keep the return room")
	}
	if _, err := facade.RoomsService().FindByID(spawned.RoomIDs[0]); err == nil {
		t.Fatal("expired dungeon rooms should be deleted")
	}

	// A repeat pass over the already-closed record must not rewrite the state
	// or need a second cleanup.
	g.expireDungeonRecord(rec)
	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.Status != dungeons.InstanceStatusClosed {
		t.Fatalf("second expiry pass changed a closed instance: %+v", rec)
	}
}

func TestDetachDungeonCharacterFallsBackToStartWhenReturnRoomIsDeleted(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	setTestStartRoom(t, facade, "start")
	storeTestRoom(t, facade, "home", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "home")
	setTestCharacterUser(t, facade, ch.ID, "user-1")
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(ch, "user-1", spawned.InstanceID); err != nil {
		t.Fatalf("enter: %v", err)
	}
	if err := facade.RoomsService().Delete("home"); err != nil {
		t.Fatalf("delete return room: %v", err)
	}

	g.detachDungeonCharacter(ch.ID)

	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("detach should fall back to start, got %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("detach should remove membership after a successful move")
	}
	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.HasOccupant(ch.ID) {
		t.Fatalf("detach should persist membership removal: %+v", rec)
	}
}

func TestDetachDungeonCharacterKeepsMembershipWhenNoDestinationExists(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "home", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "home")
	setTestCharacterUser(t, facade, ch.ID, "user-1")
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(ch, "user-1", spawned.InstanceID); err != nil {
		t.Fatalf("enter: %v", err)
	}
	if err := facade.RoomsService().Delete("home"); err != nil {
		t.Fatalf("delete return room: %v", err)
	}

	g.detachDungeonCharacter(ch.ID)

	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); !ok {
		t.Fatal("detach without a destination must keep membership for retry")
	}
	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != spawned.EntryRoomID {
		t.Fatalf("blocked detach should leave the character in the instance, got %s", fresh.CurrentRoomID)
	}
	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || !rec.HasOccupant(ch.ID) || rec.ReturnRooms[ch.ID] != "home" {
		t.Fatalf("blocked detach must not alter persisted membership: %+v", rec)
	}
	if _, err := facade.RoomsService().FindByID(spawned.RoomIDs[0]); err != nil {
		t.Fatalf("blocked detach must not clean the instance: %v", err)
	}
}

func TestExpireDungeonWaitsForValidDestinationThenCleansOnNextTick(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "home", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "home")
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(ch, "user-1", spawned.InstanceID); err != nil {
		t.Fatalf("enter: %v", err)
	}
	if err := facade.RoomsService().Delete("home"); err != nil {
		t.Fatalf("delete return room: %v", err)
	}
	rec, _ := facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	rec.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	if err := facade.DungeonInstancesService().Update(rec); err != nil {
		t.Fatalf("expire update: %v", err)
	}

	now := time.Now().UTC()
	g.expireDungeonInstances(now)

	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.Status != dungeons.InstanceStatusActive {
		t.Fatalf("expiration without a destination must stay active, got %+v", rec)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); !ok {
		t.Fatal("expiration without a destination must keep membership")
	}
	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != spawned.EntryRoomID {
		t.Fatalf("blocked expiration should leave the character in the dungeon, got %s", fresh.CurrentRoomID)
	}
	for _, roomID := range spawned.RoomIDs {
		if _, err := facade.RoomsService().FindByID(roomID); err != nil {
			t.Fatalf("blocked expiration must keep room %s: %v", roomID, err)
		}
	}

	storeTestRoom(t, facade, "start", rooms.Exits{})
	setTestStartRoom(t, facade, "start")
	g.expireDungeonInstances(now)

	fresh, _ = facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("retry should move the character to start, got %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("retry should remove membership")
	}
	rec, _ = facade.DungeonInstancesService().FindByID(spawned.InstanceID)
	if rec == nil || rec.Status == dungeons.InstanceStatusActive {
		t.Fatalf("retry should leave a final state, got %+v", rec)
	}
	for _, roomID := range spawned.RoomIDs {
		if _, err := facade.RoomsService().FindByID(roomID); err == nil {
			t.Fatalf("retry should delete room %s", roomID)
		}
	}
}

func TestDungeonOutExitResolvesReturnRoom(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "start")
	user := &entities.User{Entity: &entities.Entity{ID: "user-1"}}
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, _, err := g.EnterDungeon(ch, user.ID, spawned.InstanceID); err != nil {
		t.Fatalf("enter: %v", err)
	}
	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	exitRoomID := spawned.RoomIDs[2]
	if _, ok := g.RelocateCharacter(fresh, user.ID, exitRoomID); !ok {
		t.Fatal("could not move to exit room")
	}
	room, err := facade.RoomsService().FindByID(exitRoomID)
	if err != nil {
		t.Fatalf("load exit room: %v", err)
	}
	take := commands.TakeExit("out")
	if !take(room, g, &messages.Message{FromUser: user, Character: fresh, Data: "out"}) {
		t.Fatal("out exit was not handled")
	}
	fresh, _ = facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("out should return to start, got %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("out should remove dungeon membership")
	}
}
