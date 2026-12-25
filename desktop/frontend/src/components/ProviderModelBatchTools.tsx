import { useT } from "../lib/i18n";

// tl2494: the select-all / clear / invert cluster shared by the provider
// editor picker, the post-refresh draft picker and the discovery dialog.
// `scope` is the actionable range after filtering — models matched by the
// active search AND editable (locked / already-added rows are excluded by the
// caller), so a batch action can never touch what it cannot see. While a
// search debounce or deferred list is still settling (`pending`), every
// action disables: an in-flight query must not apply to the previous list.
export function ProviderModelBatchTools({ selected, scope, filtered, disabled, pending, onSelect, onClear, onInvert }: {
  selected: string[];
  scope: string[];
  filtered: boolean;
  disabled: boolean;
  pending: boolean;
  onSelect: (scope: string[]) => void;
  onClear: (scope: string[]) => void;
  onInvert: (scope: string[]) => void;
}) {
  const t = useT();
  const selectedSet = new Set(selected);
  const noneEditable = scope.length === 0;
  const allSelected = !noneEditable && scope.every((id) => selectedSet.has(id));
  const noneSelected = !scope.some((id) => selectedSet.has(id));
  const busy = disabled || pending || noneEditable;
  return (
    <div className="provider-model-batch">
      {filtered && (
        <span className="provider-model-batch__matched">{t("settings.modelSelectionMatched", { n: scope.length })}</span>
      )}
      <button type="button" className="btn btn--secondary btn--small" disabled={busy || allSelected} onClick={() => onSelect(scope)}>
        {t("settings.selectAllModels")}
      </button>
      <button type="button" className="btn btn--secondary btn--small" disabled={busy || noneSelected} onClick={() => onClear(scope)}>
        {t("settings.clearModelSelection")}
      </button>
      <button
        type="button"
        className="btn btn--secondary btn--small"
        data-testid="provider-model-invert"
        disabled={busy}
        onClick={() => onInvert(scope)}
      >
        {t(filtered ? "settings.invertMatchedModels" : "settings.invertModelSelection")}
      </button>
    </div>
  );
}
