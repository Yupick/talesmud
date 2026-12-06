package game

import npc "github.com/talesmud/talesmud/pkg/entities/npcs"

// applyNPCStateEvent moves an NPC through its authored behavior state machine.
// A missing transition, a nil behavior, or an empty result falls back to the
// legacy runtime transition so authored content can never wedge an NPC.
func applyNPCStateEvent(n *npc.NPC, event, fallback string) {
	if n == nil {
		return
	}
	from := n.State
	if from == "" {
		from = npc.StateIdle
	}
	if next, ok := n.Behavior.NextState(from, event); ok && next != "" {
		n.State = next
		return
	}
	n.State = fallback
}
