package combat

import (
	"testing"

	entities "github.com/talesmud/talesmud/pkg/entities"
	combatentity "github.com/talesmud/talesmud/pkg/entities/combat"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/skills"
)

func npcBehaviorTestFixture(t *testing.T) (*Engine, *combatentity.CombatInstance, *npc.NPC) {
	t.Helper()
	prev := skills.AllSkills()
	skills.LoadFromDB([]*skills.Skill{{
		Entity:         &entities.Entity{ID: "test_npc_bolt"},
		Name:           "Test Bolt",
		ResourceType:   skills.ResourceCooldown,
		CooldownRounds: 1,
		Target:         skills.TargetEnemy,
		Effect:         skills.EffectDamage,
		BasePower:      10,
		ScalingFactor:  0.5,
	}})
	t.Cleanup(func() { skills.LoadFromDB(prev) })

	engine := NewEngine(NewManager(), DefaultConfig())
	instance := engine.Manager.CreateInstance("room")
	instance.State = combatentity.CombatStateActive
	instance.Players = []combatentity.CombatantRef{{
		ID: "hero", Type: combatentity.CombatantTypePlayer, Name: "Hero",
		IsAlive: true, MaxHP: 100, CurrentHP: 100,
	}}
	entity := &npc.NPC{
		Entity:           &entities.Entity{ID: "caster"},
		Name:             "Caster",
		Level:            3,
		MaxHitPoints:     40,
		CurrentHitPoints: 40,
		EnemyTrait:       &npc.EnemyTrait{},
		Behavior: &npc.Behavior{
			Abilities: []npc.BehaviorAbility{{ID: "test_npc_bolt", Cooldown: 3, Range: 1}},
		},
	}
	ref := engine.CreateCombatantFromNPC(entity)
	instance.Enemies = []combatentity.CombatantRef{ref}
	engine.BuildTurnOrder(instance)
	return engine, instance, entity
}

func TestChooseNPCSkillUsesEquippedBehaviorAbility(t *testing.T) {
	engine, instance, entity := npcBehaviorTestFixture(t)
	enemy := instance.GetEnemyByID("caster")
	if enemy == nil {
		t.Fatal("missing enemy combatant")
	}
	if got := enemy.EquippedSkills; len(got) != 1 || got[0] != "test_npc_bolt" {
		t.Fatalf("behavior abilities not equipped: %v", got)
	}

	skillID, targetID, ok := engine.ChooseNPCSkill(instance, enemy, entity)
	if !ok || skillID != "test_npc_bolt" || targetID != "hero" {
		t.Fatalf("choose skill = %q,%q,%v", skillID, targetID, ok)
	}

	enemy.SkillCooldowns = map[string]int{"test_npc_bolt": 1}
	if _, _, ok := engine.ChooseNPCSkill(instance, enemy, entity); ok {
		t.Fatal("cooldown must skip the ability")
	}

	enemy.SkillCooldowns = nil
	entity.EnemyTrait.FleeThreshold = 0.75
	enemy.CurrentHP = 10
	if _, _, ok := engine.ChooseNPCSkill(instance, enemy, entity); ok {
		t.Fatal("flee threshold must win over an ability")
	}
}

func TestNPCBehaviorAbilityCastsAndOverridesCooldown(t *testing.T) {
	engine, instance, entity := npcBehaviorTestFixture(t)
	enemy := instance.GetEnemyByID("caster")
	result := engine.ProcessSkill(instance, "caster", "test_npc_bolt", "hero")
	if !result.Success {
		t.Fatalf("cast failed: %+v", result)
	}
	if result.TotalDamage <= 0 {
		t.Fatalf("expected damage, got %+v", result)
	}
	engine.ApplyNPCSkillCooldown(instance, "caster", "test_npc_bolt", 3)
	enemy = instance.GetEnemyByID("caster")
	if got := enemy.SkillCooldowns["test_npc_bolt"]; got != 3 {
		t.Fatalf("behavior cooldown = %d, want 3", got)
	}
	if player := instance.GetPlayerByID("hero"); player == nil || player.CurrentHP >= 100 {
		t.Fatalf("skill did not damage player: %+v", player)
	}

	entity.Behavior.Abilities[0].ID = "missing_skill"
	enemy.EquippedSkills = entity.Behavior.AbilityIDs()
	if _, _, ok := engine.ChooseNPCSkill(instance, enemy, entity); ok {
		t.Fatal("unknown ability ids must be skipped")
	}
}
