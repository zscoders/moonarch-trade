import Link from "next/link";
import type { ComponentProps, ReactNode } from "react";
import { Icon, type IconName } from "./icons";
import { Skeleton } from "./skeleton";

function classes(...names: (string | undefined | false)[]) {
  return names.filter(Boolean).join(" ");
}

type ButtonVariant = "primary" | "secondary" | "quiet";
export function Button({
  variant = "secondary",
  className,
  type = "button",
  ...props
}: ComponentProps<"button"> & { variant?: ButtonVariant }) {
  return (
    <button
      {...props}
      type={type}
      className={classes("btn", variant, className)}
    />
  );
}
export function ButtonLink({
  variant = "secondary",
  className,
  ...props
}: ComponentProps<typeof Link> & { variant?: ButtonVariant }) {
  return <Link {...props} className={classes("btn", variant, className)} />;
}
export function Choice({
  selected,
  ...props
}: ComponentProps<"button"> & { selected: boolean }) {
  return <Button {...props} aria-pressed={selected} className="choice" />;
}
export function Select(props: ComponentProps<"select">) {
  return <select {...props} className={classes("control", props.className)} />;
}
export function Input(props: ComponentProps<"input">) {
  return (
    <input
      {...props}
      className={classes(
        props.type === "checkbox" ? "checkbox" : "control",
        props.className,
      )}
    />
  );
}
export function Field({ className, ...props }: ComponentProps<"label">) {
  return <label {...props} className={classes("field", className)} />;
}
export function Card({
  as: Tag = "section",
  className,
  ...props
}: Omit<ComponentProps<"section">, "ref"> & {
  as?: "div" | "section" | "article" | "details";
}) {
  return <Tag {...props} className={classes("panel", className)} />;
}
export function CardHeader({
  title,
  id,
  children,
}: {
  title: ReactNode;
  id?: string;
  children?: ReactNode;
}) {
  return (
    <div className="panelhead">
      <h2 id={id}>{title}</h2>
      {children}
    </div>
  );
}
export function PageHeading({
  title,
  description,
  id,
  children,
}: {
  title: string;
  description?: string;
  id?: string;
  children?: ReactNode;
}) {
  return (
    <div className="pagehead">
      <div>
        <h1 id={id}>{title}</h1>
        {description && <p>{description}</p>}
      </div>
      {children}
    </div>
  );
}
export function Badge({
  tone,
  children,
}: {
  tone?: string;
  children: ReactNode;
}) {
  return <span className={classes("tag", tone)}>{children}</span>;
}
export function Note({ className, ...props }: ComponentProps<"p">) {
  return <p {...props} className={classes("note", className)} />;
}
export function Empty({ className, ...props }: ComponentProps<"div">) {
  return <div {...props} className={classes("empty", className)} />;
}
export function Metric({
  label,
  value,
  note,
  tone,
  icon,
  loading = false,
}: {
  label: ReactNode;
  value: ReactNode;
  note: ReactNode;
  tone?: string;
  icon?: IconName;
  loading?: boolean;
}) {
  return (
    <Card as="div" className="metric">
      <div className="metric-label">
        {label}
        {icon && <Icon name={icon} size={17} />}
      </div>
      <strong className={classes("value", tone)}>{loading
        ? <Skeleton variant="value" label={typeof label === "string" ? "Loading " + label : "Loading metric"} />
        : value}</strong>
      <Note>{note}</Note>
    </Card>
  );
}
