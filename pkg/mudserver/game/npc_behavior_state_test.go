package game

import (
	"testing"

	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
)

func TestApplyNPCStateEventUsesAuthoredTransition(t *testing.T) {
	n := &npc.NPC{
		State: npc.StateIdle,
		Behavior: &npc.Behavior{StateMachine: []npc.BehaviorTransition{
			{From: npc.StateIdle, Event: npc.BehaviorEventAggro, To: "alert"},
			{From: "alert", Event: npc.BehaviorEventAggro, To: npc.StateCombat},
			{From: npc.StateCombat, Event: npc.BehaviorEventTargetLost, To: npc.StateIdle},
		}},
	}

	applyNPCStateEvent(n, npc.BehaviorEventAggro, npc.StateCombat)
	if n.State != "alert" {
		t.Fatalf("idle+aggro state = %q, want alert", n.State)
	}
	applyNPCStateEvent(n, npc.BehaviorEventAggro, npc.StateCombat)
	if n.State != npc.StateCombat {
		t.Fatalf("alert+aggro state = %q, want combat", n.State)
	}
	applyNPCStateEvent(n, npc.BehaviorEventTargetLost, npc.StateIdle)
	if n.State != npc.StateIdle {
		t.Fatalf("combat+target_lost state = %q, want idle", n.State)
	}
}

func TestApplyNPCStateEventFallsBack(t *testing.T) {
	n := &npc.NPC{State: npc.StatePatrol}
	applyNPCStateEvent(n, npc.BehaviorEventAggro, npc.StateCombat)
	if n.State != npc.StateCombat {
		t.Fatalf("nil behavior fallback = %q, want combat", n.State)
	}

	n.State = npc.StateCombat
	n.Behavior = &npc.Behavior{StateMachine: []npc.BehaviorTransition{
		{From: npc.StateIdle, Event: npc.BehaviorEventAggro, To: "alert"},
	}}
	applyNPCStateEvent(n, npc.BehaviorEventTargetLost, npc.StateIdle)
	if n.State != npc.StateIdle {
		t.Fatalf("missing transition fallback = %q, want idle", n.State)
	}
}
