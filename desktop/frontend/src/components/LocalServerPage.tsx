import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";

import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { EXPERIMENT_FEATURE_TIERS } from "../lib/experimentTiers";
import type { SettingsView } from "../lib/settingsViewTypes";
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

/** appendServeListenPort is the tl2325 port-completion half of the QR exit:
 *  it runs AFTER scheme resolution inside buildServeConnectURLFromBase (two
 *  orthogonal halves of ONE exit). Port truth = ServePoolStatus.port read
 *  LIVE (nothing cached): a bare-local authority without :port gets the
 *  current listen port appended; an explicit port wins verbatim; tunnel
 *  domains are never touched; invalid listenPort skips completion so the
 *  legacy two-arg calls stay byte-identical (tl1536/tl2316 pins). */
function appendServeListenPort(b: string, listenPort: number): string {
  if (!Number.isInteger(listenPort) || listenPort <= 0 || listenPort > 65535) return b;
  const authority = b.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "").replace(/^\/\//, "").split("/")[0];
  if (!isBareLocalServeHost(authority) || authority.includes(":")) return b;
  return `${b}:${listenPort}`;
}

/** buildServeConnectURLFromBase is the custom-base constructor (tl1539): the
 *  QR encodes a tunnel/public base instead of the lan host:port pair. Token
 *  encoding is shared with buildServeConnectURL. tl2316 R2 threads the
 *  「启用 https」 switch into resolveBaseScheme (save/use split — scheme
 *  decided at URL generation); tl2325 adds listenPort (default 0 = skip).
 *  滚合并集（tl2316R2×tl2325）：出口一函数两正交半边——先 resolveBaseScheme
 *  拼 scheme 头（外层），后 appendServeListenPort 补端口（内层）；preferHttps
 *  居第 3 参，listenPort 居第 4 参（缺省 0，旧 2/3 参调用字节不变）。 */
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

/** LocalServerPage is the Settings → 集成与连接 → 本地服务 page (tl2493 three
 *  light cards: remote gateway / resident ACP listener / CDP debug endpoint).
 *  tl2493 contract: one-line title + purpose/status + a pill switch on the
 *  right (the fixed styles.css `.provider-capability-row__switch` face shared
 *  with tl2494/2495/2496; native input role=switch, ≥44×44 label hit area);
 *  wide screens = gateway full row + ACP/CDP side by side, narrow = stack.
 *  真实回显: pills read the SAVED config (ServePoolStatus.enabled /
 *  tl2493 snapshot experimentalACPListen / experimentalCDPDebugPort);
 *  config-on ≠ running (ACP running stays on ACPListenStatus). 未读到配置
 *  不可操作不能假报关: pending/failed reads render the pill disabled with a
 *  读取中/失败+重试 line. Per-card busy + seq: one card's flip writes only
 *  its own config, slow responses can't double-fire, stale late responses
 *  never clobber newer state; failure restores the previous value in-card. */
