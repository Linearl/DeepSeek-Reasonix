import { useEffect, useRef } from "react";
import { useT } from "../lib/i18n";
import { useToast } from "../lib/toast";

// tl2670: 桌面组织投影版本不识别 fail-open 的用户可见面。Go 存盘路径发现
// 不识别的组织文件版本（desktop/project_tree_organization_store.go）时跳过
// 重写并降级基础模式，经 runtime 事件发一次本事件；这里转 info toast
// （右下角 A 类瞬时面，留档由 ToastProvider 单点承接），不阻塞不弹窗。
// 与 ask:background 提醒同族：runtime UI hint，不进 per-tab reducer。
export const PROJECT_ORG_DEGRADED_EVENT = "app:project-org-degraded";

export function ProjectOrgDegradeNotice(): null {
  const { showToast } = useToast();
  const t = useT();
  const shownRef = useRef(false);
  useEffect(() => {
    if (typeof window === "undefined" || !window.runtime?.EventsOn) return;
    return window.runtime.EventsOn(PROJECT_ORG_DEGRADED_EVENT, () => {
      // Go 侧已按进程去重（noteProjectOrganizationNewerVersion），前端再兜
      // 一道 ref 闸：StrictMode 双跑/事件重放只弹一次。
      if (shownRef.current) return;
      shownRef.current = true;
      showToast(t("notice.projectOrgVersionDegraded"), "info");
    });
  }, [showToast, t]);
  return null;
}
