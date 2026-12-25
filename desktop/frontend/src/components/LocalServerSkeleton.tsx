import { useT } from "../lib/i18n";

// tl2493：本地服务页懒加载骨架——chunk 未就绪的首帧先出三张卡标题
// （远程网关 / ACP 常驻监听 / CDP 调试端口），定位感先于数据。纯静态 JSX
// 不触碰 ServePoolStatus / ACPListenStatus；标题键与页内三卡共用，
// 骨架→真卡标题逐字一致，切 chunk 不跳位。
const CARDS = [
  { id: "gateway", titleKey: "localserver.card.gatewayTitle" },
  { id: "acp", titleKey: "localserver.card.acpTitle" },
  { id: "cdp", titleKey: "localserver.card.cdpTitle" },
] as const;

export function LocalServerSkeleton() {
  const t = useT();
  return (
    <div data-testid="lsp-skeleton" aria-busy="true">
      {CARDS.map((card) => (
        <section className="settings-section" key={card.id}>
          <div className="settings-section__header">
            <h3>{t(card.titleKey)}</h3>
            <p>{t("settings.loading")}</p>
          </div>
        </section>
      ))}
    </div>
  );
}
