package desktopremote

import (
	"encoding/json"
)

// tab_command.go — tl2083 波3 批5：tab 命令通道（POST/GET）自 main
// （binds_remote.go）迁入。超时 ctx 经 BootContext hook（CommandContext 容忍
// nil）；gated 路径的 run-admission 门经 EnsureRemoteModelSettings hook 回壳
// （credProxy 域留 main 判据）。

// TabPost issues a session-fenced POST command for a tab. Goal-resume, compact
// and summarize carry the model-settings admission header (legacy skip sends
// the ungated form); admission generation mismatches retry the whole gate.
func (r *Registry) TabPost(tabID, path string, body map[string]any) error {
	gated := path == "/goal/resume" || path == "/compact" || path == "/summarize"
	for {
		revision, admittedGen := "", uint64(0)
		if gated {
			var err error
			revision, admittedGen, err = r.ensureRemoteModelSettings(tabID)
			if err != nil {
				return err
			}
		}
		client, base, expectedPath, err := r.TabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !r.TabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := CommandContext(r.bootContext())
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		err = ServePostForSession(ctx, client, ServeURL(base, path), payload, expectedPath, revision)
		cancel()
		return err
	}
}

// TabGet issues a tab-scoped GET against the tab's live serve client.
func (r *Registry) TabGet(tabID, path string) (json.RawMessage, error) {
	client, base, err := r.TabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	return ServeGet(ctx, client, ServeURL(base, path))
}
