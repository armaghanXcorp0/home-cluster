export function BrandMark() {
  return (
    <div className="brand-mark" aria-hidden="true">
      <span />
      <span />
      <span />
      <span />
    </div>
  );
}

type StatusDotProps = { tone?: "muted" | "warning" | "success" };

export function StatusDot({ tone = "muted" }: StatusDotProps) {
  return <span className={"status-dot status-dot--" + tone} aria-hidden="true" />;
}
