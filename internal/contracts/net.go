package contracts

import (
	"net/http"

	"reasonix/internal/netclient"
)

// 代理模式常量，转发自 netclient（真相源仍在实现包）。
const (
	ModeAuto   = netclient.ModeAuto
	ModeEnv    = netclient.ModeEnv
	ModeCustom = netclient.ModeCustom
	ModeOff    = netclient.ModeOff
)

// ProxySpec 是已解析的代理配置（别名转发 netclient.ProxySpec）。
type ProxySpec = netclient.ProxySpec

// TransportOptions 让调用方在共享代理行为的同时保留既有网络超时（别名转发）。
type TransportOptions = netclient.TransportOptions

// StreamDialer 在与 HTTP 相同的代理策略下打开原始 TCP 流（别名转发），
// 是非 HTTP 协议（SSH）的拨号缝。
type StreamDialer = netclient.StreamDialer

// NetFactory 是前端消费代理网络能力的构造契约：按 ProxySpec 构造共享
// 代理策略的 HTTP 客户端与流拨号器。前端不直接 import netclient。
type NetFactory interface {
	// NewHTTPClient 按代理策略构造 *http.Client。
	NewHTTPClient(spec ProxySpec, opts TransportOptions) (*http.Client, error)
	// NewStreamDialer 按代理策略构造流拨号器（SSH 等非 HTTP 协议用）。
	NewStreamDialer(spec ProxySpec) (StreamDialer, error)
}

// netclientFactory 把 netclient 包级构造函数适配成 NetFactory。
type netclientFactory struct{}

func (netclientFactory) NewHTTPClient(spec ProxySpec, opts TransportOptions) (*http.Client, error) {
	return netclient.NewHTTPClient(spec, opts)
}

func (netclientFactory) NewStreamDialer(spec ProxySpec) (StreamDialer, error) {
	return netclient.NewStreamDialer(spec)
}

// Net 是进程内默认网络工厂；装配与测试可整体替换（替换须在测试内 defer 还原）。
var Net NetFactory = netclientFactory{}
