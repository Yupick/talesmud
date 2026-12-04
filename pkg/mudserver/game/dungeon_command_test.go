package game

import (
	"testing"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/mudserver/game/commands"
	"github.com/talesmud/talesmud/pkg/mudserver/game/messages"
)

func TestDungeonCommandEnterListAndLeave(t *testing.T) {
	g, facade := newNPCTestGame(t)
	storeTestRoom(t, facade, "start", rooms.Exits{})
	ch := runtimeTestCharacter(t, facade, "hero", "start")
	user := &entities.User{Entity: &entities.Entity{ID: "user-1"}}
	def := runtimeTestDungeon(t, facade)
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	cmd := &commands.DungeonCommand{}
	msg := &messages.Message{FromUser: user, Character: ch, Data: "dungeon enter " + spawned.InstanceID}
	if !cmd.Execute(g, msg) {
		t.Fatal("enter command was not handled")
	}
	fresh, _ := facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != spawned.EntryRoomID {
		t.Fatalf("command enter left character in %s", fresh.CurrentRoomID)
	}

	msg = &messages.Message{FromUser: user, Character: fresh, Data: "dungeon list"}
	if !cmd.Execute(g, msg) {
		t.Fatal("list command was not handled")
	}

	msg = &messages.Message{FromUser: user, Character: fresh, Data: "dungeon leave"}
	if !cmd.Execute(g, msg) {
		t.Fatal("leave command was not handled")
	}
	fresh, _ = facade.CharactersService().FindByID(ch.ID)
	if fresh.CurrentRoomID != "start" {
		t.Fatalf("command leave left character in %s", fresh.CurrentRoomID)
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(ch.ID); ok {
		t.Fatal("command leave kept membership")
	}
}
