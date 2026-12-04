package instances

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
)

const compilerGridJSON = `{
  "version": 1,
  "grid": {"width": 3, "height": 2},
  "cells": [
    [{"type":"entrance"},{"type":"room"},{"type":"exit"}],
    [{"type":"empty"},{"type":"corridor"},{"type":"empty"}]
  ],
  "encounters": [
    {"cell":{"x":1,"y":1},"npcTemplateId":"skeleton","count":99},
    {"cell":{"x":0,"y":1},"npcTemplateId":"ignored","count":1},
    {"cell":{"x":2,"y":0},"npcTemplateId":"","count":1}
  ]
}`

func TestCompileDungeonGridToRooms(t *testing.T) {
	def := &dungeons.DungeonDefinition{
		Entity:     &entities.Entity{ID: "crypt"},
		Name:       "Crypt",
		GridWidth:  3,
		GridHeight: 2,
		Definition: json.RawMessage(compilerGridJSON),
	}
	plan, err := CompileDungeon(def, "inst-1")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if len(plan.Rooms) != 4 || len(plan.RoomIDs) != 4 {
		t.Fatalf("expected 4 traversable rooms, got %d", len(plan.Rooms))
	}
	wantEntry := CloneID("dungeon:crypt:0:0", "inst-1")
	if plan.EntryRoomID != wantEntry {
		t.Fatalf("entry = %s, want %s", plan.EntryRoomID, wantEntry)
	}
	for _, id := range plan.RoomIDs {
		if !IsCloneID(id) || InstanceID(id) != "inst-1" || !strings.HasPrefix(TemplateIDFromClone(id), "dungeon:crypt:") {
			t.Fatalf("unexpected room id %q", id)
		}
	}

	roomsByID := map[string]*struct {
		target     string
		dungeonOut bool
	}{}
	for _, room := range plan.Rooms {
		if room.Exits == nil {
			t.Fatalf("room %s has no exits", room.ID)
		}
		entry := struct {
			target     string
			dungeonOut bool
		}{}
		for _, exit := range *room.Exits {
			if exit.Name == "north" && room.ID == CloneID("dungeon:crypt:1:1", "inst-1") {
				entry.target = exit.Target
			}
			if exit.Name == "out" {
				entry.dungeonOut = exit.Target == ""
				if v, ok := exit.Params["dungeonOut"].(bool); !ok || !v {
					t.Fatalf("out exit must carry dungeonOut=true: %+v", exit)
				}
			}
		}
		roomsByID[room.ID] = &entry
	}
	if roomsByID[CloneID("dungeon:crypt:1:1", "inst-1")].target != CloneID("dungeon:crypt:1:0", "inst-1") {
		t.Fatal("corridor must connect north to the middle room")
	}
	if !roomsByID[CloneID("dungeon:crypt:2:0", "inst-1")].dungeonOut {
		t.Fatal("exit cell must get a dynamic out exit")
	}

	if len(plan.Spawns) != 1 || plan.Spawns[0].TemplateID != "skeleton" || plan.Spawns[0].Count != maxDungeonEncounterCount {
		t.Fatalf("unexpected spawns: %+v", plan.Spawns)
	}
	if plan.Spawns[0].RoomID != CloneID("dungeon:crypt:1:1", "inst-1") {
		t.Fatalf("encounter mapped to wrong room: %+v", plan.Spawns[0])
	}
}

func TestCompileDungeonRejectsMissingEntrance(t *testing.T) {
	def := &dungeons.DungeonDefinition{
		Entity:     &entities.Entity{ID: "bad"},
		Name:       "Bad",
		GridWidth:  1,
		GridHeight: 1,
		Definition: json.RawMessage(`{"grid":{"width":1,"height":1},"cells":[[{"type":"room"}]]}`),
	}
	if _, err := CompileDungeon(def, "inst"); err == nil {
		t.Fatal("expected missing entrance error")
	}
}
