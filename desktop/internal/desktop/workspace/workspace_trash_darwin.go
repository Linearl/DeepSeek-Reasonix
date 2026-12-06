//go:build darwin && cgo

package workspace

// 迁移自根（tl2013 补做·包142 F1-W1 workspace 平台族整族原子迁，权威=包143手术前置调研交付二；
// 分层归属=域服务——族内零 App 方法/宿主回调，唯一接缝为 var 测试缝）。任务 855 铁律
// （删除必须经平台回收站 API，禁 rm 回退）与 #8770（单递归句柄）注释随符号走。

/*
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>

int reasonix_trash_path(const char *path, char **error_message);
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"
)

// trashPlatformPaths moves every path to the macOS Trash via
// NSFileManager trashItemAtURL — one call per path, failures aggregated.
func trashPlatformPaths(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	var failures []string
	for _, p := range paths {
		if err := darwinTrashOne(p); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", p, err.Error()))
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func darwinTrashOne(path string) error {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var cerr *C.char
	if code := C.reasonix_trash_path(cpath, &cerr); code != 0 {
		defer func() {
			if cerr != nil {
				C.free(unsafe.Pointer(cerr))
			}
		}()
		if cerr != nil {
			return fmt.Errorf("%s", C.GoString(cerr))
		}
		return errors.New("trashItemAtURL failed")
	}
	return nil
}
