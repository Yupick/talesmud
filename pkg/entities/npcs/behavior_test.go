package npc

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParseBehaviorNormalizesAndDropsBlankRows(t *testing.T) {
	raw := json.RawMessage(`{
		"stateMachine": [
			{"from": " Idle ", "event": " Aggro ", "to": " Combat "},
			{"from": "", "event": "aggro", "to": "combat"},
			{"from": "combat", "event": "target_lost", "to": "idle"}
		],
		"aggro": {"radius": -3, "conditions": [" night ", ""]},
		"abilities": [
			{"id": " bite ", "cooldown": -1, "range": -2},
			{"id": "", "cooldown": 2, "range": 1},
			{"id": "howl", "cooldown": 3, "range": 1}
		]
	}`)
	behavior, err := ParseBehavior(raw)
	if err != nil {
		t.Fatalf("parse behavior: %v", err)
	}
	if behavior == nil {
		t.Fatal("expected behavior")
	}
	if got, want := behavior.StateMachine, []BehaviorTransition{
		{From: "idle", Event: "aggro", To: "combat"},
		{From: "combat", Event: "target_lost", To: "idle"},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("transitions = %+v, want %+v", got, want)
	}
	if behavior.Aggro.Radius != 0 {
		t.Fatalf("negative radius must clamp to zero, got %d", behavior.Aggro.Radius)
	}
	if got, want := behavior.Aggro.Conditions, []string{"night"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("conditions = %v, want %v", got, want)
	}
	if got, want := behavior.Abilities, []BehaviorAbility{
		{ID: "bite", Cooldown: 0, Range: 0},
		{ID: "howl", Cooldown: 3, Range: 1},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("abilities = %+v, want %+v", got, want)
	}
}

func TestParseBehaviorLegacyPayloads(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`[]`), json.RawMessage(`[{"from":"idle"}]`)} {
		behavior, err := ParseBehavior(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if behavior != nil {
			t.Fatalf("expected no behavior for legacy payload %s, got %+v", raw, behavior)
		}
	}
	if _, err := ParseBehavior(json.RawMessage(`{"stateMachine":`)); err == nil {
		t.Fatal("expected malformed object to return an error")
	}
}

func TestBehaviorNextStateAndAbilityLookup(t *testing.T) {
	behavior := (&Behavior{
		StateMachine: []BehaviorTransition{
			{From: "Idle", Event: "Aggro", To: "Combat"},
			{From: "combat", Event: "target_lost", To: "idle"},
		},
		Aggro: BehaviorAggro{Radius: 4},
		Abilities: []BehaviorAbility{
			{ID: "bite", Cooldown: 2},
			{ID: "bite", Cooldown: 9},
			{ID: "howl", Cooldown: 5},
		},
	}).Normalize()

	if next, ok := behavior.NextState("idle", "AGGRO"); !ok || next != "combat" {
		t.Fatalf("idle+aggro = %q,%v", next, ok)
	}
	if next, ok := behavior.NextState("combat", "target_lost"); !ok || next != "idle" {
		t.Fatalf("combat+target_lost = %q,%v", next, ok)
	}
	if _, ok := behavior.NextState("combat", "aggro"); ok {
		t.Fatal("unexpected transition")
	}
	if got := behavior.EffectiveAggroRadius(2); got != 4 {
		t.Fatalf("radius = %d, want 4", got)
	}
	if got, want := behavior.AbilityIDs(), []string{"bite", "howl"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ability ids = %v, want %v", got, want)
	}
	ability, ok := behavior.AbilityByID("BITE")
	if !ok || ability.Cooldown != 2 {
		t.Fatalf("ability lookup = %+v,%v", ability, ok)
	}
}

func TestBehaviorCloneIsIndependent(t *testing.T) {
	original := &Behavior{
		StateMachine: []BehaviorTransition{{From: "idle", Event: "aggro", To: "combat"}},
		Aggro:        BehaviorAggro{Conditions: []string{"night"}},
		Abilities:    []BehaviorAbility{{ID: "bite"}},
	}
	clone := original.Clone()
	clone.StateMachine[0].To = "fleeing"
	clone.Aggro.Conditions[0] = "day"
	clone.Abilities[0].ID = "howl"

	if original.StateMachine[0].To != "combat" || original.Aggro.Conditions[0] != "night" || original.Abilities[0].ID != "bite" {
		t.Fatalf("clone mutated original: %+v", original)
	}
}
