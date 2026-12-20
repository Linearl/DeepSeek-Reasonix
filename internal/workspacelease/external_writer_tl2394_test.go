package workspacelease

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tl2394 隔离复测：同路径写租约的保护范围边界。复核退回意见指出「外部
// 编辑器不受同一租约约束」——租约串行的是走 HoldWriteForPaths 的 RX 写者，
// 不取租约的外部写者（裸 os.WriteFile）随时可改字节；RX 侧对外部改动的
// 检测由写工具自身的身份/快照校验承担（见 builtin/agent 包同名复测文件）。
//
// W1 外部写者穿透（×1，确定性）。owner 持有目标路径的文件级写租约期间，
// 裸磁盘写成功且字节生效——租约对外部写者无效（这不是缺陷而是租约的
// 作用域定义：它只约束同仓写者）。
func TestTL2394LeaseDoesNotCoverAnExternalWriter(t *testing.T) {
	root, locks := t.TempDir(), t.TempDir()
	owner, err := New(root, locks, nil)
	if err != nil {
		t.Fatal(err)
	}
	owner.BeginRun()
	defer owner.EndRun()

	path := filepath.Join(root, "leased.txt")
	if err := os.WriteFile(path, []byte("标题\n甲\n尾注\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := owner.HoldWriteForPath(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// 外部编辑器在租约持有期间落盘：无阻塞、无报错、字节生效。
	if err := os.WriteFile(path, []byte("标题\n甲\n尾注B\n"), 0o644); err != nil {
		t.Fatalf("an external writer must not be stopped by the lease: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "标题\n甲\n尾注B\n" {
		t.Fatalf("external write did not land: %q", got)
	}
}

// W2 同路径两 RX 写者互斥（×1，确定性）。ownerA 持锁时 ownerB 的
// HoldWriteForPath 在短超时内拿不到；释放后可拿。这是「同路径不同 RX
// 写者」与「外部写者」差异的租约侧对照：前者被串行化，后者穿透。
func TestTL2394SamePathRXWritersSerializeOnTheLease(t *testing.T) {
	root, locks := t.TempDir(), t.TempDir()
	first, err := New(root, locks, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(root, locks, nil)
	if err != nil {
		t.Fatal(err)
	}
	first.BeginRun()
	defer first.EndRun()
	second.BeginRun()
	defer second.EndRun()

	path := filepath.Join(root, "contended.txt")
	release, err := first.HoldWriteForPath(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	_, err = second.HoldWriteForPath(ctx, path)
	cancel()
	if err == nil {
		release()
		t.Fatal("a second RX writer must not take the same path hold while it is leased")
	}

	release()
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	release2, err := second.HoldWriteForPath(ctx2, path)
	cancel2()
	if err != nil {
		t.Fatalf("after release the path must be acquirable: %v", err)
	}
	release2()
}
