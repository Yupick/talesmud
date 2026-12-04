package game

import (
	"fmt"
	"sort"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/characters"
	"github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/entities/rooms"
	"github.com/talesmud/talesmud/pkg/entities/settings"
	"github.com/talesmud/talesmud/pkg/instances"
	def "github.com/talesmud/talesmud/pkg/mudserver/game/def"
	"github.com/talesmud/talesmud/pkg/service"
)

const defaultDungeonTTLMinutes = 30

// DungeonSpawnResult is the stable result returned by the creator spawn
// endpoint and the enter command.
type DungeonSpawnResult struct {
	InstanceID  string    `json:"instanceId"`
	EntryRoomID string    `json:"entryRoomId"`
	RoomIDs     []string  `json:"roomIds"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

func dungeonErr(code int, format string, args ...interface{}) error {
	return service.NewDungeonRuntimeError(code, fmt.Sprintf(format, args...))
}

func (g *Game) dungeonSettings() *settings.ServerSettings {
	if g == nil || g.Facade == nil || g.Facade.ServerSettingsService() == nil {
		return settings.NewDefaultServerSettings()
	}
	s, err := g.Facade.ServerSettingsService().Get()
	if err != nil || s == nil {
		return settings.NewDefaultServerSettings()
	}
	if s.MaxDungeonInstances < 0 {
		s.MaxDungeonInstances = 0
	}
	if s.MaxDungeonPlayersPerInstance < 0 {
		s.MaxDungeonPlayersPerInstance = 0
	}
	if s.DungeonInstanceTTLMinutes <= 0 {
		s.DungeonInstanceTTLMinutes = defaultDungeonTTLMinutes
	}
	return s
}

func (g *Game) activeDungeonRecords(now time.Time) ([]*dungeons.DungeonInstance, error) {
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return nil, nil
	}
	rows, err := g.Facade.DungeonInstancesService().Active()
	if err != nil {
		return nil, err
	}
	out := make([]*dungeons.DungeonInstance, 0, len(rows))
	for _, row := range rows {
		if row == nil || row.Status != dungeons.InstanceStatusActive {
			continue
		}
		if !row.ExpiresAt.IsZero() && !now.Before(row.ExpiresAt) {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (g *Game) countActiveDungeons(now time.Time) int {
	rows, err := g.activeDungeonRecords(now)
	if err != nil {
		log.WithError(err).Warn("dungeon runtime: could not count active instances")
		return 0
	}
	return len(rows)
}

func cloneRoomsForSnapshot(src []*rooms.Room) []*rooms.Room {
	out := make([]*rooms.Room, 0, len(src))
	for _, room := range src {
		if room == nil {
			continue
		}
		cp := *room
		if room.Entity != nil {
			entity := *room.Entity
			cp.Entity = &entity
		}
		if room.Exits != nil {
			exits := append(rooms.Exits(nil), (*room.Exits)...)
			cp.Exits = &exits
		}
		if room.Tags != nil {
			cp.Tags = append([]string(nil), room.Tags...)
		}
		chars := rooms.Characters{}
		cp.Characters = &chars
		out = append(out, &cp)
	}
	return out
}

// SpawnDungeon compiles a definition into a new live instance, persists it and
// spawns its encounters. It must run on the game loop.
func (g *Game) SpawnDungeon(def *dungeons.DungeonDefinition) (*DungeonSpawnResult, error) {
	if def == nil || def.Entity == nil || strings.TrimSpace(def.ID) == "" {
		return nil, dungeonErr(404, "dungeon not found")
	}
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return nil, dungeonErr(500, "dungeon runtime is unavailable")
	}
	now := time.Now().UTC()
	cfg := g.dungeonSettings()
	active := g.countActiveDungeons(now)
	if cfg.MaxDungeonInstances > 0 && active >= cfg.MaxDungeonInstances {
		return nil, dungeonErr(409, "dungeon instance limit reached")
	}

	instanceID := entities.NewEntity().ID
	plan, err := instances.CompileDungeon(def, instanceID)
	if err != nil {
		return nil, dungeonErr(400, "%s", err.Error())
	}

	created := make([]string, 0, len(plan.Rooms))
	for _, room := range plan.Rooms {
		if _, err := g.Facade.RoomsService().Import(room); err != nil {
			g.deleteDungeonRooms(created)
			return nil, dungeonErr(500, "could not create dungeon rooms: %s", err.Error())
		}
		created = append(created, room.ID)
	}

	expiresAt := now.Add(time.Duration(cfg.DungeonInstanceTTLMinutes) * time.Minute)
	live := &instances.Instance{
		ID:          instanceID,
		EntryRoomID: plan.EntryRoomID,
		Occupants:   map[string]bool{},
		Clones:      map[string]string{},
		ExpiresAt:   expiresAt,
		Created:     now,
	}
	if g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		g.deleteDungeonRooms(created)
		return nil, dungeonErr(500, "instance manager is unavailable")
	}
	g.RoomInstances.mgr.RegisterDungeon(live, plan)

	record := &dungeons.DungeonInstance{
		Entity:      &entities.Entity{ID: instanceID},
		DungeonID:   def.ID,
		EntryRoomID: plan.EntryRoomID,
		RoomIDs:     append([]string(nil), plan.RoomIDs...),
		Rooms:       cloneRoomsForSnapshot(plan.Rooms),
		Occupants:   []string{},
		ReturnRooms: map[string]string{},
		Status:      dungeons.InstanceStatusActive,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
		Spawns:      append([]dungeons.DungeonSpawn(nil), plan.Spawns...),
	}
	if _, err := g.Facade.DungeonInstancesService().Create(record); err != nil {
		g.RoomInstances.mgr.ForceDestroy(g.Facade.RoomsService(), instanceID)
		g.deleteDungeonRooms(created)
		return nil, dungeonErr(500, "could not persist dungeon instance: %s", err.Error())
	}

	g.spawnDungeonEncounters(plan.Spawns)

	log.WithFields(log.Fields{
		"instance": instanceID,
		"dungeon":  def.ID,
		"rooms":    len(plan.RoomIDs),
	}).Info("Spawned dungeon instance")

	return &DungeonSpawnResult{
		InstanceID:  instanceID,
		EntryRoomID: plan.EntryRoomID,
		RoomIDs:     append([]string(nil), plan.RoomIDs...),
		ExpiresAt:   expiresAt,
	}, nil
}

func (g *Game) deleteDungeonRooms(roomIDs []string) {
	for _, id := range roomIDs {
		_ = g.Facade.RoomsService().Delete(id)
	}
}

// clearDungeonEncounterCopies removes NPC copies left in restored dungeon rooms
// by a previous process. Without this, rehydrating an instance would spawn a
// second set of encounters on every restart.
func (g *Game) clearDungeonEncounterCopies(roomIDs []string) {
	if g == nil || g.Facade == nil || len(roomIDs) == 0 || g.Facade.NPCsService() == nil {
		return
	}
	rooms := make(map[string]bool, len(roomIDs))
	for _, id := range roomIDs {
		rooms[id] = true
	}
	npcs, err := g.Facade.NPCsService().FindAll()
	if err != nil {
		log.WithError(err).Warn("dungeon runtime: could not list stale encounter copies")
		return
	}
	for _, row := range npcs {
		if row == nil || row.Entity == nil || !instances.IsCloneID(row.ID) {
			continue
		}
		if !rooms[row.CurrentRoomID] && !rooms[row.SpawnRoomID] {
			continue
		}
		if err := g.Facade.NPCsService().Delete(row.ID); err != nil {
			log.WithError(err).WithField("npcID", row.ID).Warn("dungeon runtime: could not delete stale encounter copy")
		}
	}
}

func (g *Game) spawnDungeonEncounters(spawns []dungeons.DungeonSpawn) {
	if g == nil || g.NPCManager == nil {
		return
	}
	for _, spawn := range spawns {
		count := spawn.Count
		if count <= 0 {
			count = 1
		}
		if count > 5 {
			count = 5
		}
		for i := 0; i < count; i++ {
			inst, err := g.NPCManager.SpawnInstanceDirect(spawn.TemplateID, spawn.RoomID)
			if err != nil {
				log.WithError(err).WithFields(log.Fields{
					"template": spawn.TemplateID,
					"room":     spawn.RoomID,
				}).Warn("dungeon runtime: encounter spawn failed")
				continue
			}
			if inst != nil && inst.Entity != nil {
				g.NoteNPCAppeared(inst.Entity.ID, spawn.RoomID)
			}
		}
	}
}

// EnterDungeon joins an active instance with free capacity or creates a new
// one when the global limit permits. target may be a definition id or an
// instance id. It runs on the game loop.
func (g *Game) EnterDungeon(char *characters.Character, userID, target string) (string, string, error) {
	if char == nil || char.ID == "" {
		return "", "", dungeonErr(400, "character is required")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return "", "", dungeonErr(400, "usage: dungeon enter <definitionID|instanceID>")
	}
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return "", "", dungeonErr(500, "dungeon runtime is unavailable")
	}
	if g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		return "", "", dungeonErr(500, "instance manager is unavailable")
	}
	if _, ok := g.RoomInstances.mgr.DungeonMembership(char.ID); ok {
		return "", "", dungeonErr(409, "you are already in a dungeon instance")
	}

	now := time.Now().UTC()
	cfg := g.dungeonSettings()

	record, err := g.resolveDungeonForEnter(target, cfg, now)
	if err != nil {
		return "", "", err
	}
	if record == nil {
		return "", "", dungeonErr(500, "dungeon instance is unavailable")
	}
	if record.Status != dungeons.InstanceStatusActive || (!record.ExpiresAt.IsZero() && !now.Before(record.ExpiresAt)) {
		return "", "", dungeonErr(409, "dungeon instance is no longer active")
	}
	if cfg.MaxDungeonPlayersPerInstance > 0 && len(record.Occupants) >= cfg.MaxDungeonPlayersPerInstance {
		return "", "", dungeonErr(409, "dungeon instance is full")
	}
	if err := g.hydrateDungeonRecord(record); err != nil {
		return "", "", err
	}

	returnRoom := strings.TrimSpace(char.CurrentRoomID)
	if returnRoom == "" {
		return "", "", dungeonErr(409, "you have no room to return to")
	}
	if _, err := g.Facade.RoomsService().FindByID(returnRoom); err != nil {
		return "", "", dungeonErr(409, "your current room no longer exists")
	}

	if _, ok := g.RelocateCharacter(char, userID, record.EntryRoomID); !ok {
		return "", "", dungeonErr(500, "could not move you into the dungeon")
	}
	if err := g.RoomInstances.mgr.JoinDungeon(record.ID, char.ID, returnRoom); err != nil {
		_, _ = g.RelocateCharacter(char, userID, returnRoom)
		return "", "", dungeonErr(409, "%s", err.Error())
	}

	fresh, ferr := g.Facade.DungeonInstancesService().FindByID(record.ID)
	if ferr != nil || fresh == nil {
		g.RoomInstances.mgr.LeaveDungeon(char.ID)
		_, _ = g.RelocateCharacter(char, userID, returnRoom)
		return "", "", dungeonErr(500, "could not load dungeon instance")
	}
	fresh.Occupants = appendUnique(fresh.Occupants, char.ID)
	if fresh.ReturnRooms == nil {
		fresh.ReturnRooms = map[string]string{}
	}
	fresh.ReturnRooms[char.ID] = returnRoom
	if err := g.Facade.DungeonInstancesService().Update(fresh); err != nil {
		g.RoomInstances.mgr.LeaveDungeon(char.ID)
		_, _ = g.RelocateCharacter(char, userID, returnRoom)
		return "", "", dungeonErr(500, "could not persist dungeon membership")
	}
	return fresh.ID, fresh.EntryRoomID, nil
}

func (g *Game) resolveDungeonForEnter(target string, cfg *settings.ServerSettings, now time.Time) (*dungeons.DungeonInstance, error) {
	svc := g.Facade.DungeonInstancesService()
	if rec, err := svc.FindByID(target); err == nil && rec != nil {
		if rec.Status != dungeons.InstanceStatusActive || (!rec.ExpiresAt.IsZero() && !now.Before(rec.ExpiresAt)) {
			return nil, dungeonErr(409, "dungeon instance is no longer active")
		}
		if cfg.MaxDungeonPlayersPerInstance > 0 && len(rec.Occupants) >= cfg.MaxDungeonPlayersPerInstance {
			return nil, dungeonErr(409, "dungeon instance is full")
		}
		return rec, nil
	}

	if _, err := g.Facade.DungeonsService().FindByID(target); err != nil {
		return nil, dungeonErr(404, "dungeon not found")
	}
	rows, err := svc.FindByDungeonID(target)
	if err != nil {
		return nil, dungeonErr(500, "could not list dungeon instances")
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].CreatedAt.Before(rows[j].CreatedAt)
	})
	for _, row := range rows {
		if row == nil || row.Status != dungeons.InstanceStatusActive {
			continue
		}
		if !row.ExpiresAt.IsZero() && !now.Before(row.ExpiresAt) {
			continue
		}
		if cfg.MaxDungeonPlayersPerInstance > 0 && len(row.Occupants) >= cfg.MaxDungeonPlayersPerInstance {
			continue
		}
		return row, nil
	}

	active := g.countActiveDungeons(now)
	if cfg.MaxDungeonInstances > 0 && active >= cfg.MaxDungeonInstances {
		return nil, dungeonErr(409, "dungeon instance limit reached")
	}
	def, err := g.Facade.DungeonsService().FindByID(target)
	if err != nil || def == nil {
		return nil, dungeonErr(404, "dungeon not found")
	}
	spawned, err := g.SpawnDungeon(def)
	if err != nil {
		return nil, err
	}
	rec, err := svc.FindByID(spawned.InstanceID)
	if err != nil || rec == nil {
		return nil, dungeonErr(500, "could not load the new dungeon instance")
	}
	return rec, nil
}

func appendUnique(ids []string, id string) []string {
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}

func removeString(ids []string, id string) []string {
	out := ids[:0]
	for _, existing := range ids {
		if existing != id {
			out = append(out, existing)
		}
	}
	return out
}

func sameStringSet(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, id := range a {
		seen[id]++
	}
	for _, id := range b {
		if seen[id] == 0 {
			return false
		}
		seen[id]--
	}
	return true
}

func sameRoomMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for id, roomID := range a {
		if other, ok := b[id]; !ok || other != roomID {
			return false
		}
	}
	return true
}

// pruneDungeonRecordOccupants drops occupants that no longer exist or that are
// not standing in one of the instance's rooms, and trims return rooms to the
// surviving ids. It reports whether the persisted record needs an update.
func (g *Game) pruneDungeonRecordOccupants(record *dungeons.DungeonInstance) bool {
	if record == nil || g == nil || g.Facade == nil {
		return false
	}
	roomSet := make(map[string]bool, len(record.RoomIDs))
	for _, id := range record.RoomIDs {
		roomSet[id] = true
	}
	kept := make([]string, 0, len(record.Occupants))
	seen := make(map[string]bool, len(record.Occupants))
	for _, cid := range record.Occupants {
		if cid == "" || seen[cid] {
			continue
		}
		char, err := g.Facade.CharactersService().FindByID(cid)
		if err != nil || char == nil || !roomSet[char.CurrentRoomID] {
			continue
		}
		seen[cid] = true
		kept = append(kept, cid)
	}
	returns := make(map[string]string, len(kept))
	for _, cid := range kept {
		if roomID, ok := record.ReturnRooms[cid]; ok {
			returns[cid] = roomID
		}
	}
	changed := !sameStringSet(record.Occupants, kept) || !sameRoomMap(record.ReturnRooms, returns)
	record.Occupants = kept
	record.ReturnRooms = returns
	return changed
}

func (g *Game) dungeonCleanupNeeded(record *dungeons.DungeonInstance) bool {
	if record == nil || g == nil || g.Facade == nil {
		return false
	}
	if g.RoomInstances != nil && g.RoomInstances.mgr != nil {
		if _, ok := g.RoomInstances.mgr.DungeonInstanceByID(record.ID); ok {
			return true
		}
	}
	for _, id := range record.RoomIDs {
		if id == "" {
			continue
		}
		if _, err := g.Facade.RoomsService().FindByID(id); err == nil {
			return true
		}
	}
	return false
}

// hydrateDungeonRecord rebuilds the live manager and rooms from a persisted
// instance snapshot. It is idempotent.
func (g *Game) hydrateDungeonRecord(record *dungeons.DungeonInstance) error {
	if record == nil || record.Entity == nil || record.ID == "" {
		return dungeonErr(500, "dungeon instance is unavailable")
	}
	if g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		return dungeonErr(500, "instance manager is unavailable")
	}
	if _, ok := g.RoomInstances.mgr.DungeonInstanceByID(record.ID); ok {
		return nil
	}
	roomsSnapshot := record.Rooms
	if len(roomsSnapshot) == 0 {
		return dungeonErr(500, "dungeon instance room snapshot is missing")
	}
	for _, room := range roomsSnapshot {
		if room == nil {
			continue
		}
		chars := rooms.Characters{}
		room.Characters = &chars
		if _, err := g.Facade.RoomsService().Import(room); err != nil {
			return dungeonErr(500, "could not restore dungeon room: %s", err.Error())
		}
	}
	plan := &instances.DungeonPlan{
		DungeonID:   record.DungeonID,
		EntryRoomID: record.EntryRoomID,
		RoomIDs:     append([]string(nil), record.RoomIDs...),
		Spawns:      append([]dungeons.DungeonSpawn(nil), record.Spawns...),
	}
	live := &instances.Instance{
		ID:          record.ID,
		EntryRoomID: record.EntryRoomID,
		Occupants:   map[string]bool{},
		Clones:      map[string]string{},
		ExpiresAt:   record.ExpiresAt,
		Created:     record.CreatedAt,
		ReturnRooms: map[string]string{},
	}
	for _, cid := range record.Occupants {
		live.Occupants[cid] = true
	}
	for cid, ret := range record.ReturnRooms {
		live.ReturnRooms[cid] = ret
	}
	g.RoomInstances.mgr.RegisterDungeon(live, plan)
	g.clearDungeonEncounterCopies(plan.RoomIDs)
	g.spawnDungeonEncounters(plan.Spawns)
	return nil
}

// LeaveDungeon restores the saved return room and removes the character from
// the instance, cleaning it up when it becomes empty.
func (g *Game) LeaveDungeon(char *characters.Character, userID string) (string, error) {
	if char == nil || char.ID == "" {
		return "", dungeonErr(400, "character is required")
	}
	if g == nil || g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		return "", dungeonErr(500, "instance manager is unavailable")
	}
	membership, ok := g.RoomInstances.mgr.DungeonMembership(char.ID)
	if !ok {
		return "", dungeonErr(409, "you are not in a dungeon instance")
	}
	dest := strings.TrimSpace(membership.ReturnRooms[char.ID])
	if dest == "" {
		dest = service.ResolveStartRoomID(g.Facade.ServerSettingsService(), g.Facade.RoomsService())
	}
	if dest == "" {
		return "", dungeonErr(409, "you have no room to return to")
	}
	if char.CurrentRoomID == dest {
		g.noteDungeonLeave(char.ID)
		return membership.ID, nil
	}
	if _, err := g.Facade.RoomsService().FindByID(dest); err != nil {
		dest = service.ResolveStartRoomID(g.Facade.ServerSettingsService(), g.Facade.RoomsService())
	}
	if dest == "" {
		return "", dungeonErr(409, "your return room no longer exists")
	}
	if _, ok := g.RelocateCharacter(char, userID, dest); !ok {
		return "", dungeonErr(500, "could not move you out of the dungeon")
	}
	if _, still := g.RoomInstances.mgr.DungeonMembership(char.ID); still {
		g.noteDungeonLeave(char.ID)
	}
	return membership.ID, nil
}

// noteDungeonLeave records that a character left a dungeon instance. It is
// called by the room-instance adapter when an exit or relocation happens.
func (g *Game) noteDungeonLeave(characterID string) {
	if g == nil || g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		return
	}
	instanceID, _, empty, ok := g.RoomInstances.mgr.LeaveDungeon(characterID)
	if !ok {
		return
	}
	svc := g.Facade.DungeonInstancesService()
	record, err := svc.FindByID(instanceID)
	if err == nil && record != nil {
		record.Occupants = removeString(record.Occupants, characterID)
		if record.ReturnRooms != nil {
			delete(record.ReturnRooms, characterID)
		}
		if empty {
			record.Status = dungeons.InstanceStatusClosed
		}
		if uerr := svc.Update(record); uerr != nil {
			log.WithError(uerr).WithField("instance", instanceID).Warn("dungeon runtime: failed to persist leave")
		}
		if empty {
			g.cleanupDungeonRecord(record)
		}
		return
	}
	if empty && g.RoomInstances != nil && g.RoomInstances.mgr != nil {
		g.RoomInstances.mgr.ForceDestroy(g.Facade.RoomsService(), instanceID)
	}
}

// detachDungeonCharacter removes a disconnecting character, restoring the
// return room when possible. When no safe destination exists the character is
// kept in the instance so a later attempt can retry the detach.
func (g *Game) detachDungeonCharacter(characterID string) {
	if g == nil || g.RoomInstances == nil || g.RoomInstances.mgr == nil {
		return
	}
	membership, ok := g.RoomInstances.mgr.DungeonMembership(characterID)
	if !ok {
		return
	}
	char, err := g.Facade.CharactersService().FindByID(characterID)
	if err != nil || char == nil {
		log.WithError(err).WithField("characterID", characterID).Warn("dungeon runtime: could not load character for detach")
		return
	}

	dest := strings.TrimSpace(membership.ReturnRooms[char.ID])
	if dest != "" {
		if room, rerr := g.Facade.RoomsService().FindByID(dest); rerr != nil || room == nil {
			dest = ""
		}
	}
	if dest == "" {
		dest = service.ResolveStartRoomID(g.Facade.ServerSettingsService(), g.Facade.RoomsService())
	}
	if dest == "" {
		log.WithFields(log.Fields{
			"characterID": characterID,
			"instance":    membership.ID,
		}).Warn("dungeon runtime: no safe destination for dungeon detach; keeping membership")
		return
	}
	if char.CurrentRoomID == dest {
		g.noteDungeonLeave(characterID)
		return
	}
	if _, moved := g.RelocateCharacter(char, char.BelongsUserID, dest); !moved {
		log.WithFields(log.Fields{
			"characterID": characterID,
			"instance":    membership.ID,
			"destination": dest,
		}).Warn("dungeon runtime: could not move character out of dungeon; keeping membership")
		return
	}
	// The room-instance adapter normally observed the clone exit and already
	// removed membership. Only cover the case where it did not fire.
	if _, still := g.RoomInstances.mgr.DungeonMembership(characterID); still {
		g.noteDungeonLeave(characterID)
	}
}

func (g *Game) cleanupDungeonRecord(record *dungeons.DungeonInstance) {
	if record == nil {
		return
	}
	if len(record.RoomIDs) > 0 {
		if _, err := g.OpInstanceCleanup(record.RoomIDs[0], false); err != nil {
			log.WithError(err).WithField("instance", record.ID).Warn("dungeon runtime: cleanup failed")
		}
		return
	}
	if g.RoomInstances != nil && g.RoomInstances.mgr != nil {
		g.RoomInstances.mgr.ForceDestroy(g.Facade.RoomsService(), record.ID)
	}
}

// ReconcileDungeonInstances loads active instances at process start and
// rebuilds their rooms from the persisted snapshot. Expired instances are
// marked and cleaned.
func (g *Game) ReconcileDungeonInstances() {
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return
	}
	rows, err := g.Facade.DungeonInstancesService().Active()
	if err != nil {
		log.WithError(err).Warn("dungeon runtime: reconcile could not list instances")
		return
	}
	now := time.Now().UTC()
	for _, record := range rows {
		if record == nil || record.Status != dungeons.InstanceStatusActive {
			continue
		}
		if !record.ExpiresAt.IsZero() && !now.Before(record.ExpiresAt) {
			g.expireDungeonRecord(record)
			continue
		}
		if g.pruneDungeonRecordOccupants(record) {
			if uerr := g.Facade.DungeonInstancesService().Update(record); uerr != nil {
				log.WithError(uerr).WithField("instance", record.ID).Warn("dungeon runtime: failed to persist pruned occupants")
			}
		}
		if err := g.hydrateDungeonRecord(record); err != nil {
			log.WithError(err).WithField("instance", record.ID).Warn("dungeon runtime: could not restore instance")
			continue
		}
		g.restoreDungeonOccupancy(record)
	}
}

func (g *Game) restoreDungeonOccupancy(record *dungeons.DungeonInstance) {
	if record == nil {
		return
	}
	roomSet := map[string]bool{}
	for _, id := range record.RoomIDs {
		roomSet[id] = true
	}
	for _, cid := range record.Occupants {
		char, err := g.Facade.CharactersService().FindByID(cid)
		if err != nil || char == nil {
			continue
		}
		if !roomSet[char.CurrentRoomID] {
			continue
		}
		room, rerr := g.Facade.RoomsService().FindByID(char.CurrentRoomID)
		if rerr != nil || room == nil {
			continue
		}
		if room.IsCharacterInRoom(cid) {
			continue
		}
		if err := room.AddCharacter(cid); err == nil {
			_ = g.Facade.RoomsService().Update(room.ID, room)
		}
	}
}

func (g *Game) expireDungeonRecord(record *dungeons.DungeonInstance) {
	if record == nil || g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return
	}
	svc := g.Facade.DungeonInstancesService()
	instanceID := record.ID

	// Non-existent characters and characters already outside this instance must
	// never block expiration. Prune them from the persisted record first.
	if g.pruneDungeonRecordOccupants(record) {
		if err := svc.Update(record); err != nil {
			log.WithError(err).WithField("instance", instanceID).Warn("dungeon runtime: failed to persist pruned occupants")
			return
		}
	}

	roomSet := make(map[string]bool, len(record.RoomIDs))
	for _, id := range record.RoomIDs {
		roomSet[id] = true
	}
	startID := service.ResolveStartRoomID(g.Facade.ServerSettingsService(), g.Facade.RoomsService())
	returns := make(map[string]string, len(record.ReturnRooms))
	for cid, roomID := range record.ReturnRooms {
		returns[cid] = roomID
	}
	type expiryMove struct {
		char *characters.Character
		dest string
	}
	moves := make([]expiryMove, 0, len(record.Occupants))
	for _, cid := range record.Occupants {
		char, err := g.Facade.CharactersService().FindByID(cid)
		if err != nil || char == nil {
			continue
		}
		dest := strings.TrimSpace(returns[cid])
		if dest != "" {
			if room, rerr := g.Facade.RoomsService().FindByID(dest); rerr != nil || room == nil || roomSet[dest] {
				dest = ""
			}
		}
		if dest == "" {
			dest = startID
		}
		if dest == "" || roomSet[dest] {
			log.WithFields(log.Fields{
				"characterID": cid,
				"instance":    instanceID,
			}).Warn("dungeon runtime: no safe destination to expire dungeon; keeping instance active for retry")
			return
		}
		moves = append(moves, expiryMove{char: char, dest: dest})
	}

	// Relocate only after every occupant has a valid destination, so a blocked
	// character does not leave the instance half-evicted in the common case.
	evicted := make([]string, 0, len(moves))
	for _, move := range moves {
		if move.char.CurrentRoomID == move.dest {
			g.noteDungeonLeave(move.char.ID)
			evicted = append(evicted, move.char.ID)
			continue
		}
		// RelocateCharacter triggers noteDungeonLeave through the adapter, which
		// may rewrite the record while we iterate; the fresh read below wins.
		if _, ok := g.RelocateCharacter(move.char, move.char.BelongsUserID, move.dest); !ok {
			log.WithFields(log.Fields{
				"characterID": move.char.ID,
				"instance":    instanceID,
				"destination": move.dest,
			}).Warn("dungeon runtime: could not evict character; keeping instance active for retry")
			return
		}
		evicted = append(evicted, move.char.ID)
	}

	fresh, err := svc.FindByID(instanceID)
	if err != nil || fresh == nil {
		log.WithError(err).WithField("instance", instanceID).Warn("dungeon runtime: could not reload instance after expiration")
		return
	}
	if fresh.Status == dungeons.InstanceStatusClosed {
		if !g.dungeonCleanupNeeded(fresh) {
			return
		}
		// The close path left rooms behind; finish that cleanup without
		// rewriting the status.
		g.cleanupDungeonRecord(fresh)
		return
	}
	if fresh.Status != dungeons.InstanceStatusActive {
		return
	}
	// Normally the adapter already removed every evicted character. Clear any
	// leftovers in case the live manager was not hydrated for this record.
	for _, cid := range evicted {
		fresh.Occupants = removeString(fresh.Occupants, cid)
		if fresh.ReturnRooms != nil {
			delete(fresh.ReturnRooms, cid)
		}
	}
	fresh.Status = dungeons.InstanceStatusExpired
	if err := svc.Update(fresh); err != nil {
		log.WithError(err).WithField("instance", instanceID).Warn("dungeon runtime: failed to mark instance expired")
		return
	}
	g.cleanupDungeonRecord(fresh)
}

// expireDungeonInstances is called from the game tick. It marks TTL-expired
// instances and cleans their rooms.
func (g *Game) expireDungeonInstances(now time.Time) {
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return
	}
	rows, err := g.Facade.DungeonInstancesService().Active()
	if err != nil {
		return
	}
	for _, record := range rows {
		if record == nil || record.Status != dungeons.InstanceStatusActive {
			continue
		}
		if record.ExpiresAt.IsZero() || now.Before(record.ExpiresAt) {
			continue
		}
		g.expireDungeonRecord(record)
	}
}

// DungeonInstancesInfo lists active instances for the dungeon list command.
func (g *Game) DungeonList() ([]def.DungeonInstanceInfo, error) {
	if g == nil || g.Facade == nil || g.Facade.DungeonInstancesService() == nil {
		return nil, dungeonErr(500, "dungeon runtime is unavailable")
	}
	rows, err := g.activeDungeonRecords(time.Now().UTC())
	if err != nil {
		return nil, err
	}
	out := make([]def.DungeonInstanceInfo, 0, len(rows))
	for _, row := range rows {
		out = append(out, def.DungeonInstanceInfo{
			ID:          row.ID,
			DungeonID:   row.DungeonID,
			EntryRoomID: row.EntryRoomID,
			Occupants:   len(row.Occupants),
			ExpiresAt:   row.ExpiresAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
