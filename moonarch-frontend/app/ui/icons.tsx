const paths = {
  copy: "M8 8h12v13H8z M16 5V3H4v14h2",
  check: "M4 12l5 5L20 6",
  overview: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  engine: "M2 12h4l3-8 5 16 3-8h5",
  radar: "M12 3a9 9 0 1 0 9 9 M12 7a5 5 0 1 0 5 5 M12 12l8-8",
  shield: "M12 3l8 3v6c0 5-5 8-8 10-3-2-8-5-8-10V6z M8.5 12l2.5 2.5 4.5-5",
  target:
    "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0z M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0z",
  positions: "M3 20h18 M5 16V9h3v7z M11 16V3h3v13z M17 16v-5h3v5z",
  layers: "M3 8l9-5 9 5-9 5z M3 12l9 5 9-5 M3 16l9 5 9-5",
  lab: "M9 3h6 M10 3v7l-6 9a1.5 1.5 0 0 0 1.5 2h13A1.5 1.5 0 0 0 20 19l-6-9V3 M7 15h10",
  wallet:
    "M4 7V5a1 1 0 0 1 1-1h13v3 M4 7h15a1 1 0 0 1 1 1v11H5a2 2 0 0 1-2-2V9a2 2 0 0 1 1-2z M20 11h-5v4h5",
  risk: "M12 3l10 17H2z M12 9v4 M12 16v.2",
  journal: "M5 3h14v18H5z M9 3v18 M12 8h4 M12 12h4",
  settings:
    "M3 7h4m4 0h10 M3 17h10m4 0h4 M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0z M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0z",
  cpu: "M6 6h12v12H6z M9 9h6v6H9z M9 3v3m6-3v3 M9 18v3m6-3v3 M3 9h3m-3 6h3 M18 9h3m-3 6h3",
  trend: "M3 17l6-6 4 4 8-10 M15 5h6v6",
  exposure: "M12 3v9h9a9 9 0 1 1-9-9z M16 3.8a9 9 0 0 1 4.2 4.2H16z",
  lock: "M5 10h14v11H5z M8 10V7a4 4 0 1 1 8 0v3 M12 14v3",
  menu: "M3 6h18 M3 12h18 M3 18h18",
  sidebar: "M3 4h18v16H3z M9 4v16 M16 9l-3 3 3 3",
  close: "M5 5l14 14 M19 5L5 19",
  user: "M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0z M4 21v-2a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v2",
  logout: "M10 4H4v16h6 M9 12h12 M16 7l5 5-5 5",
  arrow: "M4 12h15 M14 6l6 6-6 6",
  chevron: "M9 5l7 7-7 7",
  network: "M6 5h15l-3 3H3z M3 11h15l3 3H6z M6 17h15l-3 3H3z",
} as const;

export type IconName = keyof typeof paths;
export function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.65"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={paths[name]} />
    </svg>
  );
}
