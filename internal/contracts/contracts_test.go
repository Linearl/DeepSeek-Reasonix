package contracts

import (
	"testing"
	"time"

	"reasonix/internal/netclient"
	"reasonix/internal/store"
)

// 契约等值守护（tl2289）：门面委托与实现包直调必须等值。实现包改签名或
// 漂移行为时本测试先红，防止「契约面静默分叉」。

func TestNetFactoryDelegates(t *testing.T) {
	valid := netclient.ProxySpec{Mode: netclient.ModeOff}
	client, err := Net.NewHTTPClient(valid, TransportOptions{DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("Net.NewHTTPClient(valid) err = %v, want nil", err)
	}
	if client == nil {
		t.Fatal("Net.NewHTTPClient(valid) client = nil, want non-nil")
	}
	direct, err := netclient.NewHTTPClient(valid, netclient.TransportOptions{DialTimeout: 3 * time.Second})
	if err != nil || direct == nil {
		t.Fatalf("netclient.NewHTTPClient(valid) = %v, %v; want non-nil client, nil err", direct, err)
	}

	// 非法 spec：门面错误与实现包直调逐字等值。
	invalid := netclient.ProxySpec{Mode: netclient.ModeCustom}
	_, facadeErr := Net.NewHTTPClient(invalid, TransportOptions{})
	_, directErr := netclient.NewHTTPClient(invalid, netclient.TransportOptions{})
	if facadeErr == nil || directErr == nil {
		t.Fatalf("invalid spec errs: facade=%v direct=%v, want both non-nil", facadeErr, directErr)
	}
	if facadeErr.Error() != directErr.Error() {
		t.Fatalf("invalid spec err drift:\n facade=%q\n direct=%q", facadeErr.Error(), directErr.Error())
	}

	dialer, err := Net.NewStreamDialer(valid)
	if err != nil || dialer == nil {
		t.Fatalf("Net.NewStreamDialer(valid) = %v, %v; want non-nil dialer, nil err", dialer, err)
	}
	if _, ok := dialer.(netclient.StreamDialer); !ok {
		t.Fatal("Net.NewStreamDialer result no longer satisfies netclient.StreamDialer (alias drift)")
	}
}

func TestNetConstantForwarding(t *testing.T) {
	pairs := map[string]struct{ facade, direct string }{
		"ModeAuto":   {ModeAuto, netclient.ModeAuto},
		"ModeEnv":    {ModeEnv, netclient.ModeEnv},
		"ModeCustom": {ModeCustom, netclient.ModeCustom},
		"ModeOff":    {ModeOff, netclient.ModeOff},
	}
	for name, p := range pairs {
		if p.facade != p.direct {
			t.Fatalf("%s drifted: facade=%q direct=%q", name, p.facade, p.direct)
		}
	}
}

func TestSessionLayoutDelegates(t *testing.T) {
	sp := t.TempDir() + string('/') + "sess-1"
	slug := "abc123"
	cases := map[string]struct{ facade, direct string }{
		"SessionCheckpointDir": {Sessions.SessionCheckpointDir(sp), store.SessionCheckpointDir(sp)},
		"SessionRecoveryState": {Sessions.SessionRecoveryState(sp), store.SessionRecoveryState(sp)},
		"SessionEventLog":      {Sessions.SessionEventLog(sp), store.SessionEventLog(sp)},
		"SessionLeaseInfo":     {Sessions.SessionLeaseInfo(sp), store.SessionLeaseInfo(sp)},
		"SessionLeaseLock":     {Sessions.SessionLeaseLock(sp), store.SessionLeaseLock(sp)},
		"RemoteServePortName":  {Sessions.RemoteServePortName(slug), store.RemoteServePortName(slug)},
		"RemoteServeTokenName": {Sessions.RemoteServeTokenName(slug), store.RemoteServeTokenName(slug)},
	}
	for name, c := range cases {
		if c.facade != c.direct {
			t.Fatalf("%s drifted: facade=%q direct=%q", name, c.facade, c.direct)
		}
	}

	if got := Sessions.IsSessionTranscriptName("x.jsonl"); got != store.IsSessionTranscriptName("x.jsonl") {
		t.Fatal("IsSessionTranscriptName drifted between facade and store")
	}
	if !Sessions.IsSessionTranscriptName("x.jsonl") {
		t.Fatal("IsSessionTranscriptName(\"x.jsonl\") = false, want true (protocol drift)")
	}
}

func TestSessionLayoutConstantForwarding(t *testing.T) {
	if SessionEventLogSuffix != store.SessionEventLogSuffix {
		t.Fatalf("SessionEventLogSuffix drifted: facade=%q direct=%q", SessionEventLogSuffix, store.SessionEventLogSuffix)
	}
	if SessionEventLogZstSuffix != store.SessionEventLogZstSuffix {
		t.Fatalf("SessionEventLogZstSuffix drifted: facade=%q direct=%q", SessionEventLogZstSuffix, store.SessionEventLogZstSuffix)
	}
}
