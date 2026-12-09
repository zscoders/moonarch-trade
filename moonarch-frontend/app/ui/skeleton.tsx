type SkeletonProps = {
  label: string;
  variant?: "rows" | "table" | "metrics" | "button" | "value";
};

export function Skeleton({ label, variant = "rows" }: SkeletonProps) {
  const count = { rows: 3, table: 12, metrics: 4, button: 1, value: 1 }[variant];
  const Tag = variant === "value" ? "span" : "div";
  return (
    <Tag className={`skeleton skeleton-${variant}`} role="status" aria-label={label}>
      {Array.from({ length: count }, (_, i) => <span key={i} aria-hidden="true" />)}
    </Tag>
  );
}
