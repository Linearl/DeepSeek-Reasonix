package main

// Bound to the persisted tab state, not the end-of-turn notice card: that card
// renders once per finished turn, so a session reopened while still awaiting
// delivery would otherwise have no exit (#9036).





// awaitingDelivery reports the state the accept action is bound to.
func awaitingDelivery(tab *WorkspaceTab) bool {
	return tab != nil && tab.ActivityStatus == topicStatusAwaitingDelivery
}
