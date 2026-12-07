package main

import "fmt"

// remote_model_settings.go — tl2070 波2 余段：credentialProxy 方法
// （proxyUpstream/routes 依赖，credProxy 域）。协议核（status/request/
// snapshot 应用/upgradeHint 常量）已迁 internal/desktop/remote/
// model_settings.go；main 经 remote_shims.go 别名引用。

func (p *credentialProxy) validateModelSettingsOfferCapacity(up proxyUpstream) error {
	if up.offerID == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	offers := map[string]bool{}
	for _, route := range p.routes {
		if route.scope != up.scope {
			continue
		}
		if route.holds[up.offerID] {
			return nil
		}
		for id := range route.holds {
			offers[id] = true
		}
	}
	if len(offers) >= 64 {
		return fmt.Errorf("too many unacknowledged model settings offers for this session")
	}
	return nil
}
