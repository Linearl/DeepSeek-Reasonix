// Lightweight check for the ?mock=notice preview mode (tl2115).
// Separated from app-shell/NoticePreviewPanel.tsx so the ~5.6 KiB dev fixture
// component stays out of the initial production shell bundle.
import { browserMockScenarioParam } from "./mockScenarios";

export function noticePreviewMockEnabled(): boolean {
  const value = browserMockScenarioParam();
  return value === "notice" || value === "notices" || value === "notice-preview";
}
