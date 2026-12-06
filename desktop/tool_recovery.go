package main

import (
	"context"

	"reasonix/internal/control"
)

type toolRecoveryController interface {
	ToolRecoverySnapshot() control.ToolRecoverySnapshot
	ResolveToolRecovery(context.Context, control.ToolRecoveryRequest) (control.ToolRecoverySnapshot, error)
}






