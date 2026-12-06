package npc

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Runtime NPC states. Content may author other labels, but only these states
// have behavior in the world loop today.
const (
	StateIdle    = "idle"
	StateCombat  = "combat"
	StatePatrol  = "patrol"
	StateFleeing = "fleeing"
	StateDead    = "dead"
)

// Behavior events emitted by the runtime. The client exports the same names.
const (
	BehaviorEventAggro      = "aggro"
	BehaviorEventTargetLost = "target_lost"
)

// Behavior is the typed form of the npcBehavior.js payload. It is intentionally
// small: the client owns authoring; the server owns safe execution.
type Behavior struct {
	StateMachine []BehaviorTransition `json:"stateMachine" bson:"stateMachine"`
	Aggro        BehaviorAggro        `json:"aggro" bson:"aggro"`
	Abilities    []BehaviorAbility    `json:"abilities" bson:"abilities"`
}

// BehaviorTransition maps one event in a source state to a destination state.
type BehaviorTransition struct {
	From  string `json:"from" bson:"from"`
	Event string `json:"event" bson:"event"`
	To    string `json:"to" bson:"to"`
}

// BehaviorAggro carries the authored aggro settings. Radius is expressed in
// rooms; runtime sight is still same-room, so the value is advisory for now.
type BehaviorAggro struct {
	Radius     int      `json:"radius" bson:"radius"`
	Conditions []string `json:"conditions" bson:"conditions"`
}

// BehaviorAbility links an authored ability to a combat skill by id. Cooldown
// is measured in combat rounds (0 uses the skill's own cooldown).
type BehaviorAbility struct {
	ID       string `json:"id" bson:"id"`
	Cooldown int    `json:"cooldown" bson:"cooldown"`
	Range    int    `json:"range" bson:"range"`
}

// ParseBehavior decodes a persisted behavior blob. Empty, null and the legacy
// array form produce no behavior instead of an error, so old templates keep
// spawning. Malformed objects are reported to the caller.
func ParseBehavior(raw json.RawMessage) (*Behavior, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '[' {
		// Older creator builds could persist an empty/array placeholder. It
		// carries no state machine, so treat it as absent.
		return nil, nil
	}
	var b Behavior
	if err := json.Unmarshal(trimmed, &b); err != nil {
		return nil, err
	}
	return b.Normalize(), nil
}

// Normalize returns a defensive copy with trimmed identifiers and safe numeric
// bounds. Blank transition/ability rows are dropped so a malformed row cannot
// put an NPC into an empty state.
func (b *Behavior) Normalize() *Behavior {
	if b == nil {
		return nil
	}
	out := &Behavior{
		StateMachine: make([]BehaviorTransition, 0, len(b.StateMachine)),
		Aggro: BehaviorAggro{
			Radius:     b.Aggro.Radius,
			Conditions: make([]string, 0, len(b.Aggro.Conditions)),
		},
		Abilities: make([]BehaviorAbility, 0, len(b.Abilities)),
	}
	if out.Aggro.Radius < 0 {
		out.Aggro.Radius = 0
	}
	for _, tr := range b.StateMachine {
		from := strings.ToLower(strings.TrimSpace(tr.From))
		event := strings.ToLower(strings.TrimSpace(tr.Event))
		to := strings.ToLower(strings.TrimSpace(tr.To))
		if from == "" || event == "" || to == "" {
			continue
		}
		out.StateMachine = append(out.StateMachine, BehaviorTransition{From: from, Event: event, To: to})
	}
	for _, condition := range b.Aggro.Conditions {
		if condition = strings.TrimSpace(condition); condition != "" {
			out.Aggro.Conditions = append(out.Aggro.Conditions, condition)
		}
	}
	for _, ability := range b.Abilities {
		id := strings.TrimSpace(ability.ID)
		if id == "" {
			continue
		}
		cooldown := ability.Cooldown
		if cooldown < 0 {
			cooldown = 0
		}
		abilityRange := ability.Range
		if abilityRange < 0 {
			abilityRange = 0
		}
		out.Abilities = append(out.Abilities, BehaviorAbility{ID: id, Cooldown: cooldown, Range: abilityRange})
	}
	return out
}

// Clone returns an independent copy for a spawned instance.
func (b *Behavior) Clone() *Behavior {
	if b == nil {
		return nil
	}
	return b.Normalize()
}

// NextState resolves a transition for the given source state and event.
// Matching is case-insensitive; returned states are normalized to lower case.
func (b *Behavior) NextState(from, event string) (string, bool) {
	if b == nil {
		return "", false
	}
	from = strings.ToLower(strings.TrimSpace(from))
	event = strings.ToLower(strings.TrimSpace(event))
	if from == "" || event == "" {
		return "", false
	}
	for _, tr := range b.StateMachine {
		if strings.EqualFold(tr.From, from) && strings.EqualFold(tr.Event, event) {
			to := strings.ToLower(strings.TrimSpace(tr.To))
			if to == "" {
				continue
			}
			return to, true
		}
	}
	return "", false
}

// EffectiveAggroRadius returns the behavior radius when authored (>0), else
// the caller's fallback (usually NPCTemplate.AggroRadius).
func (b *Behavior) EffectiveAggroRadius(fallback int) int {
	if b != nil && b.Aggro.Radius > 0 {
		return b.Aggro.Radius
	}
	return fallback
}

// AbilityIDs lists the authored ability ids in order, without blanks or
// duplicates. Combat equips these on the NPC combatant.
func (b *Behavior) AbilityIDs() []string {
	if b == nil || len(b.Abilities) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(b.Abilities))
	ids := make([]string, 0, len(b.Abilities))
	for _, ability := range b.Abilities {
		id := strings.TrimSpace(ability.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// AbilityByID returns the authored ability row for id, if present.
func (b *Behavior) AbilityByID(id string) (BehaviorAbility, bool) {
	if b == nil {
		return BehaviorAbility{}, false
	}
	for _, ability := range b.Abilities {
		if strings.EqualFold(strings.TrimSpace(ability.ID), strings.TrimSpace(id)) {
			return ability, true
		}
	}
	return BehaviorAbility{}, false
}
