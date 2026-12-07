import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "Autonomous Trade · moonarch.trade",
  description: "Solana spot market monitoring and paper trading workspace.",
  icons: { icon: { url: "/brand/moonarch-trade-icon.svg", type: "image/svg+xml", sizes: "any" } },
};

export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
