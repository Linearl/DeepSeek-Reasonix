package main

import "reasonix/internal/event"

// topicStatusAwaitingDelivery is a delivery-check pause, not a recovery pause.
const topicStatusAwaitingDelivery = "awaiting_delivery"
