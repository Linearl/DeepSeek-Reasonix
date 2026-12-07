package desktopremote

import (
	"context"
	"time"
)

// tl2065 续段 A（scca）自 root remote_tab.go 迁入（轻宿主注入形态）：
// 原 commandContext(a *App) 仅消费 a.bootContext()，迁包后改为显式传入
// ctx（root 调用方传 a.bootContext()）。超时语义逐字节未动：boot ctx 为 nil
// 时退回 Background，统一 15s 上界，防止卡死的隧道挂住绑定调用。
const commandContextTimeout = 15 * time.Second

// CommandContext bounds one proxied command. Boot context when available;
// the timeout keeps a wedged tunnel from hanging the binding call.
func CommandContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, commandContextTimeout)
}
