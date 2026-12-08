// tl1227 — schema-2 日志迁移动作卡。tl1287③ 起转正：宿主会话存储卡
// （ExperimentalLabSection 的 sessionStore 分支），不再占实验室 rail、
// 不受任何实验室开关控制（一次性收尾：迁完永久无事）。
//
// 两步确认照 805 SessionMigrationSection 的范式：第一次点「扫描」只读枚举待迁移
// 会话并列出清单（体积 / 消息数 / 是否正在使用），第二次点「开始迁移」才落盘。
// 进度走 runtime 事件逐条推送；每个会话迁完由后端从磁盘再校验一次（roles 逐条
// + digest），失败会带原因返回且原字节省在 *.dagbak-tl1227。
//
// 纯展示 + 调用；一切安全边界在后端 dag_migration.go 与
// internal/agent.MigrateSessionDAGLog 内（本进程打开的会话一律跳过）。
import { useEffect, useState } from "react";
import { app, type EventLogMigrationRunView, type EventLogMigrationScanView } from "../lib/bridge";
// tl1287⑤ 的 humanBytes 单源读数格式于 tl1618 并入 lib/formatBytes（KB 口径
// 统一，报告 §C5 同机制第 8 处），备份清理卡同走该单源。
import { formatBytes } from "../lib/format";
import type { Translator } from "../lib/i18n";
import { createRafLatest } from "../lib/rafBatch";

type Phase = "idle" | "scanning" | "confirming" | "running" | "done";

const EVENTLOG_MIGRATION_PROGRESS_EVENT = "eventlog-migration:progress";

// tl1337：showHint=false 时不渲染长说明行——宿主子项行的左列简述
// （settings.sessionStorage.backupGroupDesc）已浓缩本说明要点，防左右重复。
export function EventLogMigrationSection({ t, busy, apply, showHint = true }: { t: Translator; busy: boolean; apply: (fn: () => Promise<unknown>) => Promise<boolean>; showHint?: boolean }) {
  const [phase, setPhase] = useState<Phase>("idle");
  const [scan, setScan] = useState<EventLogMigrationScanView | null>(null);
  const [result, setResult] = useState<EventLogMigrationRunView | null>(null);
  const [progressLine, setProgressLine] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    if (phase !== "running") return;
    // tl2118 面 6c：DAG 日志迁移进度走 rAF 帧级合流，卸载/结束取消挂起帧。
    const progressBatch = createRafLatest<string>((line) => setProgressLine(line));
    const off = window.runtime?.EventsOn(EVENTLOG_MIGRATION_PROGRESS_EVENT, (...args: unknown[]) => {
      const payload = args[0] as { index?: number; total?: number; label?: string; status?: string } | undefined;
      if (!payload || typeof payload.label !== "string") return;
      progressBatch.push(`${payload.index ?? 0}/${payload.total ?? 0} · ${payload.status ?? ""} · ${payload.label}`);
    });
    return () => {
      off?.();
      progressBatch.cancel();
    };
  }, [phase]);

  const scanNow = async () => {
    setError("");
    setResult(null);
    setProgressLine("");
    setPhase("scanning");
    try {
      const next = await app.ScanEventLogMigration();
      setScan(next);
      setPhase("confirming");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setPhase("idle");
    }
  };

  const run = async () => {
    setError("");
    setProgressLine("");
    setPhase("running");
    await apply(async () => {
      try {
        const next = await app.RunEventLogMigration();
        setResult(next);
        setPhase("done");
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
        setPhase("done");
      }
    });
  };

  const reset = () => {
    setPhase("idle");
    setScan(null);
    setResult(null);
    setProgressLine("");
    setError("");
  };

  // tl1573-r2（缺陷①）：Go 的 nil slice 经 Wails 序列化成 JSON `null`（全库
  // 已迁移时 Sessions 一个都不 append），可选链只兜住 scan 本身为 null、兜不住
  // sessions 为 null——用户实测「扫描后页面加载失败」即此（render 抛
  // "Cannot read properties of null (reading 'filter')"，SurfaceBoundary 整页
  // 翻「设置加载失败」）。后端源头初始化见 dag_migration.go；这里 `?? []`
  // 兜已发旧包（包92 前的 wire 仍可能送 null）。
  const pending = (scan?.sessions ?? []).filter((s) => s.status === "pending");
  const activeRows = (scan?.sessions ?? []).filter((s) => s.status === "active");
  const pendingBytes = pending.reduce((sum, s) => sum + (s.logBytes || 0), 0);

  return (
    <div data-eventlog-migration="">
      {showHint && <p className="settings-field__hint-line">{t("settings.dagMigration.hint")}</p>}
      {error !== "" && <p className="settings-field__hint-line">{error}</p>}

      {phase === "idle" && (
        <div className="settings-actions">
          <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void scanNow()}>
            {t("settings.dagMigration.scan")}
          </button>
        </div>
      )}

      {phase === "scanning" && <p className="settings-field__hint-line">{t("settings.dagMigration.scanning")}</p>}

      {phase === "confirming" && scan && (
        <div data-eventlog-migration-confirm="">
          <p className="settings-field__hint-line">
            {scan.error
              ? scan.error
              : pending.length === 0
                ? t("settings.dagMigration.none")
                : t("settings.dagMigration.summary", {
                    pending: pending.length,
                    size: formatBytes(pendingBytes),
                    backups: scan.backups,
                  })}
          </p>
          {pending.map((s) => (
            <p key={s.sessionPath} className="settings-field__hint-line">{`· ${formatBytes(s.logBytes)} · ${s.messages} · ${s.label}`}</p>
          ))}
          {activeRows.length > 0 && (
            <p className="settings-field__hint-line">{t("settings.dagMigration.activeNote", { n: activeRows.length })}</p>
          )}
          {pending.length > 0 && <p className="settings-field__hint-line">{t("settings.dagMigration.backupNote")}</p>}
          <div className="settings-actions">
            {pending.length > 0 && (
              <button type="button" className="btn btn--small" disabled={busy} onClick={() => void run()}>
                {t("settings.dagMigration.confirm")}
              </button>
            )}
            <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={reset}>
              {t("settings.dagMigration.cancel")}
            </button>
          </div>
        </div>
      )}

      {phase === "running" && (
        <div data-eventlog-migration-running="">
          <p className="settings-field__hint-line">{t("settings.dagMigration.running")}</p>
          <progress aria-label={t("settings.dagMigration.running")} />
          {progressLine !== "" && <p className="settings-field__hint-line">{progressLine}</p>}
        </div>
      )}

      {phase === "done" && (
        <div data-eventlog-migration-result="">
          {result && (
            <p className="settings-field__hint-line">
              {t("settings.dagMigration.done", {
                migrated: result.migrated,
                active: result.active,
                skipped: result.skipped,
                failed: result.failed,
              })}
            </p>
          )}
          {result && (result.sessions ?? []).some((s) => s.status === "failed") && (
            <>
              {(result.sessions ?? [])
                .filter((s) => s.status === "failed")
                .map((s) => (
                  <p key={s.sessionPath} className="settings-field__hint-line">{`· ${s.label} · ${s.detail ?? ""}`}</p>
                ))}
            </>
          )}
          <div className="settings-actions">
            <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void scanNow()}>
              {t("settings.dagMigration.rescan")}
            </button>
            <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={reset}>
              {t("settings.dagMigration.cancel")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
