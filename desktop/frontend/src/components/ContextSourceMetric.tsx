export function SourceMetric({
  label,
  value,
  title,
  metricValue = false,
  locale,
}: {
  label: string;
  value: string;
  title?: string;
  metricValue?: boolean;
  locale?: string;
}) {
  const exactTitle = title && title !== value ? title : undefined;
  return (
    <div className="context-panel__source-metric" aria-label={exactTitle ? `${label}: ${exactTitle}` : undefined}>
      <span>{label}</span>
      <strong className={metricValue ? "context-panel__metric-value" : undefined} title={exactTitle}>
        {metricValue ? <MetricValueText value={value} locale={locale} /> : value}
      </strong>
    </div>
  );
}

const metricGroupByLocale = new Map<string, string | undefined>();

function MetricValueText({ value, locale }: { value: string; locale?: string }) {
  if (!/\d/.test(value)) return value;
  const localeKey = locale ?? "default";
  let group = metricGroupByLocale.get(localeKey);
  if (!metricGroupByLocale.has(localeKey)) {
    group = new Intl.NumberFormat(locale).formatToParts(123456789).find((part) => part.type === "group")?.value;
    metricGroupByLocale.set(localeKey, group);
  }
  return value.split(" + ").map((unit, index) => {
    const chunks = group ? unit.split(group) : [unit];
    return (
      <span className="context-panel__metric-unit" key={index}>
        {chunks.map((chunk, chunkIndex) => (
          <span className="context-panel__metric-group" key={chunkIndex}>
            {chunkIndex === 0 && index > 0 ? " + " : ""}{chunk}{chunkIndex < chunks.length - 1 ? group : ""}
            {chunkIndex < chunks.length - 1 && <wbr />}
          </span>
        ))}
      </span>
    );
  });
}
