package main

import (
	"os"

)

type StorageSettingsView struct {
	DefaultWorkspace string `json:"defaultWorkspace"`
	StatePath        string `json:"statePath"`
	CachePath        string `json:"cachePath"`
	ExtensionsPath   string `json:"extensionsPath"`
}



func storageDefaultWorkspace() string {
	if workspace := loadWorkspace(); workspace != "" {
		if info, err := os.Stat(workspace); err == nil && info.IsDir() {
			return workspace
		}
	}
	workspace, _ := os.Getwd()
	return workspace
}
