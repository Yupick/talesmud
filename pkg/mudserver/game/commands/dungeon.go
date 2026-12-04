package commands

import (
	"fmt"
	"strings"
	"time"

	"github.com/talesmud/talesmud/pkg/mudserver/game/def"
	"github.com/talesmud/talesmud/pkg/mudserver/game/messages"
)

// DungeonCommand enters, leaves and lists live FASE 5.1 dungeon instances.
type DungeonCommand struct{}

func (command *DungeonCommand) Key() CommandKey { return &StartsWithCommandKey{} }

func (command *DungeonCommand) Execute(game def.GameCtrl, message *messages.Message) bool {
	if message.Character == nil {
		game.SendMessage() <- message.Reply("You need to select a character first.")
		return true
	}
	args := strings.Fields(message.Data)
	if len(args) < 2 {
		game.SendMessage() <- message.Reply(dungeonUsage())
		return true
	}
	switch strings.ToLower(args[1]) {
	case "enter":
		target := strings.TrimSpace(strings.Join(args[2:], " "))
		if target == "" {
			game.SendMessage() <- message.Reply("Usage: dungeon enter <definitionID|instanceID>")
			return true
		}
		instanceID, entryRoomID, err := game.EnterDungeon(message.Character, message.FromUser.ID, target)
		if err != nil {
			game.SendMessage() <- message.Reply(err.Error())
			return true
		}
		game.SendMessage() <- message.Reply(fmt.Sprintf("Entered dungeon instance %s (entry %s).", instanceID, entryRoomID))
	case "leave", "exit":
		instanceID, err := game.LeaveDungeon(message.Character, message.FromUser.ID)
		if err != nil {
			game.SendMessage() <- message.Reply(err.Error())
			return true
		}
		game.SendMessage() <- message.Reply(fmt.Sprintf("Left dungeon instance %s.", instanceID))
	case "list":
		rows, err := game.DungeonList()
		if err != nil {
			game.SendMessage() <- message.Reply(err.Error())
			return true
		}
		if len(rows) == 0 {
			game.SendMessage() <- message.Reply("No active dungeon instances.")
			return true
		}
		lines := make([]string, 0, len(rows)+1)
		lines = append(lines, "Active dungeon instances:")
		for _, row := range rows {
			expires := "never"
			if !row.ExpiresAt.IsZero() {
				expires = row.ExpiresAt.Format(time.RFC3339)
			}
			lines = append(lines, fmt.Sprintf("- %s dungeon=%s players=%d entry=%s expires=%s",
				row.ID, row.DungeonID, row.Occupants, row.EntryRoomID, expires))
		}
		game.SendMessage() <- message.Reply(strings.Join(lines, "\n"))
	default:
		game.SendMessage() <- message.Reply(dungeonUsage())
	}
	return true
}

func dungeonUsage() string {
	return "Dungeon commands: dungeon enter <definitionID|instanceID>, dungeon leave, dungeon list"
}
