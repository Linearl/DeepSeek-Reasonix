//go:build !darwin && !windows

package workspace

// 迁移自根（tl2013 补做·包142 F1-W1 workspace 平台族整族原子迁，权威=包143手术前置调研交付二；
// 分层归属=域服务——族内零 App 方法/宿主回调，唯一接缝为 var 测试缝）。任务 855 铁律
// （删除必须经平台回收站 API，禁 rm 回退）与 #8770（单递归句柄）注释随符号走。

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// trashPlatformPaths moves entries to the freedesktop trash via `gio trash`
// (GVFS). When gio is absent the operation fails closed — no rm fallback,
// the recycle-bin semantic must not degrade into an unrecoverable delete.
func trashPlatformPaths(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	gio, err := exec.LookPath("gio")
	if err != nil {
		return fmt.Errorf("gio is required to move entries to the trash: %w", err)
	}
	var failures []string
	for _, p := range paths {
		if out, cmdErr := exec.Command(gio, "trash", "--", p).CombinedOutput(); cmdErr != nil {
			detail := strings.TrimSpace(string(out))
			if detail == "" {
				detail = cmdErr.Error()
			}
			failures = append(failures, fmt.Sprintf("%s: %s", p, detail))
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}