export function LocalServerPage({ s }: { s?: SettingsView | null } = {}) {
  const t = useT();
  const [status, setStatus] = useState<ServePoolStatus | null>(null);
  const [statusFailed, setStatusFailed] = useState(false);
  const [gateBusy, setGateBusy] = useState(false);
  const [gateKo, setGateKo] = useState("");
  const [gateKoRaw, setGateKoRaw] = useState("");
  const gateSeq = useRef(0);
  const [copied, setCopied] = useState(false);
  const [qrCopied, setQrCopied] = useState(false);
  const [showToken, setShowToken] = useState(false);
  const [portDraft, setPortDraft] = useState("");
  const [hostIdx, setHostIdx] = useState(0);
  // tl1855：ACP 常驻监听卡状态。tl2493：acpStatus 仍承载运行态三态 hint；
  // 回显改读快照投影 s.experimentalACPListen（tl2493 Go 半场补齐——此前
  // 快照无此字段，首帧读不到已保存配置）。
  const [acpStatus, setAcpStatus] = useState<Awaited<ReturnType<typeof app.ACPListenStatus>> | null>(null);
  const [acpRestartNeeded, setAcpRestartNeeded] = useState(false);
  // 乐观显示态：本页不走 SettingsPageShell 的 apply 链，s 快照不随翻转刷新
  // ——成功落值后本地记忆，防开关控件视觉态卡旧值导致重复请求旧值。
  const [acpOnLocal, setAcpOnLocal] = useState<boolean | null>(null);
  const [acpBusy, setAcpBusy] = useState(false);
  const [acpKo, setAcpKo] = useState("");
  const acpSeq = useRef(0);
  // tl1901：CDP 调试端口卡。tl2061：端口输入草稿 + 乐观落值（草稿 null =
  // 未编辑，跟随快照）。tl2493：同卡逐位 busy/seq/失败恢复。
  const [cdpRestartNeeded, setCdpRestartNeeded] = useState(false);
  const [cdpOnLocal, setCdpOnLocal] = useState<boolean | null>(null);
  const [cdpBusy, setCdpBusy] = useState(false);
  const [cdpKo, setCdpKo] = useState("");
  const cdpSeq = useRef(0);
  const [cdpPortLocal, setCdpPortLocal] = useState<number | null>(null);
  const [cdpPortDraft, setCdpPortDraft] = useState<string | null>(null);
  // tl2316：「启用 https」开关（扫码页，复制链接右侧；默认关）。本机偏好落
  // localStorage（serve.preferHttps.v1，与地址簿同存储，跨会话持久）。
  // tl2316 R2（用户 20261218 口径）：开关只喂 URL 生成的单点出口
  // （buildServeConnectURLFromBase → resolveBaseScheme）——无 scheme 的值按
  // 开关补 http/https 头，带 scheme 的值写死原样；地址簿存量与 base_override
  // 一律不改写（存侧 sanitizeBase 与开关完全解耦）。
  const [preferHttps, setPreferHttps] = useState<boolean>(loadPreferHttps);

  /** cardFail renders a classified cause beside its raw text inside ONE card
   *  (tl2493: errors never leak across cards — each mutator owns its line). */
  const cardFail = useCallback(
    (setKo: (v: string) => void, setKoRaw: ((v: string) => void) | null, e: unknown) => {
      setKo(t(`localserver.failure.${classifyServeFailure(String(e))}`));
      setKoRaw?.(String(e));
    },
    [t],
  );

  const refresh = useCallback(async () => {
    const seq = ++gateSeq.current;
    try {
      const st = await app.ServePoolStatus();
      if (seq !== gateSeq.current) return;
      setStatus(st);
      setPortDraft(String(st.port || ""));
      setStatusFailed(false);
      setGateKo("");
      setGateKoRaw("");
    } catch (e) {
      if (seq !== gateSeq.current) return;
      setStatusFailed(true);
      cardFail(setGateKo, setGateKoRaw, e);
    }
  }, [cardFail]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // tl1855：ACP 运行态按需加载（三态 hint 的 running/addr/err 半边；配置
  // 意图半边在快照）。try/catch 与 refresh() 同款——部分桥 mock 可无此方法，
  // 缺位时按「未知态」落默认 hint。
  useEffect(() => {
    let alive = true;
    const seq = ++acpSeq.current;
    try {
      void app.ACPListenStatus()
        .then((st) => {
          if (alive && seq === acpSeq.current) setAcpStatus(st);
        })
        .catch(() => {
          if (alive && seq === acpSeq.current) setAcpStatus(null);
        });
    } catch {
      if (alive) setAcpStatus(null);
    }
    return () => {
      alive = false;
    };
  }, []);

  // tl1855/tl2493：ACP 开关落值（键/SetExperimentalACPListen/重启语义不变；
  // 药丸形态）。逐卡 busy 禁连点；乐观态先行，失败回滚到快照值并在本卡提示；
  // 状态回读带 seq 防「旧请求晚到覆盖新请求」。
  const setAcpListen = async (next: boolean) => {
    if (acpBusy || s == null) return;
    const seq = ++acpSeq.current;
    setAcpBusy(true);
    setAcpOnLocal(next);
    setAcpKo("");
    try {
      await app.SetExperimentalACPListen(next);
      setAcpRestartNeeded(true);
      try {
        const st = await app.ACPListenStatus();
        if (seq === acpSeq.current) setAcpStatus(st);
      } catch {
        if (seq === acpSeq.current) setAcpStatus(null);
      }
    } catch (e) {
      if (seq === acpSeq.current) {
        setAcpOnLocal(null); // 失败恢复原值（回落快照）
        cardFail(setAcpKo, null, e);
      }
    } finally {
      if (seq === acpSeq.current) setAcpBusy(false);
    }
  };

  // tl1901/tl2493：CDP 开关落值（键/SetExperimentalCDPDebugPort/重启语义
  // 不变；药丸形态 + 逐卡 busy/seq/失败恢复）。
  const setCdpDebugPort = async (next: boolean) => {
    if (cdpBusy || s == null) return;
    const seq = ++cdpSeq.current;
    setCdpBusy(true);
    setCdpOnLocal(next);
    setCdpKo("");
    try {
      await app.SetExperimentalCDPDebugPort(next);
      if (seq === cdpSeq.current) setCdpRestartNeeded(true);
    } catch (e) {
      if (seq === cdpSeq.current) {
        setCdpOnLocal(null); // 失败恢复原值（回落快照）
        cardFail(setCdpKo, null, e);
      }
    } finally {
      if (seq === cdpSeq.current) setCdpBusy(false);
    }
  };

  // tl2061：CDP 端口偏好落值（SetCDPDebugPort；0 = 随机端口=现行为默认，
  // 1-65535 = 固定端口）。与开关同卡同重启语义——落值后亮重启横幅。
  const saveCdpPort = async () => {
    if (cdpBusy || s == null) return;
    const next = Number.parseInt(String(cdpPortDraft ?? "").trim(), 10);
    if (!Number.isFinite(next) || next < 0 || next > 65535) {
      setCdpKo(t("settings.cdpDebugPort.portInvalid"));
      return;
    }
    const seq = ++cdpSeq.current;
    setCdpBusy(true);
    try {
      await app.SetCDPDebugPort(next);
      if (seq === cdpSeq.current) {
        setCdpPortLocal(next);
        setCdpRestartNeeded(true);
        setCdpKo("");
      }
    } catch (e) {
      if (seq === cdpSeq.current) cardFail(setCdpKo, null, e);
    } finally {
      if (seq === cdpSeq.current) setCdpBusy(false);
    }
  };

  // Task 130/tl2493: gateway pill. Only ONE in-flight gateway write at a
  // time (busy disables the whole card's controls); the follow-up refresh
  // carries the seq so a slow stale status can't clobber a newer one.
  const toggleGateway = async (next: boolean) => {
    if (gateBusy || status == null) return;
    const seq = ++gateSeq.current;
    setGateBusy(true);
    setGateKo("");
    setGateKoRaw("");
    try {
      await app.SetServePoolEnabled(next);
      const st = await app.ServePoolStatus();
      if (seq !== gateSeq.current) return;
      setStatus(st);
      setPortDraft(String(st.port || ""));
      setStatusFailed(false);
    } catch (e) {
      if (seq !== gateSeq.current) return;
      cardFail(setGateKo, setGateKoRaw, e);
    } finally {
      if (seq === gateSeq.current) setGateBusy(false);
    }
  };

  const copyToken = async () => {
    if (!status?.token) return;
    try {
      await navigator.clipboard.writeText(status.token);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      setGateKo(t("localserver.copyFailed"));
    }
  };

  const copyConnectLink = async () => {
    if (!qrURL) return;
    try {
      await navigator.clipboard.writeText(qrURL);
      setQrCopied(true);
      setTimeout(() => setQrCopied(false), 1500);
    } catch {
      setGateKo(t("localserver.copyFailed"));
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
    if (!status || gateBusy) return;
    const next = Number.parseInt(String(portDraft).trim(), 10);
    if (!Number.isFinite(next) || next < 1 || next > 65535) {
      setGateKo(t("localserver.portInvalid"));
      return;
    }
    if (next === status.port) return;
    const seq = ++gateSeq.current;
    setGateBusy(true);
    try {
      await app.SetServePoolPort(next);
      const st = await app.ServePoolStatus();
      if (seq !== gateSeq.current) return;
      setStatus(st);
      setPortDraft(String(st.port || ""));
      setStatusFailed(false);
    } catch (e) {
      if (seq !== gateSeq.current) return;
      cardFail(setGateKo, setGateKoRaw, e);
    } finally {
      if (seq === gateSeq.current) setGateBusy(false);
    }
  };

  // tl2205: address switching via ServeAddressPicker. The backend override
  // channel keeps its single-value semantics but its meaning narrows to "the
  // currently selected CUSTOM address" ("" = builtin lan mode) - the address
  // book itself lives in the picker's localStorage. The draft is trimmed here;
  // the Go side re-trims in storage as defense.
  const pickCustomBase = async (base: string) => {
    if (gateBusy) return;
    const next = base.trim();
    if (next === (status?.base_override ?? "").trim()) return;
    const seq = ++gateSeq.current;
    setGateBusy(true);
    try {
      await app.SetServePoolConnectBase(next);
      const st = await app.ServePoolStatus();
      if (seq !== gateSeq.current) return;
      setStatus(st);
      setPortDraft(String(st.port || ""));
    } catch (e) {
      if (seq !== gateSeq.current) return;
      cardFail(setGateKo, setGateKoRaw, e);
    } finally {
      if (seq === gateSeq.current) setGateBusy(false);
    }
  };

  // tl2205: picking a builtin host switches hostIdx locally and clears the
  // override when one was active (R3 append-not-replace: builtin hosts stay
  // selectable no matter how many custom addresses exist).
  const pickBuiltinHost = async (idx: number) => {
    if (gateBusy) return;
    setHostIdx(idx);
    if ((status?.base_override ?? "").trim() !== "") await pickCustomBase("");
  };

  const on = !!status?.enabled;
  const running = !!status?.running;
  // tl1855/tl2493：ACP 卡派生态。回显=快照 ⊕ 乐观翻转；s 未读到时不可操作
  // 不假报关（显示 读取中）。运行态=acpStatus（enabled≠running 分开表达）。
  const acpSnapshotOn = Boolean(s?.experimentalACPListen);
  const acpOn = acpOnLocal ?? acpSnapshotOn;
  const acpHint = s == null
    ? t("localserver.card.readingConfig")
    : acpKo
      ? acpKo
      : acpStatus && acpStatus.err
        ? `${t("settings.acpListen.notRunning")} ${acpStatus.err}`
        : acpStatus && acpStatus.running
          ? `${t("settings.acpListen.running")} ${acpStatus.addr}`
          : acpOn && acpStatus && !acpStatus.running
            ? t("settings.acpListen.awaitRestart")
            : t("settings.acpListenHint");
  // tl1901/tl2493：CDP 卡派生态（快照 ⊕ 乐观翻转；无运行时状态查询面）。
  const cdpSnapshotOn = Boolean(s?.experimentalCDPDebugPort);
  const cdpOn = cdpOnLocal ?? cdpSnapshotOn;
  const cdpHint = s == null ? t("localserver.card.readingConfig") : cdpKo || t("settings.cdpDebugPortHint");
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
  // tl2493: gateway card status line — pending/failed/off/running, never a
  // default-off look while the read is unresolved (不能假报关).
  const gateStatusLine = statusFailed
    ? gateKo
    : status === null
      ? t("settings.loading")
      : running
        ? t("localserver.running")
        : t("localserver.off");

  return (
    <div className="settings-page">
      <style>{`
        /* tl2493：三卡布局（宽屏网关整行 ACP/CDP 并排、窄屏纵排）；开关复用
           styles.css 固定药丸面；label 热区 ≥44×44 CSS px。 */
        .lsp-cards { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; margin-bottom: 16px; }
        .lsp-card { margin-bottom: 0; }
        .lsp-card__head { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; margin-bottom: 12px; }
        .lsp-card__copy { min-width: 0; flex: 1 1 auto; }
        .lsp-card__copy .settings-section__header { margin-bottom: 0; }
        .lsp-card__status { margin: 4px 0 0 0; color: var(--fg-dim); font-size: var(--font-caption); line-height: 1.45; }
        .lsp-card__status[data-on="true"] { color: var(--ok, var(--fg)); }
        .lsp-card__error { margin: 8px 0 0 0; }
        .lsp-card__error .settings-error__detail { color: var(--fg-faint); font-size: var(--text-xs); word-break: break-all; }
        /* 开关热区：label 承载 44×44 点击区，input 保持 36×20 药丸外观。 */
        .lsp-switch { display: inline-flex; align-items: center; justify-content: center; flex: none; min-width: 44px; min-height: 44px; border-radius: 12px; cursor: pointer; }
        .lsp-card__body > .settings-field:first-child { border-top: none; padding-top: 0; }
        @media (min-width: 900px) {
          .lsp-cards { grid-template-columns: repeat(2, minmax(0, 1fr)); align-items: start; }
          .lsp-card--gateway { grid-column: 1 / -1; }
        }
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
      <div className="lsp-cards">
        {/* 卡 1：远程网关（serve-pool）。药丸=enable 即时启停；关态配置入口
            （端口/监听地址/Token/扫码/下载）保留在卡内。 */}
        <section className="settings-section lsp-card lsp-card--gateway" data-testid="gateway-section">
          <div className="lsp-card__head">
            <div className="settings-section__header lsp-card__copy">
              <h3>{t("localserver.card.gatewayTitle")}</h3>
              <p className="lsp-card__status" data-testid="gateway-status" data-on={running ? "true" : "false"}>
                {gateStatusLine}
                {statusFailed && (
                  <>
                    {" "}
                    <button className="btn btn--secondary btn--small" type="button" onClick={() => void refresh()}>
                      {t("common.retry")}
                    </button>
                  </>
                )}
              </p>
            </div>
            <label className="lsp-switch" data-testid="gateway-toggle">
              <input
                className="provider-capability-row__switch"
                type="checkbox"
                role="switch"
                checked={on}
                disabled={gateBusy || status === null}
                onChange={(event) => void toggleGateway(event.target.checked)}
                aria-label={t("localserver.enable")}
              />
            </label>
          </div>
          <p className="lsp-card__status">{t("localserver.enableHint")}</p>
          {gateKo && (
            <div className="settings-error lsp-card__error" role="alert">
              {gateKo}
              {gateKoRaw && <div className="settings-error__detail">{gateKoRaw}</div>}
            </div>
          )}

          <div className="lsp-card__body">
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
                  disabled={gateBusy || status === null}
                  onChange={(e) => setPortDraft(e.target.value)}
                  onKeyDown={(e) => { if (e.key === "Enter") void savePort(); }}
                  style={{ width: 120 }}
                  aria-label={t("localserver.port")}
                />
                <button className="btn btn--primary btn--small" type="button" disabled={gateBusy || status === null || !portDraft} onClick={() => void savePort()}>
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
                <button className="btn btn--secondary btn--small" onClick={() => void refresh()} disabled={gateBusy}>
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
                        ▼ affordance) with the gear-managed custom address book. */}
                    <ServeAddressPicker
                      builtinHosts={lanHosts}
                      activeBuiltinIdx={Math.min(hostIdx, Math.max(lanHosts.length - 1, 0))}
                      activeCustomBase={baseOverride}
                      busy={gateBusy}
                      onPickBuiltin={(idx) => void pickBuiltinHost(idx)}
                      onPickCustom={(base) => void pickCustomBase(base)}
                    />
                    <code style={{ wordBreak: "break-all", fontSize: "var(--text-sm)" }}>{qrURL}</code>
                    <div className="settings-actions">
                      <button className="btn btn--secondary btn--small" onClick={copyConnectLink} type="button">
                        {qrCopied ? t("localserver.copied") : t("localserver.qrCopyLink")}
                      </button>
                      {/* tl2316：「启用 https」开关（复制链接右侧，默认关）。 */}
                      <button
                        className="btn btn--secondary btn--small serve-https-toggle"
                        data-testid="serve-https-toggle"
                        type="button"
                        aria-pressed={preferHttps}
                        title={t("localserver.qrHttpsHint")}
                        disabled={gateBusy}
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
        </section>

        {/* 卡 2：ACP 常驻监听（tl1855 件②归位本页；tl2493 药丸化 + 快照回显）。
            配置意图=快照 experimentalACPListen，运行态=ACPListenStatus——配置开
            ≠正在监听（重启生效由横幅与三态 hint 表达）。 */}
        <section className="settings-section lsp-card" data-testid="acp-listen-section">
          <div className="lsp-card__head">
            <div className="settings-section__header lsp-card__copy">
              <h3>
                {t("localserver.card.acpTitle")}
                <TierBadge tier={EXPERIMENT_FEATURE_TIERS.acpListen} translator={t} />
              </h3>
              <p className="lsp-card__status" data-testid="acp-listen-status" data-on={acpOn && s != null ? "true" : "false"}>
                {acpHint}
              </p>
            </div>
            <label className="lsp-switch" data-testid="acp-listen-toggle-label">
              <input
                className="provider-capability-row__switch"
                type="checkbox"
                role="switch"
                checked={acpOn}
                disabled={acpBusy || s == null}
                onChange={(event) => void setAcpListen(event.target.checked)}
                aria-label={t("settings.acpListen")}
                data-testid="acp-listen-toggle"
              />
            </label>
          </div>
          <p className="lsp-card__status">{t("settings.acpListenHint")}</p>
          {acpKo && <div className="settings-error lsp-card__error" role="alert">{acpKo}</div>}
          {acpRestartNeeded ? (
            <div className="banner settings-restart-banner" role="status">
              <span>{t("settings.restartRequired")}</span>
              <button
                type="button"
                className="btn btn--primary btn--sm settings-restart-banner__action"
                disabled={acpBusy}
                onClick={() => void app.RestartDesktop()}
              >
                {t("settings.restartNow")}
              </button>
            </div>
          ) : null}
        </section>

        {/* 卡 3：CDP 调试端口（tl1901 恢复形归位本页；tl2493 药丸化）。ships
            off、重启生效；端口偏好行随卡（0=随机）。 */}
        <section className="settings-section lsp-card" data-testid="cdp-debug-port-section">
          <div className="lsp-card__head">
            <div className="settings-section__header lsp-card__copy">
              <h3>
                {t("localserver.card.cdpTitle")}
                <TierBadge tier={EXPERIMENT_FEATURE_TIERS.cdpDebugPort} translator={t} />
              </h3>
              <p className="lsp-card__status" data-testid="cdp-debug-port-status" data-on={cdpOn && s != null ? "true" : "false"}>
                {cdpHint}
              </p>
            </div>
            <label className="lsp-switch" data-testid="cdp-debug-port-toggle-label">
              <input
                className="provider-capability-row__switch"
                type="checkbox"
                role="switch"
                checked={cdpOn}
                disabled={cdpBusy || s == null}
                onChange={(event) => void setCdpDebugPort(event.target.checked)}
                aria-label={t("settings.cdpDebugPort")}
                data-testid="cdp-debug-port-toggle"
              />
            </label>
          </div>
          {cdpKo && <div className="settings-error lsp-card__error" role="alert">{cdpKo}</div>}
          {cdpRestartNeeded ? (
            <div className="banner settings-restart-banner" role="status">
              <span>{t("settings.restartRequired")}</span>
              <button
                type="button"
                className="btn btn--primary btn--sm settings-restart-banner__action"
                disabled={cdpBusy}
                onClick={() => void app.RestartDesktop()}
              >
                {t("settings.restartNow")}
              </button>
            </div>
          ) : null}

          {/* tl2061：端口偏好单输入框（无额外开关——0=随机=现行为默认）。 */}
          <div className="settings-field" data-testid="cdp-debug-port-input">
            <div className="settings-field__label">{t("settings.cdpDebugPort.portLabel")}</div>
            <div className="settings-field__value" style={{ display: "flex", gap: 8, alignItems: "center" }}>
              <input
                className="mem-input"
                type="text"
                inputMode="numeric"
                min={0}
                max={65535}
                value={cdpPortValue}
                disabled={cdpBusy || s == null}
                onChange={(e) => setCdpPortDraft(e.target.value)}
                onKeyDown={(e) => { if (e.key === "Enter") void saveCdpPort(); }}
                style={{ width: 120 }}
                aria-label={t("settings.cdpDebugPort.portLabel")}
                data-testid="cdp-debug-port-number"
              />
              <button
                className="btn btn--primary btn--small"
                type="button"
                disabled={cdpBusy || s == null || cdpPortDraft === null || cdpPortDraft === String(cdpPortShown)}
                onClick={() => void saveCdpPort()}
                data-testid="cdp-debug-port-save"
              >
                {t("settings.cdpDebugPort.portSave")}
              </button>
            </div>
            <small>{t("settings.cdpDebugPort.portHint")}</small>
          </div>
        </section>
      </div>
    </div>
  );
}
