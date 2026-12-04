package config

import (
	"strings"
	"testing"
)

// tl2001 验收 3（破坏即红）：冷却时间拨盘 1..720 h，0 = 内置默认（144h），
// 越界值显式报错不静默——若实现改成静默钳制吞掉越界值，本测试即红。
func TestSetColdBatchCompactIdleHours(t *testing.T) {
	c := &Config{}

	// 0 = 回到内置默认（存储 0，读数走 Effective 的默认分支）。
	if err := c.SetColdBatchCompactIdleHours(0); err != nil {
		t.Fatalf("0 must mean built-in default: %v", err)
	}
	if c.Agent.ColdBatchCompactIdleHours != 0 {
		t.Fatalf("stored = %d, want 0 (default marker)", c.Agent.ColdBatchCompactIdleHours)
	}

	// 带内合法：下界 1、上界 720、中位 144。
	for _, hours := range []int{1, 144, 720} {
		if err := c.SetColdBatchCompactIdleHours(hours); err != nil {
			t.Fatalf("set %dh: %v", hours, err)
		}
		if c.Agent.ColdBatchCompactIdleHours != hours {
			t.Fatalf("stored = %d, want %d", c.Agent.ColdBatchCompactIdleHours, hours)
		}
	}

	// 越界显式报错，且文案带边界（设置面能解释为什么拒绝）。
	for _, hours := range []int{-1, 721} {
		err := c.SetColdBatchCompactIdleHours(hours)
		if err == nil {
			t.Fatalf("%dh must be refused loudly", hours)
		}
		if !strings.Contains(err.Error(), "720") {
			t.Fatalf("error must name the upper bound, got: %v", err)
		}
	}

	// Effective 读数：0=默认 144h；存储值原样跟随（筛选阈值跟随拨盘）。
	zero := &Config{}
	if got := ColdBatchCompactEffectiveIdleHours(zero); got != ColdBatchCompactIdleHoursDefault {
		t.Fatalf("effective(fresh) = %d, want default %d", got, ColdBatchCompactIdleHoursDefault)
	}
	if got := ColdBatchCompactEffectiveIdleHours(nil); got != ColdBatchCompactIdleHoursDefault {
		t.Fatalf("effective(nil) = %d, want default %d", got, ColdBatchCompactIdleHoursDefault)
	}
	c.Agent.ColdBatchCompactIdleHours = 48
	if got := ColdBatchCompactEffectiveIdleHours(c); got != 48 {
		t.Fatalf("effective(stored 48) = %d, want 48", got)
	}
}

// tl2001 验收 3 附带：体积门限同口径（0 = 内置默认 400 KiB；1 KiB..64 MiB
// 合法，越界显式报错）。
func TestSetColdBatchCompactMinBytes(t *testing.T) {
	c := &Config{}

	if err := c.SetColdBatchCompactMinBytes(0); err != nil {
		t.Fatalf("0 must mean built-in default: %v", err)
	}
	if c.Agent.ColdBatchCompactMinBytes != 0 {
		t.Fatalf("stored = %d, want 0 (default marker)", c.Agent.ColdBatchCompactMinBytes)
	}

	for _, bytes := range []int64{1024, 400 * 1024, 64 << 20} {
		if err := c.SetColdBatchCompactMinBytes(bytes); err != nil {
			t.Fatalf("set %d: %v", bytes, err)
		}
		if c.Agent.ColdBatchCompactMinBytes != bytes {
			t.Fatalf("stored = %d, want %d", c.Agent.ColdBatchCompactMinBytes, bytes)
		}
	}

	for _, bytes := range []int64{-1, 1023, (64 << 20) + 1} {
		if err := c.SetColdBatchCompactMinBytes(bytes); err == nil {
			t.Fatalf("%d bytes must be refused loudly", bytes)
		}
	}

	zero := &Config{}
	if got := ColdBatchCompactEffectiveMinBytes(zero); got != ColdBatchCompactMinBytesDefault {
		t.Fatalf("effective(fresh) = %d, want default %d", got, ColdBatchCompactMinBytesDefault)
	}
	if got := ColdBatchCompactEffectiveMinBytes(nil); got != ColdBatchCompactMinBytesDefault {
		t.Fatalf("effective(nil) = %d, want default %d", got, ColdBatchCompactMinBytesDefault)
	}
	c.Agent.ColdBatchCompactMinBytes = 2 << 20
	if got := ColdBatchCompactEffectiveMinBytes(c); got != 2<<20 {
		t.Fatalf("effective(stored 2MiB) = %d, want %d", got, int64(2<<20))
	}
}
