export interface StorageSettingsView {
  defaultWorkspace: string;
  statePath: string;
  cachePath: string;
  extensionsPath: string;
  historySearchMaxMb?: number;
  historySearchActiveMb?: number;
  historySearchSizeBytes?: number;
}

export interface StorageSettingsBindings {
  StorageSettings(): Promise<StorageSettingsView>;
  SetHistorySearchMaxMB(mb: number): Promise<void>;
}

export function makeMockStorageSettingsBindings(getWorkspace: () => string): StorageSettingsBindings {
  let historySearchMaxMb = 256;
  return {
    async StorageSettings() {
      const cwd = getWorkspace();
      return {
        defaultWorkspace: cwd,
        statePath: `${cwd}/.reasonix`,
        cachePath: `${cwd}/.reasonix/cache`,
        extensionsPath: `${cwd}/.reasonix/plugins`,
        historySearchMaxMb,
        historySearchActiveMb: 256,
      };
    },
    async SetHistorySearchMaxMB(mb) {
      historySearchMaxMb = mb || 256;
    },
  };
}
