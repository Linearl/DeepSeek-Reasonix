package main

import "strings"

func singleSurfaceLayoutStyle(style string) bool {
	switch strings.ToLower(strings.TrimSpace(style)) {
	// tl1450: workbench is the only single-surface layout — creation is retired
	// (config normalize maps the legacy raw value to workbench before this runs).
	case "workbench":
		return true
	default:
		return false
	}
}

func singleSurfaceTabsFile(f desktopTabsFile) desktopTabsFile {
	if len(f.Tabs)+len(f.RemoteTabs) <= 1 {
		return f
	}
	active := strings.TrimSpace(f.ActiveTab)
	for _, entry := range f.RemoteTabs {
		if entry.ID == active {
			return desktopTabsFile{
				ActiveTab:      entry.ID,
				RemoteTabs:     []desktopRemoteTabEntry{entry},
				RemoteTabOrder: []string{entry.ID},
				TabOrder:       []string{entry.ID},
			}
		}
	}
	for _, entry := range f.Tabs {
		if entry.ID == active {
			return desktopTabsFile{Tabs: []desktopTabEntry{entry}, ActiveTab: entry.ID, TabOrder: []string{entry.ID}}
		}
	}
	if len(f.Tabs) > 0 {
		return desktopTabsFile{Tabs: []desktopTabEntry{f.Tabs[0]}, ActiveTab: f.Tabs[0].ID, TabOrder: []string{f.Tabs[0].ID}}
	}
	chosen := f.RemoteTabs[0]
	return desktopTabsFile{ActiveTab: chosen.ID, RemoteTabs: []desktopRemoteTabEntry{chosen}, RemoteTabOrder: []string{chosen.ID}, TabOrder: []string{chosen.ID}}
}


