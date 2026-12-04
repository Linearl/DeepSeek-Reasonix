package main

// kvMap 把 k1,v1,k2,v2… 交错切片摊平成查找 map（根包测试助手；tl1942 批次A：
// 原随 startup_metrics_test.go 迁入 boot 包，根包 launch_context 等测试仍需要，
// 两处各自保留包内私有副本）。
func kvMap(kv []any) map[any]any {
	out := make(map[any]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}
