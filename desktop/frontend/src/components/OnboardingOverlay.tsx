import { useCallback, useEffect, useRef, useState } from "react";
import logo from "../assets/logo.svg";
import { useT } from "../lib/i18n";
import { app, openExternal } from "../lib/bridge";

// Full-window first-run guide: DeepSeek stays the fastest path, while users can
// open the provider settings or defer setup without being trapped in the gate.
// tl2440: every failure maps to one of four fixed, actionable buckets and the
// raw upstream message is never rendered — the backend wraps the provider's
// error body verbatim ("validate: balance: status 401: <body>"), which can
// echo the submitted key or auth headers, so details stay sanitized.

export type ConnectErrorKind = "auth" | "forbidden" | "network" | "unknown";

// Buckets are matched in strictness order: 401 (bad key) before 403 (key ok,
// account lacks access) before transport failures. Only reliably detectable
// classes get a specific reason; everything else falls back to the generic
// "couldn't connect" copy instead of exposing upstream text.
export function classifyConnectError(message: string): ConnectErrorKind {
  const msg = message.toLowerCase();
  if (/status[ :_-]*401|unauthorized|invalid[ _-]?api[ _-]?key|authentication/.test(msg)) return "auth";
  if (/status[ :_-]*403|forbidden|permission denied|insufficient/.test(msg)) return "forbidden";
  if (/deadline|timeout|timed[ _-]?out|dial|connection refused|no such host|network|unreachable|reset by peer|\beof\b/.test(msg)) return "network";
  return "unknown";
}

export function OnboardingOverlay({
  onComplete,
  onChooseProvider,
  onSkip,
}: {
  onComplete: () => void;
  onChooseProvider: () => void;
  onSkip: () => void;
}) {
  const t = useT();
  const [value, setValue] = useState("");
  const [state, setState] = useState<"idle" | "validating" | "error">("idle");
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  // tl2440: a result that arrives after the user skipped or the gate was torn
  // down must neither re-complete the flow nor yank focus back.
  const aliveRef = useRef(true);
  useEffect(() => () => {
    aliveRef.current = false;
  }, []);

  const submit = useCallback(async () => {
    if (state === "validating") return;
    const key = value.trim();
    if (!key) {
      setError(t("onboarding.error.empty"));
      setState("error");
      inputRef.current?.focus();
      return;
    }
    setState("validating");
    setError(null);
    try {
      await app.ConnectKey(key);
      if (!aliveRef.current) return;
      onComplete();
    } catch (e) {
      if (!aliveRef.current) return;
      const msg = e instanceof Error ? e.message : String(e);
      // Never render msg itself — only the sanitized bucket copy.
      const kind = classifyConnectError(msg);
      setError(t(`onboarding.error.${kind === "auth" ? "authFailed" : kind}`));
      setState("error");
      // The typed key is kept so a fix-up retry is one keystroke away.
      inputRef.current?.focus();
      inputRef.current?.select();
    }
  }, [t, value, state, onComplete]);

  return (
    <div className="onboarding" role="dialog" aria-modal="true" aria-labelledby="onboarding-title">
      <div className="onboarding__card">
        <img src={logo} className="onboarding__logo" alt="Reasonix" draggable={false} />
        <div id="onboarding-title" className="onboarding__title">{t("onboarding.title")}</div>

        <label className="onboarding__label" htmlFor="onboarding-key">
          {t("onboarding.inputLabel")}
        </label>
        {/* tl2440: say where validation goes before the user types. */}
        <div className="onboarding__note">{t("onboarding.validateWhere")}</div>
        <input
          id="onboarding-key"
          ref={inputRef}
          className="onboarding__input"
          type="password"
          autoComplete="off"
          spellCheck={false}
          autoFocus
          placeholder={t("onboarding.inputPlaceholder")}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            if (state === "error") setState("idle");
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && state !== "validating") {
              e.preventDefault();
              void submit();
            }
          }}
          disabled={state === "validating"}
        />

        {state === "error" && error && (
          <div className="onboarding__error" role="alert">
            {error}
          </div>
        )}

        <button
          className="onboarding__submit"
          onClick={() => void submit()}
          disabled={state === "validating"}
        >
          {state === "validating" ? (
            <>
              <span className="onboarding__spinner" />
              {t("onboarding.validating")}
            </>
          ) : (
            t("onboarding.submit")
          )}
        </button>

        <button
          type="button"
          className="onboarding__provider"
          onClick={onChooseProvider}
          disabled={state === "validating"}
        >
          {t("onboarding.chooseProvider")}
        </button>

        <div className="onboarding__links">
          <button
            type="button"
            className="onboarding__link"
            onClick={() => openExternal("https://platform.deepseek.com/api_keys")}
          >
            {t("onboarding.getKey")}
          </button>
        </div>

        <button
          type="button"
          className="onboarding__skip"
          onClick={onSkip}
          disabled={state === "validating"}
        >
          {t("onboarding.skip")}
        </button>
      </div>
    </div>
  );
}
