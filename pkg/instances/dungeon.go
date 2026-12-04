package instances

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
)

// KindDungeon marks an Instance created from a FASE 5.1 dungeon definition.
const KindDungeon = "dungeon"

const maxDungeonEncounterCount = 5

var dungeonTraversable = map[string]bool{
	"room":     true,
	"corridor": true,
	"entrance": true,
	"exit":     true,
	"door":     true,
}

type dungeonBuilderDefinition struct {
	Grid struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"grid"`
	Cells      [][]dungeonBuilderCell    `json:"cells"`
	Encounters []dungeonBuilderEncounter `json:"encounters"`
}

type dungeonBuilderCell struct {
	Type string `json:"type"`
}

type dungeonBuilderEncounter struct {
	Cell struct {
		X int `json:"x"`
		Y int `json:"y"`
	} `json:"cell"`
	NPCTemplateID string `json:"npcTemplateId"`
	Count         int    `json:"count"`
	Level         int    `json:"level"`
}

// DungeonPlan is the compiled playable form of one dungeon definition.
type DungeonPlan struct {
	DungeonID   string
	EntryRoomID string
	RoomIDs     []string
	Rooms       []*rooms.Room
	Spawns      []dungeons.DungeonSpawn
}

type dungeonCell struct {
	X    int
	Y    int
	Type string
}

// CompileDungeon turns the builder grid into one playable room per traversable
// cell. "empty" is a wall. Exits follow the four orthogonal neighbours, the
// earliest entrance (by y, then x) is the entry room, and exit cells get an
// additional dynamic "out" exit resolved by the runtime per character.
func CompileDungeon(def *dungeons.DungeonDefinition, instanceID string) (*DungeonPlan, error) {
	if def == nil {
		return nil, errors.New("dungeon definition is required")
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return nil, errors.New("dungeon instance id is required")
	}

	var raw dungeonBuilderDefinition
	payload := strings.TrimSpace(string(def.Definition))
	if payload == "" {
		return nil, errors.New("definition is required")
	}
	if err := json.Unmarshal(def.Definition, &raw); err != nil {
		return nil, fmt.Errorf("definition must be valid JSON: %w", err)
	}

	width, height := raw.Grid.Width, raw.Grid.Height
	if width <= 0 {
		width = def.GridWidth
	}
	if height <= 0 {
		height = def.GridHeight
	}
	if width <= 0 || height <= 0 {
		return nil, errors.New("dungeon grid must have a positive width and height")
	}
	if len(raw.Cells) < height {
		return nil, errors.New("dungeon grid cells do not match the declared height")
	}

	cellType := func(x, y int) (string, bool) {
		if y < 0 || y >= len(raw.Cells) || x < 0 || x >= len(raw.Cells[y]) {
			return "", false
		}
		return strings.ToLower(strings.TrimSpace(raw.Cells[y][x].Type)), true
	}

	var cells []dungeonCell
	var entry *dungeonCell
	for y := 0; y < height; y++ {
		if len(raw.Cells[y]) < width {
			return nil, errors.New("dungeon grid cells do not match the declared width")
		}
		for x := 0; x < width; x++ {
			t, ok := cellType(x, y)
			if !ok || !dungeonTraversable[t] {
				continue
			}
			cell := dungeonCell{X: x, Y: y, Type: t}
			cells = append(cells, cell)
			if entry == nil && t == "entrance" {
				c := cell
				entry = &c
			}
		}
	}
	if len(cells) == 0 {
		return nil, errors.New("dungeon grid has no traversable cells")
	}
	if entry == nil {
		return nil, errors.New("dungeon grid has no entrance")
	}

	roomID := func(x, y int) string {
		template := fmt.Sprintf("dungeon:%s:%d:%d", def.ID, x, y)
		return CloneID(template, instanceID)
	}
	index := make(map[string]dungeonCell, len(cells))
	plan := &DungeonPlan{
		DungeonID:   def.ID,
		EntryRoomID: roomID(entry.X, entry.Y),
	}
	for _, cell := range cells {
		key := fmt.Sprintf("%d,%d", cell.X, cell.Y)
		index[key] = cell
		plan.RoomIDs = append(plan.RoomIDs, roomID(cell.X, cell.Y))
	}

	directions := []struct {
		name string
		dx   int
		dy   int
	}{
		{"north", 0, -1},
		{"south", 0, 1},
		{"east", 1, 0},
		{"west", -1, 0},
	}

	for _, cell := range cells {
		id := roomID(cell.X, cell.Y)
		tags := []string{"dungeon", "dungeon:" + def.ID, fmt.Sprintf("cell:%d,%d", cell.X, cell.Y), cell.Type}
		room := &rooms.Room{
			Entity:      &entities.Entity{ID: id},
			Name:        fmt.Sprintf("%s (%d,%d)", def.Name, cell.X, cell.Y),
			Description: dungeonCellDescription(cell.Type),
			Area:        "dungeon:" + def.ID,
			AreaType:    "dungeon",
			Tags:        tags,
		}
		chars := rooms.Characters{}
		room.Characters = &chars
		exits := rooms.Exits{}
		for _, dir := range directions {
			neighbour := fmt.Sprintf("%d,%d", cell.X+dir.dx, cell.Y+dir.dy)
			if _, ok := index[neighbour]; !ok {
				continue
			}
			exits = append(exits, rooms.Exit{
				Name:   dir.name,
				Type:   rooms.RoomExitTypeDirection,
				Target: roomID(cell.X+dir.dx, cell.Y+dir.dy),
			})
		}
		if cell.Type == "exit" {
			exits = append(exits, rooms.Exit{
				Name:   "out",
				Type:   rooms.RoomExitTypeDirection,
				Target: "",
				Params: map[string]interface{}{"dungeonOut": true},
			})
		}
		room.Exits = &exits
		plan.Rooms = append(plan.Rooms, room)
	}

	byCell := make(map[string]string, len(cells))
	for _, cell := range cells {
		byCell[fmt.Sprintf("%d,%d", cell.X, cell.Y)] = roomID(cell.X, cell.Y)
	}
	for _, enc := range raw.Encounters {
		templateID := strings.TrimSpace(enc.NPCTemplateID)
		if templateID == "" {
			continue
		}
		target, ok := byCell[fmt.Sprintf("%d,%d", enc.Cell.X, enc.Cell.Y)]
		if !ok {
			continue
		}
		count := enc.Count
		if count <= 0 {
			count = 1
		}
		if count > maxDungeonEncounterCount {
			count = maxDungeonEncounterCount
		}
		plan.Spawns = append(plan.Spawns, dungeons.DungeonSpawn{
			RoomID:     target,
			TemplateID: templateID,
			Count:      count,
		})
	}
	return plan, nil
}

func dungeonCellDescription(cellType string) string {
	switch cellType {
	case "entrance":
		return "The dungeon entrance."
	case "exit":
		return "An exit from the dungeon."
	case "corridor":
		return "A narrow dungeon corridor."
	case "door":
		return "A doorway inside the dungeon."
	default:
		return "A dungeon chamber."
	}
}

// RegisterDungeon installs a compiled dungeon instance in the live manager.
func (m *Manager) RegisterDungeon(inst *Instance, plan *DungeonPlan) {
	if m == nil || inst == nil || plan == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if inst.Occupants == nil {
		inst.Occupants = map[string]bool{}
	}
	if inst.ReturnRooms == nil {
		inst.ReturnRooms = map[string]string{}
	}
	if inst.Clones == nil {
		inst.Clones = map[string]string{}
	}
	inst.Kind = KindDungeon
	inst.DungeonID = plan.DungeonID
	inst.EntryRoomID = plan.EntryRoomID
	inst.Persistent = true
	for _, id := range plan.RoomIDs {
		if _, exists := inst.Clones[id]; !exists {
			inst.CloneOrder = append(inst.CloneOrder, id)
		}
		inst.Clones[id] = id
		m.byClone[id] = inst.ID
	}
	m.instances[inst.ID] = inst
	for cid := range inst.Occupants {
		m.byCharacter[cid] = inst.ID
	}
}

// DungeonMembership returns the character's dungeon instance, if any.
func (m *Manager) DungeonMembership(characterID string) (Instance, bool) {
	if m == nil || characterID == "" {
		return Instance{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[m.byCharacter[characterID]]
	if inst == nil || inst.Kind != KindDungeon {
		return Instance{}, false
	}
	return copyInstance(inst), true
}

// JoinDungeon adds a character to a live dungeon instance.
func (m *Manager) JoinDungeon(instanceID, characterID, returnRoom string) error {
	if m == nil || instanceID == "" || characterID == "" {
		return errors.New("missing dungeon instance or character")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[instanceID]
	if inst == nil || inst.Kind != KindDungeon {
		return errors.New("dungeon instance not found")
	}
	if other := m.byCharacter[characterID]; other != "" && other != instanceID {
		return errors.New("character already has an instance")
	}
	if inst.Occupants == nil {
		inst.Occupants = map[string]bool{}
	}
	if inst.ReturnRooms == nil {
		inst.ReturnRooms = map[string]string{}
	}
	inst.Occupants[characterID] = true
	inst.ReturnRooms[characterID] = returnRoom
	m.byCharacter[characterID] = instanceID
	return nil
}

// LeaveDungeon removes a character from its dungeon instance. Empty reports
// that the instance has no occupants left.
func (m *Manager) LeaveDungeon(characterID string) (instanceID string, returnRoom string, empty bool, ok bool) {
	if m == nil || characterID == "" {
		return "", "", false, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	instanceID = m.byCharacter[characterID]
	inst := m.instances[instanceID]
	if inst == nil || inst.Kind != KindDungeon {
		return "", "", false, false
	}
	returnRoom = inst.ReturnRooms[characterID]
	delete(inst.Occupants, characterID)
	delete(inst.ReturnRooms, characterID)
	delete(m.byCharacter, characterID)
	return instanceID, returnRoom, len(inst.Occupants) == 0, true
}

// IsDungeonRoom reports whether roomID belongs to a live dungeon instance.
func (m *Manager) IsDungeonRoom(roomID string) bool {
	if m == nil || roomID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[m.byClone[roomID]]
	return inst != nil && inst.Kind == KindDungeon
}

// SameDungeonInstance reports whether both room IDs belong to the same live
// dungeon instance.
func (m *Manager) SameDungeonInstance(fromRoomID, toRoomID string) bool {
	if m == nil || fromRoomID == "" || toRoomID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	from := m.byClone[fromRoomID]
	to := m.byClone[toRoomID]
	if from == "" || from != to {
		return false
	}
	inst := m.instances[from]
	return inst != nil && inst.Kind == KindDungeon
}

// IsDungeonCharacter reports whether characterID is inside a live dungeon.
func (m *Manager) IsDungeonCharacter(characterID string) bool {
	_, ok := m.DungeonMembership(characterID)
	return ok
}

// DungeonExitTarget resolves the stored return room for a character standing
// on one of its dungeon's exit cells.
func (m *Manager) DungeonExitTarget(characterID, fromRoomID string) (string, bool) {
	if m == nil || characterID == "" || fromRoomID == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[m.byCharacter[characterID]]
	if inst == nil || inst.Kind != KindDungeon {
		return "", false
	}
	if _, ok := inst.Clones[fromRoomID]; !ok {
		return "", false
	}
	target := inst.ReturnRooms[characterID]
	if target == "" {
		return "", false
	}
	return target, true
}

// LiveDungeonRoomIDs returns the room IDs owned by live dungeon instances.
func (m *Manager) LiveDungeonRoomIDs() map[string]bool {
	out := map[string]bool{}
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inst := range m.instances {
		if inst == nil || inst.Kind != KindDungeon {
			continue
		}
		for id := range inst.Clones {
			out[id] = true
		}
	}
	return out
}

// DungeonInstanceByID returns a copy of a live dungeon instance.
func (m *Manager) DungeonInstanceByID(instanceID string) (Instance, bool) {
	if m == nil || instanceID == "" {
		return Instance{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[instanceID]
	if inst == nil || inst.Kind != KindDungeon {
		return Instance{}, false
	}
	return copyInstance(inst), true
}

func copyInstance(inst *Instance) Instance {
	if inst == nil {
		return Instance{}
	}
	cp := *inst
	cp.Occupants = make(map[string]bool, len(inst.Occupants))
	for id, v := range inst.Occupants {
		cp.Occupants[id] = v
	}
	cp.ReturnRooms = make(map[string]string, len(inst.ReturnRooms))
	for id, v := range inst.ReturnRooms {
		cp.ReturnRooms[id] = v
	}
	cp.Clones = make(map[string]string, len(inst.Clones))
	for id, v := range inst.Clones {
		cp.Clones[id] = v
	}
	cp.CloneOrder = append([]string(nil), inst.CloneOrder...)
	return cp
}

// DungeonExpired reports whether a live dungeon instance has passed its TTL.
func (inst *Instance) DungeonExpired(now time.Time) bool {
	return inst != nil && inst.Kind == KindDungeon && !inst.ExpiresAt.IsZero() && !now.Before(inst.ExpiresAt)
}
