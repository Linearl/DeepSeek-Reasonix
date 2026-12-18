import { Suspense, lazy, useCallback, useEffect, useState } from "react";

import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { EXPERIMENT_FEATURE_TIERS } from "../lib/experimentTiers";
import type { SettingsView } from "../lib/settingsViewTypes";
import { SettingsField } from "./SettingsForm";
import { SettingsOptions } from "./SettingsOptions";
import { ServeAddressPicker, loadPreferHttps, savePreferHttps } from "./ServeAddressPicker";
import { TierBadge } from "./TierBadge";

const QRCodeSVG = lazy(() => import("qrcode.react").then((module) => ({ default: module.QRCodeSVG })));

type ServePoolStatus = {
  enabled: boolean;
  running: boolean;
  bind: string;
  addr: string;
  port: number;
  token: string;
  listen: string;
  lan_hosts: string[];
  /** tl1539: QR connect base override (config key serve_connect_base_override);
   *  empty = default lan mode. */
  base_override: string;
};

/** serveConnectTokenQuery is the single token-encoding point (tl1536/tl1539):
 *  every serve connect URL - lan host:port or custom tunnel base - rides auth
 *  in the same `?token=` query form, encoded exactly once here. The field is
 *  the one internal/servepool gateway.go checkToken accepts (alongside the
 *  Bearer header) and the one GrandCouncil's HttpClientFactory already
 *  injects, so a scan-then-fill into the GC connection form's Base URL is a
 *  complete pairing: no second secret field to type. */
function serveConnectTokenQuery(token: string): string {
  return `?token=${encodeURIComponent(token)}`;
}

/** Build the scannable lan serve connect URL for the GC mobile client
 *  (tl1536): http://<host>:<port>?token=<gateway-token>. */
export function buildServeConnectURL(host: string, port: number, token: string): string {
  return `http://${host}:${port}${serveConnectTokenQuery(token)}`;
}

/** sanitizeBase tidies a user-supplied custom address for STORAGE - the
 *  save-side half of the tl2316 R2 split (用户 20261218 口径推翻 R1 存时拼头):
 *  trim and strip trailing slashes ONLY. The value is stored byte-exactly as
 *  typed, scheme included - NO scheme is ever added here, so the address book
 *  / base_override stay the bare-input truth (「192.168.30.100:8080」 存裸；
 *  「http://…」/「https://…」 手写原样存). Scheme resolution is exclusively
 *  the use-side resolveBaseScheme's job - one function, one semantics. */
export function sanitizeBase(base: string): string {
  return base.trim().replace(/\/+$/, "");
}

/** isBareLocalServeHost is the bare-host shape test for the PORT half of the
 *  QR exit (tl2325 appendServeListenPort): an IPv4 literal or "localhost",
 *  optionally with a :port - the shapes a portless authority gets completed
 *  with the current listen port, because a phone scans them to reach the
 *  local serve directly. Tunnel domains are NOT in this set (a portless
 *  https domain is the public tunnel shape - never port-completed).
 *  滚合并集注（tl2316R2×tl2325）：scheme 默认职责已归 resolveBaseScheme
 *  （R2 口径：裸值按开关拼头，不做形状区分），本判别只服务端口补全。 */
export function isBareLocalServeHost(b: string): boolean {
  return /^(\d{1,3}(?:\.\d{1,3}){3})(?::\d+)?$/.test(b) || /^localhost(?::\d+)?$/i.test(b);
}

/** resolveBaseScheme is the USE-side single scheme resolution point (the
 *  other half of the tl2316 R2 split): a scheme-less value gets its scheme
 *  from the 「启用 https」 switch AT URL-GENERATION time (switch OFF =
 *  http://, the local-serve default; ON = https:// for the reverse-proxy /
 *  tunnel case), while a value that already carries a scheme is returned
 *  as-is - user-typed http(s):// means HARDCODED, the switch never rewrites
 *  it (写死不跟随). The old R1 latent bug - the switch never reaching the QR
 *  constructor - is structurally impossible now: every consumer exit (QR +
 *  copy link) rides buildServeConnectURLFromBase below, which threads the
 *  switch here. Exported as the single exit tl2325's port completion rides. */
