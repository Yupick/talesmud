package dungeons

import (
	"time"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
)

// Dungeon instance lifecycle states persisted in dungeon_instances.
const (
	InstanceStatusActive  = "active"
	InstanceStatusExpired = "expired"
	InstanceStatusClosed  = "closed"
)

// DungeonSpawn records one encounter slot planned for an instance. Count is
// the number of NPCs spawned from TemplateID in RoomID (capped by the runtime).
type DungeonSpawn struct {
	RoomID     string `json:"roomId"`
	TemplateID string `json:"templateId"`
	Count      int    `json:"count"`
}

// DungeonInstance is one live (or historical) playable copy of a dungeon
// definition. Rooms is a snapshot of the generated rooms so a restart can
// rebuild them without recompiling the builder definition.
type DungeonInstance struct {
	*entities.Entity `json:",inline"`

	DungeonID   string        `json:"dungeonId"`
	EntryRoomID string        `json:"entryRoomId"`
	RoomIDs     []string      `json:"roomIds"`
	Rooms       []*rooms.Room `json:"rooms,omitempty"`

	Occupants   []string          `json:"occupants,omitempty"`
	ReturnRooms map[string]string `json:"returnRooms,omitempty"`

	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`

	Spawns []DungeonSpawn `json:"spawns,omitempty"`
}

// HasOccupant reports whether characterID is recorded in this instance.
func (d *DungeonInstance) HasOccupant(characterID string) bool {
	if d == nil || characterID == "" {
		return false
	}
	for _, id := range d.Occupants {
		if id == characterID {
			return true
		}
	}
	return false
}
