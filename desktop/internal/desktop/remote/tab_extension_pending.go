package desktopremote

import (
	"bytes"
	"encoding/json"
	"reasonix/desktop/internal/desktop/tabcore"
	"strings"
)

const RemotePendingExtensionFormKey = "extension_surface:form"

// CacheRemotePendingExtensionForm retains the latest actionable form while a
// remote tab has no mounted frontend listener. Other extension publications
// remain ordinary stream history; the shared reducer only exposes one pending
// form at a time, so the newest form replaces the previous one here as well.
func (r *Registry) CacheRemotePendingExtensionForm(tabID string, gen uint64, frame json.RawMessage) bool {
	if !RemotePendingExtensionForm(frame) {
		return false
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return false
	}
	tab.Runtime.Revision++
	if tab.PendingEvents == nil {
		tab.PendingEvents = make(map[string]json.RawMessage)
	}
	tab.PendingEvents[RemotePendingExtensionFormKey] = append(json.RawMessage(nil), frame...)
	tab.Runtime.PendingPrompt = true
	tab.Runtime.Cancellable = true
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
	return true
}

func RemotePendingExtensionForm(frame json.RawMessage) bool {
	var probe struct {
		Extension *struct {
			PluginID  string          `json:"pluginId"`
			SurfaceID string          `json:"surfaceId"`
			Kind      string          `json:"kind"`
			Form      json.RawMessage `json:"form"`
		} `json:"extension"`
	}
	if json.Unmarshal(frame, &probe) != nil || probe.Extension == nil ||
		probe.Extension.Kind != "form" || len(probe.Extension.Form) == 0 || bytes.Equal(bytes.TrimSpace(probe.Extension.Form), []byte("null")) ||
		strings.TrimSpace(probe.Extension.PluginID) == "" || strings.TrimSpace(probe.Extension.SurfaceID) == "" {
		return false
	}
	return true
}

func (r *Registry) ClearRemotePendingExtensionForm(tabID, pluginID, surfaceID string) {
	r.Mu.Lock()
	var meta tabcore.TabMeta
	changed := false
	if tab := r.Tabs[tabID]; tab != nil {
		frame := tab.PendingEvents[RemotePendingExtensionFormKey]
		var probe struct {
			Extension *struct {
				PluginID  string `json:"pluginId"`
				SurfaceID string `json:"surfaceId"`
			} `json:"extension"`
		}
		if json.Unmarshal(frame, &probe) == nil && probe.Extension != nil &&
			probe.Extension.PluginID == pluginID && probe.Extension.SurfaceID == surfaceID {
			tab.Runtime.Revision++
			delete(tab.PendingEvents, RemotePendingExtensionFormKey)
			pending := len(tab.PendingEvents) > 0
			changed = tab.Runtime.PendingPrompt != pending
			tab.Runtime.PendingPrompt = pending
			meta = RemoteTabMetaLocked(tab)
		}
	}
	r.Mu.Unlock()
	if changed {
		r.emitRemoteEvent("remote-tab:updated", meta)
	}
}
