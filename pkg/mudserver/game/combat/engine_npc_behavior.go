package combat

import (
	"github.com/talesmud/talesmud/pkg/entities/combat"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/skills"
)

// ChooseNPCSkill returns the first ready authored ability whose skill is
// available. Unknown ids, player class-kit skills, cooldowns, missing
// resources, and a pending flee all skip the ability so the legacy AI runs.
func (e *Engine) ChooseNPCSkill(instance *combat.CombatInstance, npcCombatant *combat.CombatantRef, npcEntity *npc.NPC) (skillID, targetID string, ok bool) {
	if e == nil || instance == nil || npcCombatant == nil || npcEntity == nil || npcEntity.Behavior == nil || !npcCombatant.IsAlive {
		return "", "", false
	}
	actor := instance.GetCombatantByID(npcCombatant.ID)
	if actor == nil {
		actor = npcCombatant
	}
	if actor.CurrentHP <= 0 || actor.HasFled {
		return "", "", false
	}
	if npcEntity.EnemyTrait != nil && npcEntity.EnemyTrait.FleeThreshold > 0 && actor.MaxHP > 0 {
		if float64(actor.CurrentHP)/float64(actor.MaxHP) <= npcEntity.EnemyTrait.FleeThreshold {
			return "", "", false
		}
	}

	enemyTarget := lowestHPPlayerTarget(instance)
	for _, ability := range npcEntity.Behavior.Abilities {
		skill := skills.SkillByID(ability.ID)
		if skill == nil || skill.Kit != "" {
			continue
		}
		if actor.SkillCooldowns != nil && actor.SkillCooldowns[ability.ID] > 0 {
			continue
		}
		if skill.ResourceType == skills.ResourceMana && actor.CurrentMana < skill.ManaCost {
			continue
		}

		switch skill.Target {
		case skills.TargetSelf, skills.TargetAlly:
			return ability.ID, actor.ID, true
		case skills.TargetEnemy, skills.TargetAllEnemies, "":
			if enemyTarget != "" {
				return ability.ID, enemyTarget, true
			}
		default:
			continue
		}
	}
	return "", "", false
}

// ApplyNPCSkillCooldown overrides the skill's default cooldown with the
// behavior row's round count. A zero authored cooldown keeps the skill default.
func (e *Engine) ApplyNPCSkillCooldown(instance *combat.CombatInstance, actorID, skillID string, cooldown int) {
	if e == nil || instance == nil || cooldown <= 0 || actorID == "" || skillID == "" {
		return
	}
	actor := instance.GetCombatantByID(actorID)
	if actor == nil {
		return
	}
	if actor.SkillCooldowns == nil {
		actor.SkillCooldowns = make(map[string]int)
	}
	actor.SkillCooldowns[skillID] = cooldown
	e.UpdateCombatant(instance, actor)
}

func lowestHPPlayerTarget(instance *combat.CombatInstance) string {
	if instance == nil {
		return ""
	}
	var target *combat.CombatantRef
	lowestHPPercent := 2.0
	for i := range instance.Players {
		player := &instance.Players[i]
		if !player.IsAlive || player.HasFled || player.MaxHP <= 0 {
			continue
		}
		hpPercent := float64(player.CurrentHP) / float64(player.MaxHP)
		if hpPercent < lowestHPPercent {
			lowestHPPercent = hpPercent
			target = player
		}
	}
	if target == nil {
		return ""
	}
	return target.ID
}
