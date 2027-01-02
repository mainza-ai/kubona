import type { Metadata } from "next";
import { headers } from "next/headers";
import { Geist, JetBrains_Mono, Source_Serif_4 } from "next/font/google";
import "./globals.css";
import { APPEARANCE_PREPAINT_SCRIPT } from "@/lib/appearance-prepaint";
import { AppearanceSystemWatcher } from "@/components/AppearanceSystemWatcher";
import { ErrorBoundary } from "@/components/ErrorBoundary";

const geistSans = Geist({
  variable: "--font-geist-sans",
  subsets: ["latin"],
});

const jetbrains = JetBrains_Mono({
  variable: "--font-jetbrains",
  subsets: ["latin"],
  weight: ["400", "500"],
  // Code/metrics face: loaded on demand by the monospace utility rather than
  // preloaded on every shell boot (the transfer budget is measured cold).
  preload: false,
});

// H-08: editorial serif for manuscript reading surfaces (loaded once, via
// next/font, never a render-blocking third-party stylesheet).
const editorial = Source_Serif_4({
  variable: "--font-serif-source",
  subsets: ["latin"],
  weight: ["400", "600", "700"],
  // Manuscript-only face: do not preload it on the shell/workspace routes,
  // where it is never used. The reading surfaces still load it on demand.
  preload: false,
});

export const metadata: Metadata = {
  title: "Kubona — Sovereign Quantum-AI Science Discovery Platform",
  description: "Sovereign quantum-AI science discovery platform.",
  // One canonical icon set. The previous duplicate /assets/favicon_io links
  // made every cold boot fetch the same icons twice.
  icons: {
    icon: [
      { url: "/favicon.ico" },
      { url: "/favicon-32x32.png", sizes: "32x32", type: "image/png" },
      { url: "/favicon-16x16.png", sizes: "16x16", type: "image/png" },
    ],
    apple: [{ url: "/apple-touch-icon.png", sizes: "180x180", type: "image/png" }],
  },
  manifest: "/site.webmanifest",
};

export default async function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  const nonce = (await headers()).get("x-nonce") ?? undefined;
  return (
    <html
      lang="en"
      data-theme="dark"
      suppressHydrationWarning
      className={`${geistSans.variable} ${jetbrains.variable} ${editorial.variable} dark h-full antialiased`}
    >
      <head>
        <script nonce={nonce} dangerouslySetInnerHTML={{ __html: APPEARANCE_PREPAINT_SCRIPT }} />
      </head>
      <body className="min-h-full flex flex-col bg-canvas text-text font-sovereign selection:bg-accent-soft selection:text-text">
        {/* Persistent root Machado CVD optical simulation filter definitions (DEF-10 fix) */}
        <svg className="sr-only" aria-hidden="true" width="0" height="0">
          <defs>
            <filter id="kubona-cvd-protanopia">
              <feColorMatrix
                type="matrix"
                values="0.567 0.433 0 0 0  0.558 0.442 0 0 0  0 0.242 0.758 0 0  0 0 0 1 0"
              />
            </filter>
            <filter id="kubona-cvd-deuteranopia">
              <feColorMatrix
                type="matrix"
                values="0.625 0.375 0 0 0  0.700 0.300 0 0 0  0 0.300 0.700 0 0  0 0 0 1 0"
              />
            </filter>
            <filter id="kubona-cvd-tritanopia">
              <feColorMatrix
                type="matrix"
                values="0.950 0.050 0 0 0  0 0.433 0.567 0 0  0 0.475 0.525 0 0  0 0 0 1 0"
              />
            </filter>
          </defs>
        </svg>
        {/* Wave-2 a11y: page.tsx owns the single skip link + <main>
            landmarks; this wrapper stays a plain landmark container. */}
        <h1 className="sr-only">Kubona Sovereign Console</h1>
        <AppearanceSystemWatcher />
        <div id="main-content" tabIndex={-1}><ErrorBoundary>{children}</ErrorBoundary></div>
      </body>
    </html>
  );
}
