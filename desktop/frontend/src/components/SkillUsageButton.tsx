import { lazy, Suspense, useCallback, useState } from "react";
import { useT } from "../lib/i18n";

const SkillUsageDialog = lazy(() => import("./SkillUsageDialog"));

export function SkillUsageButton() {
  const t = useT();
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  return <>
    <button type="button" className="btn btn--sm" aria-haspopup="dialog" onClick={() => setOpen(true)}>
      {t("skillUsage.title")}
    </button>
    {open && <Suspense fallback={<div role="status">{t("common.loading")}</div>}>
      <SkillUsageDialog onClose={close} />
    </Suspense>}
  </>;
}
