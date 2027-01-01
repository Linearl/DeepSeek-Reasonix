import type { Translator } from "../lib/i18n";
import { mcpListAttribution, type McpListAttribution } from "../lib/mcpListAttribution";
import type { Item } from "../lib/useController";

export function McpListLayers({ items, t }: { items?: Item[]; t: Translator }) {
  const counts: McpListAttribution = mcpListAttribution(items ?? []);
  const total = counts.sharedHost + counts.diskCache + counts.remote;
  return (
    <details className="context-panel__mcp-diagnostics" open={total > 0}>
      <summary title={t("context.mcpListTitle")}>{t("context.mcpDiagnostics")}</summary>
      {total === 0 ? (
        <p className="context-panel__mcp-empty">{t("context.mcpListEmpty")}</p>
      ) : (
        <div className="context-panel__mcp-rows">
          <McpListRow label={t("context.mcpListSharedHost")} value={counts.sharedHost} />
          <McpListRow label={t("context.mcpListDiskCache")} value={counts.diskCache} />
          <McpListRow label={t("context.mcpListRemote")} value={counts.remote} />
        </div>
      )}
    </details>
  );
}

function McpListRow({ label, value }: { label: string; value: number }) {
  return (
    <div className="context-panel__mcp-row">
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  );
}
