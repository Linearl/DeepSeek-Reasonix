package instances

import (
	"os"

	"github.com/wailsapp/wails/v2/pkg/options"
)

// SingleInstanceLock 构造 wails 单实例锁配置。第二个实例的回调由 main 注入
// （传 App.secondInstanceLaunch 方法值）——本包不回引 main。
func SingleInstanceLock(onSecondInstanceLaunch func()) *options.SingleInstanceLock {
	// Allow contributors to run a dev build alongside the installed app.
	// Set REASONIX_DEV=1 to skip the single-instance lock.
	if os.Getenv("REASONIX_DEV") != "" {
		return nil
	}
	return &options.SingleInstanceLock{
		UniqueId: SingleInstanceID(),
		OnSecondInstanceLaunch: func(options.SecondInstanceData) {
			onSecondInstanceLaunch()
		},
	}
}