export function resolveBaseScheme(base: string, preferHttps = false): string {
  const b = sanitizeBase(base);
  if (b === "" || /^[a-z][a-z0-9+.-]*:\/\//i.test(b) || b.startsWith("//")) return b;
  return preferHttps ? `https://${b}` : `http://${b}`;
}

/** appendServeListenPort is the tl2325 port-completion half of the QR exit
 *  (用户 20261218 报障拍板，排包161): it runs AFTER scheme resolution inside
 *  buildServeConnectURLFromBase so scheme strategy and port strategy stay
 *  two orthogonal halves of ONE exit (never two half-built URLs). The port
 *  truth source is the settings「监听端口」config read LIVE at QR generation
 *  (ServePoolStatus.port - the gateway restarts on a port change and the
 *  refreshed status carries the new value; nothing is cached). A bare-local
 *  authority WITHOUT an explicit :port gets the current listen port appended
 *  ("10.222.222.1" → http://10.222.222.1:<listenPort>, the user-reported
 *  pairing blocker); an explicit port wins verbatim ("100.66.1.3:9000" is
 *  never rewritten); tunnel domains are NEVER touched (a portless https
 *  domain is the public tunnel shape); listenPort<=0 / non-integer /
 *  out-of-range skips completion so legacy two-arg calls stay byte-identical
 *  (the tl1536/tl2316 pins). */
function appendServeListenPort(b: string, listenPort: number): string {
  if (!Number.isInteger(listenPort) || listenPort <= 0 || listenPort > 65535) return b;
  const authority = b.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "").replace(/^\/\//, "").split("/")[0];
  if (!isBareLocalServeHost(authority) || authority.includes(":")) return b;
  return `${b}:${listenPort}`;
}

/** buildServeConnectURLFromBase is the custom-base constructor (tl1539): the
 *  QR encodes a tunnel/public base (e.g. https://xxx.trycloudflare.com)
 *  instead of the lan host:port pair. Token encoding is shared with
 *  buildServeConnectURL - one encodeURIComponent, two base shapes.
 *  tl2316 R2 takes preferHttps here and threads it into resolveBaseScheme
 *  (the R1 shape defaulted it OFF inside the constructor, so the switch
 *  never reached URL generation and was masked by save-time prefixing) -
 *  the QR and the copy-link action consume the same returned string. An
 *  empty base yields "" so callers fall back to hiding the QR block.
 *  tl2325 adds the listenPort input (default 0 = skip): a portless bare-local
 *  base is completed with the CURRENT listen port so the QR is actually
 *  pairable - the QR/link/copy exits all consume this one string, so
 *  completion here keeps all three consistent by construction.
 *  滚合并集（tl2316R2×tl2325）：出口一函数两正交半边——先 resolveBaseScheme
 *  拼 scheme 头（外层），后 appendServeListenPort 补端口（内层）；preferHttps
 *  居第 3 参（R2 口径 56 断言 3 参形态保真），listenPort 居第 4 参（缺省 0，
 *  旧 2/3 参调用字节不变）。 */
export function buildServeConnectURLFromBase(base: string, token: string, preferHttps = false, listenPort = 0): string {
  const b = resolveBaseScheme(base, preferHttps);
  if (b === "") return "";
  return `${appendServeListenPort(b, listenPort)}${serveConnectTokenQuery(token)}`;
}

/** ServeFailureKind splits a failed gateway operation into the four causes a user
 *  can act on, instead of echoing the raw error. The panel used to render whatever
 *  the backend said, which in practice was one timeout string for every cause -
 *  a wrong token, an unreachable host, an older remote, and a protocol mismatch
 *  all read the same. 清单 任务 7 第 3 项. */
type ServeFailureKind = "unreachable" | "auth" | "version" | "protocol" | "unknown";

function classifyServeFailure(raw: string): ServeFailureKind {
  const s = raw.toLowerCase();
  if (s.includes("401") || s.includes("403") || s.includes("unauthor") || s.includes("forbidden") || s.includes("token")) {
    return "auth";
  }
  if (s.includes("404") || s.includes("not found") || s.includes("unknown route")) {
    return "version";
  }
  if (s.includes("protocol") || s.includes("malformed") || s.includes("unexpected") || s.includes("invalid")) {
    return "protocol";
  }
  if (s.includes("refused") || s.includes("timeout") || s.includes("deadline") || s.includes("unreachable") || s.includes("connect")) {
    return "unreachable";
  }
  return "unknown";
}

/** LocalServerPage is the Settings → 集成与连接 → 本地服务器服务 panel.
 *  It exposes the serve pool remote gateway toggle, its listen address, and a
 *  "copy gateway-token to clipboard" action for GrandCouncil / Tailscale setup.
 *  tl1855（用户 20261127 实验室清理令件②）：ACP 常驻监听行自实验室「资源
 *  治理」卡移组本页（仅归组——配置键/开关语义/重启要求不动）。本页自取
 *  ACPListenStatus；s 由 SettingsPanel 注入（可空——空时按缺省关语义渲染
 *  hint，导航过滤保证实际可达时 s 已加载），翻转后以本页横幅与
 *  awaitRestart 状态行表达「重启生效」原语义。 */
export function LocalServerPage({ s }: { s?: SettingsView | null } = {}) {
  const t = useT();
  const [status, setStatus] = useState<ServePoolStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [ko, setKo] = useState("");
  const [koRaw, setKoRaw] = useState("");
  const [copied, setCopied] = useState(false);
  const [qrCopied, setQrCopied] = useState(false);
  const [showToken, setShowToken] = useState(false);
  const [portDraft, setPortDraft] = useState("");
  const [hostIdx, setHostIdx] = useState(0);
  // tl1855：ACP 常驻监听行状态（自实验室资源治理卡迁入，语义不变）。
  const [acpStatus, setAcpStatus] = useState<Awaited<ReturnType<typeof app.ACPListenStatus>> | null>(null);
  const [acpRestartNeeded, setAcpRestartNeeded] = useState(false);
  // 乐观显示态：本页不走 SettingsPageShell 的 apply 链，s 快照不随翻转刷新
  // ——成功落值后本地记忆，防开关控件视觉态卡旧值导致重复请求旧值。
  const [acpOnLocal, setAcpOnLocal] = useState<boolean | null>(null);
  // tl1901：CDP 调试端口行（任务 342 开关恢复；同一「本地服务」页语义——
  // ships off、重启生效、乐观显示态）。CDP 无运行时状态可查（endpoint 文件
  // 是唯一落盘信号），显示态 = 快照 ⊕ 乐观翻转。
  const [cdpRestartNeeded, setCdpRestartNeeded] = useState(false);
  const [cdpOnLocal, setCdpOnLocal] = useState<boolean | null>(null);
  // tl2061：CDP 端口输入草稿 + 乐观落值。草稿 null = 未编辑（跟随快照——
  // s 是异步注入的 prop，晚到时输入框显示快照值而非卡空）。
  const [cdpPortDraft, setCdpPortDraft] = useState<string | null>(null);
  const [cdpPortLocal, setCdpPortLocal] = useState<number | null>(null);
  // tl2316：「启用 https」开关（扫码页，复制链接右侧；默认关）。本机偏好落
  // localStorage（serve.preferHttps.v1，与地址簿同存储，跨会话持久）。
  // tl2316 R2（用户 20261218 口径）：开关只喂 URL 生成的单点出口
  // （buildServeConnectURLFromBase → resolveBaseScheme）——无 scheme 的值按
  // 开关补 http/https 头，带 scheme 的值写死原样；地址簿存量与 base_override
  // 一律不改写（存侧 sanitizeBase 与开关完全解耦）。
  const [preferHttps, setPreferHttps] = useState<boolean>(loadPreferHttps);

  // failWith renders the classified cause and keeps the raw text beside it: the
  // category is what the user acts on, the detail is what they paste in a report.
  const failWith = useCallback(
    (e: unknown) => {
      const raw = String(e);
      setKo(t(`localserver.failure.${classifyServeFailure(raw)}`));
      setKoRaw(raw);
    },
    [t],
  );

  const refresh = useCallback(async () => {
    try {
      const s = await app.ServePoolStatus();
      setStatus(s);
      setPortDraft(String(s.port || ""));
      setKo("");
      setKoRaw("");
    } catch (e) {
      failWith(e);
    }
  }, [failWith]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // tl1855：ACP 监听状态按需加载（原实验室资源治理卡同款语义——err/运行
  // 地址/待重启三态提示）。try/catch 与上方 refresh() 同款——部分桥 mock
  // （测试环境/受限宿主）可无此方法，缺位时按「未知态」落默认 hint。
  useEffect(() => {
    let alive = true;
    try {
      void app.ACPListenStatus()
        .then((st) => {
          if (alive) setAcpStatus(st);
        })
        .catch(() => {
          if (alive) setAcpStatus(null);
        });
    } catch {
      if (alive) setAcpStatus(null);
    }
    return () => {
      alive = false;
    };
  }, []);

  // tl1855：ACP 开关落值（键/setter/重启语义与实验室行零变化；tl1855r2 起
  // 行形态为实验室同款分段开/关，点按携带显式目标值）——落值后拉新状态，
  // 横幅与 awaitRestart 行共同表达「重启生效」。
  const setAcpListen = async (next: boolean) => {
    if (busy) return;
    setBusy(true);
    try {
      await app.SetExperimentalACPListen(next);
      setAcpOnLocal(next);
      setAcpRestartNeeded(true);
      try {
        setAcpStatus(await app.ACPListenStatus());
      } catch {
        setAcpStatus(null);
      }
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  // tl1901：CDP 开关落值（键/SetExperimentalCDPDebugPort/重启语义与 ACP 行
  // 同款——endpoint 在桌面启动时武装，翻转需重启生效）。
  const setCdpDebugPort = async (next: boolean) => {
    if (busy) return;
    setBusy(true);
    try {
      await app.SetExperimentalCDPDebugPort(next);
      setCdpOnLocal(next);
      setCdpRestartNeeded(true);
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  // tl2061：CDP 端口偏好落值（SetCDPDebugPort；0 = 随机端口=现行为默认，
  // 1-65535 = 固定端口）。与开关同卡同重启语义——落值后亮重启横幅。
  const saveCdpPort = async () => {
    if (busy) return;
    const next = Number.parseInt(String(cdpPortDraft ?? "").trim(), 10);
    if (!Number.isFinite(next) || next < 0 || next > 65535) {
      setKo(t("settings.cdpDebugPort.portInvalid"));
      return;
    }
    setBusy(true);
    try {
      await app.SetCDPDebugPort(next);
      setCdpPortLocal(next);
      setCdpRestartNeeded(true);
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  const toggle = async () => {
    if (!status || busy) return;
    setBusy(true);
    try {
      await app.SetServePoolEnabled(!status.enabled);
      await refresh();
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  const copyToken = async () => {
    if (!status?.token) return;
    try {
      await navigator.clipboard.writeText(status.token);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      setKo(t("localserver.copyFailed"));
    }
  };

  const copyConnectLink = async () => {
    if (!qrURL) return;
    try {
      await navigator.clipboard.writeText(qrURL);
      setQrCopied(true);
      setTimeout(() => setQrCopied(false), 1500);
    } catch {
      setKo(t("localserver.copyFailed"));
    }
  };

  // tl2316：「启用 https」翻转（纯本机偏好——不进后端 config，无需 busy/
  // 重启语义）。落值即时持久化，防存储不可用时视觉态与持久态漂移。
  const togglePreferHttps = () => {
    setPreferHttps((v) => {
      const next = !v;
      savePreferHttps(next);
      return next;
    });
  };

  // Task 130: persist the port and restart the gateway when it is enabled.
  const savePort = async () => {
    if (!status || busy) return;
    const next = Number.parseInt(String(portDraft).trim(), 10);
    if (!Number.isFinite(next) || next < 1 || next > 65535) {
      setKo(t("localserver.portInvalid"));
      return;
    }
    if (next === status.port) return;
    setBusy(true);
    try {
      await app.SetServePoolPort(next);
      await refresh();
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  // tl2205: address switching via ServeAddressPicker. The backend override
  // channel keeps its single-value semantics but its meaning narrows to "the
  // currently selected CUSTOM address" ("" = builtin lan mode) - the address
  // book itself lives in the picker's localStorage. The draft is trimmed here;
  // the Go side re-trims in storage as defense.
  const pickCustomBase = async (base: string) => {
    if (busy) return;
    const next = base.trim();
    if (next === (status?.base_override ?? "").trim()) return;
    setBusy(true);
    try {
      await app.SetServePoolConnectBase(next);
      await refresh();
    } catch (e) {
      failWith(e);
    } finally {
      setBusy(false);
    }
  };

  // tl2205: picking a builtin host switches hostIdx locally and clears the
  // override when one was active (R3 append-not-replace: builtin hosts stay
  // selectable no matter how many custom addresses exist).
  const pickBuiltinHost = async (idx: number) => {
    if (busy) return;
    setHostIdx(idx);
    if ((status?.base_override ?? "").trim() !== "") await pickCustomBase("");
  };

  const on = !!status?.enabled;
  const running = !!status?.running;
  // tl1855：ACP 行派生态（与实验室行同款三态 hint；s 缺省按关语义）。
  // acpOn = 快照态 ⊕ 乐观翻转态（快照不随本页 apply 刷新，见上）。
  const acpSnapshotOn = Boolean(s?.experimentalACPListen);
  const acpOn = acpOnLocal ?? acpSnapshotOn;
  const acpHint = acpStatus && acpStatus.err
    ? `${t("settings.acpListen.notRunning")} ${acpStatus.err}`
    : acpStatus && acpStatus.running
      ? `${t("settings.acpListen.running")} ${acpStatus.addr}`
      : acpOn && acpStatus && !acpStatus.running
        ? t("settings.acpListen.awaitRestart")
        : t("settings.acpListenHint");
  // tl1901：CDP 行派生态（快照 ⊕ 乐观翻转；无运行时状态查询面）。
  const cdpSnapshotOn = Boolean(s?.experimentalCDPDebugPort);
  const cdpOn = cdpOnLocal ?? cdpSnapshotOn;
  // tl2061：CDP 端口派生态（快照 ⊕ 乐观落值；草稿未编辑时输入框显示落值）。
  const cdpPortSnapshot = typeof s?.cdpDebugPort === "number" ? s.cdpDebugPort : 0;
  const cdpPortShown = cdpPortLocal ?? cdpPortSnapshot;
  const cdpPortValue = cdpPortDraft ?? String(cdpPortShown);
  // tl1536: candidate hosts come from ServePoolStatus.lan_hosts (best-first,
  // see lanHostsForQR). hostIdx may go stale after a refresh narrows the list,
  // so clamp before reading.
  const lanHosts: string[] = Array.isArray(status?.lan_hosts) ? status.lan_hosts : [];
  const qrHost = lanHosts.length > 0 ? lanHosts[Math.min(hostIdx, lanHosts.length - 1)] : "";
  // tl1539/tl2205: base_override switches the QR's Base source. Non-empty =
  // custom tunnel mode; empty = verbatim tl1536 lan mode, byte-for-byte the
  // URL the panel has always encoded. Since tl2205 the override is just the
  // currently selected entry of the merged candidate list (builtin hosts stay
  // visible and selectable - append-not-replace; see ServeAddressPicker).
  const baseOverride = (status?.base_override ?? "").trim();
  const customMode = baseOverride !== "";
  const qrURL = running && status?.token
      ? customMode
      // tl2316R2×tl2325 并集：开关与监听端口同程入出口——scheme 段
      // （resolveBaseScheme 按开关拼头）在端口段（appendServeListenPort 按
      // status.port 动态补）外层，一次调用产出完整连接串。
      ? buildServeConnectURLFromBase(baseOverride, status.token, preferHttps, status.port)
      : qrHost
        ? buildServeConnectURL(qrHost, status.port, status.token)
        : ""
    : "";

  return (
    <div className="settings-page">
      <style>{`
        .token-display {
          display: flex; align-items: center; justify-content: space-between;
          width: 100%; padding: 8px 12px; border-radius: 8px;
          border: 1px solid color-mix(in srgb, var(--border, #888) 40%, transparent);
          background: color-mix(in srgb, var(--muted, #888) 8%, transparent);
          cursor: pointer; transition: border-color .15s ease;
        }
        .token-display:hover { border-color: color-mix(in srgb, var(--border, #888) 80%, transparent); }
        .token-display__text {
          font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
          font-size: var(--text-sm); letter-spacing: 0.06em; word-break: break-all;
          color: var(--text, #222); text-align: left;
        }
        .token-display__eye { font-size: var(--text-base); opacity: .7; margin-left: 8px; flex: none; }
        /* tl2316：「启用 https」开态着色（关态=普通 secondary 按钮）。 */
        .serve-https-toggle[aria-pressed="true"] { border-color: var(--link, #4a9eff); color: var(--link, #4a9eff); }
        .settings-field__link { color: var(--link, #4a9eff); font-size: var(--text-md); text-decoration: none; }
        .settings-field__link:hover { text-decoration: underline; }
      `}</style>
      <div className="settings-section">
        <div className="settings-section__header">
          <h3>{t("localserver.title")}</h3>
          <p>{t("localserver.desc")}</p>
        </div>

        {ko && (
          <div className="settings-error">
            {ko}
            {koRaw && <div className="settings-error__detail">{koRaw}</div>}
          </div>
        )}

        <div className="settings-field">
          <label className="settings-toggle">
            <input type="checkbox" checked={on} onChange={toggle} disabled={busy} />
            <span>{t("localserver.enable")}</span>
          </label>
          <small>{t("localserver.enableHint")}</small>
        </div>

        <div className="settings-field">
          <div className="settings-field__label">{t("localserver.status")}</div>
          <div className="settings-field__value">{running ? t("localserver.running") : t("localserver.off")}</div>
        </div>

        <div className="settings-field">
          <div className="settings-field__label">{t("localserver.port")}</div>
          <div className="settings-field__value" style={{ display: "flex", gap: 8, alignItems: "center" }}>
            <input
              className="mem-input"
              type="number"
              min={1}
              max={65535}
              value={portDraft}
              disabled={busy}
              onChange={(e) => setPortDraft(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter") void savePort(); }}
              style={{ width: 120 }}
              aria-label={t("localserver.port")}
            />
            <button className="btn btn--primary btn--small" type="button" disabled={busy || !portDraft} onClick={() => void savePort()}>
              {t("localserver.savePort")}
            </button>
          </div>
          <small>{t("localserver.portHint")}</small>
        </div>

        <div className="settings-field">
          <div className="settings-field__label">{t("localserver.listen")}</div>
          <div className="settings-field__value">{status ? status.listen : "—"}</div>
          <small>{t("localserver.listenHint")}</small>
        </div>

        <div className="settings-field">
          <div className="settings-field__label">{t("localserver.token")}</div>
          <button className="token-display" onClick={() => setShowToken((v) => !v)} disabled={!status?.token} type="button">
            <span className="token-display__text">
              {showToken && status?.token ? status.token : "••••••••••••••••"}
            </span>
            <span className="token-display__eye">{showToken ? "🙈" : "👁"}</span>
          </button>
          <div className="settings-actions">
            <button className="btn btn--secondary btn--small" onClick={copyToken} disabled={!status?.token}>
              {copied ? t("localserver.copied") : t("localserver.copyToken")}
            </button>
            <button className="btn btn--secondary btn--small" onClick={refresh} disabled={busy}>
              {t("localserver.refresh")}
            </button>
          </div>
        </div>

        {qrURL ? (
          <div className="settings-field" data-testid="serve-qr">
            <div className="settings-field__label">{t("localserver.qrTitle")}</div>
            <div style={{ display: "flex", gap: 16, alignItems: "flex-start", flexWrap: "wrap" }}>
              <div
                style={{
                  padding: 8, borderRadius: 8, background: "#fff",
                  border: "1px solid color-mix(in srgb, var(--border, #888) 40%, transparent)",
                }}
              >
                <Suspense fallback={<div style={{ width: 180, height: 180 }} />}>
                  <QRCodeSVG value={qrURL} size={180} marginSize={1} />
                </Suspense>
              </div>
              <div style={{ flex: 1, minWidth: 220, display: "flex", flexDirection: "column", gap: 8 }}>
                {/* tl2205: unified address picker (builtin + custom candidates,
                    ▼ affordance) with the gear-managed custom address book.
                    Renders for every scannable state - single builtin host
                    included (the old control vanished at lanHosts <= 1) and
                    in custom mode (the old UI swapped the builtin picker out
                    entirely - the R3 defect this replaces). */}
                <ServeAddressPicker
                  builtinHosts={lanHosts}
                  activeBuiltinIdx={Math.min(hostIdx, Math.max(lanHosts.length - 1, 0))}
                  activeCustomBase={baseOverride}
                  busy={busy}
                  onPickBuiltin={(idx) => void pickBuiltinHost(idx)}
                  onPickCustom={(base) => void pickCustomBase(base)}
                />
                <code style={{ wordBreak: "break-all", fontSize: "var(--text-sm)" }}>{qrURL}</code>
                <div className="settings-actions">
                  <button className="btn btn--secondary btn--small" onClick={copyConnectLink} type="button">
                    {qrCopied ? t("localserver.copied") : t("localserver.qrCopyLink")}
                  </button>
                  {/* tl2316：「启用 https」开关（复制链接右侧，默认关）——开启后
                      新输入的裸地址按 https 归一化（https 反代/tunnel 场景）；
                      本地直连（裸 ip）保持关闭。aria-pressed 表达开态。 */}
                  <button
                    className="btn btn--secondary btn--small serve-https-toggle"
                    data-testid="serve-https-toggle"
                    type="button"
                    aria-pressed={preferHttps}
                    title={t("localserver.qrHttpsHint")}
                    disabled={busy}
                    onClick={togglePreferHttps}
                  >
                    {t("localserver.qrHttpsToggle")}
                  </button>
                </div>
                <small>{t("localserver.qrHint")}</small>
              </div>
            </div>
          </div>
        ) : null}

        <div className="settings-field">
          <div className="settings-field__label">{t("localserver.grandCouncilTitle")}</div>
          <div className="settings-field__value">{t("localserver.grandCouncilDesc")}</div>
          <a className="settings-field__link" href="https://github.com/Linearl/GrandCouncil/releases" target="_blank" rel="noreferrer">
            {t("localserver.grandCouncilDownload")}
          </a>
        </div>
      </div>

      {/* tl1855 件②：ACP 常驻监听（自实验室「资源治理」卡移组本页，仅归组
          ——配置键 experimental_acp_listen/开关语义/重启要求零变化；562 ⑤
          徽章随标题自带，opencodeGoUsage 卡先例）。 */}
      <div className="settings-section" data-testid="acp-listen-section">
        <div className="settings-section__header">
          <h3>
            {t("settings.acpListen")}
            <TierBadge tier={EXPERIMENT_FEATURE_TIERS.acpListen} translator={t} />
          </h3>
        </div>

        {acpRestartNeeded ? (
          <div className="banner settings-restart-banner" role="status">
            <span>{t("settings.restartRequired")}</span>
            <button
              type="button"
              className="btn btn--primary btn--sm settings-restart-banner__action"
              disabled={busy}
              onClick={() => void app.RestartDesktop()}
            >
              {t("settings.restartNow")}
            </button>
          </div>
        ) : null}

        {/* tl1855r2（包121 装机验收返修）：行形态换实验室统一样式——
            SettingsField（label+hint 左 / 控件右）+ set-seg 分段开/关
            （= tl1855 前实验室资源治理卡成员行 5 原形态，orphanHandling
            行同款控件）；键/SetExperimentalACPListen/重启横幅/hint 三态
            等功能元素零变化，仅布局样式对齐。 */}
        <SettingsField testId="acp-listen-toggle" label={t("settings.acpListen")} hint={acpHint}>
          <SettingsOptions layout="field" className="set-seg">
            {[false, true].map((on) => (
              <button
                key={String(on)}
                className={`set-seg__btn${acpOn === on ? " set-seg__btn--on" : ""}`}
                disabled={busy}
                onClick={() => void setAcpListen(on)}
              >
                {t(on ? "settings.acpListen.on" : "settings.acpListen.off")}
              </button>
            ))}
          </SettingsOptions>
        </SettingsField>
      </div>

      {/* tl1901（用户 20261130 四拍 / 宪法判据 D13）：CDP 调试端口开关恢复
          ——有本机攻击面且非普遍需求，默认关 + stable 徽章；归位本页（ACP
          常驻监听下方），不进实验室（默认关的开关不属实验室 stable 档
          「默认开+UI锁定」语义）。配置键 experimental_cdp_debug_port，重启
          生效（endpoint 在桌面启动时武装）。 */}
      <div className="settings-section" data-testid="cdp-debug-port-section">
        <div className="settings-section__header">
          <h3>
            {t("settings.cdpDebugPort")}
            <TierBadge tier={EXPERIMENT_FEATURE_TIERS.cdpDebugPort} translator={t} />
          </h3>
        </div>

        {cdpRestartNeeded ? (
          <div className="banner settings-restart-banner" role="status">
            <span>{t("settings.restartRequired")}</span>
            <button
              type="button"
              className="btn btn--primary btn--sm settings-restart-banner__action"
              disabled={busy}
              onClick={() => void app.RestartDesktop()}
            >
              {t("settings.restartNow")}
            </button>
          </div>
        ) : null}

        <SettingsField testId="cdp-debug-port-toggle" label={t("settings.cdpDebugPort")} hint={t("settings.cdpDebugPortHint")}>
          <SettingsOptions layout="field" className="set-seg">
            {[false, true].map((on) => (
              <button
                key={String(on)}
                className={`set-seg__btn${cdpOn === on ? " set-seg__btn--on" : ""}`}
                disabled={busy}
                onClick={() => void setCdpDebugPort(on)}
              >
                {t(on ? "settings.cdpDebugPort.on" : "settings.cdpDebugPort.off")}
              </button>
            ))}
          </SettingsOptions>
        </SettingsField>

        {/* tl2061：端口偏好单输入框（无额外开关——0=随机=现行为默认，
            1-65535=固定端口重启不变；占用回退随机+WARN）。仅绑定地址不变，
            仍 127.0.0.1。 */}
        <SettingsField testId="cdp-debug-port-input" label={t("settings.cdpDebugPort.portLabel")} hint={t("settings.cdpDebugPort.portHint")}>
          <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
            <input
              className="mem-input"
              type="text"
              inputMode="numeric"
              min={0}
              max={65535}
              value={cdpPortValue}
              disabled={busy}
              onChange={(e) => setCdpPortDraft(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter") void saveCdpPort(); }}
              style={{ width: 120 }}
              aria-label={t("settings.cdpDebugPort.portLabel")}
              data-testid="cdp-debug-port-number"
            />
            <button
              className="btn btn--primary btn--small"
              type="button"
              disabled={busy || cdpPortDraft === null || cdpPortDraft === String(cdpPortShown)}
              onClick={() => void saveCdpPort()}
              data-testid="cdp-debug-port-save"
            >
              {t("settings.cdpDebugPort.portSave")}
            </button>
          </div>
        </SettingsField>
      </div>
    </div>
  );
}
