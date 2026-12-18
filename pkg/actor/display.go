package actor

// Names shown for an actor that has no name of its own. One table for every
// view (comments, status history, claims, the agent tab, the activity feed),
// so the same actor reads the same everywhere.
const (
	// DisplayOwner is how the signed-in person is shown to themselves.
	DisplayOwner = "you"
	// DisplaySystem is how background work (schedules, webhooks, workflows) is shown.
	DisplaySystem = "system"
	// DisplayAgent is an agent that recorded no name; its token id is opaque
	// and not worth showing.
	DisplayAgent = "agent"
	// DisplayUnknown is an entry with no actor type and no id at all.
	DisplayUnknown = "unknown"
)

// DisplayName is the one answer to "who is this" for a timeline or a badge:
//
//   - a stored name always wins (agents and tokens have one);
//   - user: "you" (the product is single-owner);
//   - system: "system";
//   - agent without a name: "agent";
//   - no type: an entry written before actors were recorded. Before the actor
//     type existed, MCP agents and the owner were stored the same way (no
//     type, the tenant id), so it cannot be told who acted: "unknown". Records
//     where a missing type is known to be the owner use DisplayNameOwnerDefault;
//   - any other type string: the id, as the last resort, or "unknown" when
//     there is no id either.
func DisplayName(t Type, name, id string) string {
	if name != "" {
		return name
	}
	switch t {
	case TypeUser:
		return DisplayOwner
	case TypeSystem:
		return DisplaySystem
	case TypeAgent:
		return DisplayAgent
	}
	if t != "" && id != "" {
		return id
	}
	return DisplayUnknown
}

// DisplayNameOwnerDefault is DisplayName for records where a missing type is
// known to be the owner: comments written in the web UI before authors had a
// type. It is explicit so that history entries, where the same gap hides agent
// actions, never get it by accident.
func DisplayNameOwnerDefault(t Type, name, id string) string {
	if t == "" {
		t = TypeUser
	}
	return DisplayName(t, name, id)
}
