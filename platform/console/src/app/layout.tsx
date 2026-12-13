import type { Metadata } from "next";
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
  weight: ["400", "500", "600"],
});

// H-08: editorial serif for manuscript reading surfaces (loaded once, via
// next/font, never a render-blocking third-party stylesheet).
const editorial = Source_Serif_4({
  variable: "--font-serif-source",
  subsets: ["latin"],
  weight: ["400", "600", "700"],
});

export const metadata: Metadata = {
  title: "Kubona — Sovereign Quantum-AI Science Discovery Platform",
  description: "Autonomous quantum research observatory with post-QIR universal circuits, 4D flight recorder, and multi-agent tribunal governance.",
  icons: {
    icon: [
      { url: "/favicon.ico" },
      { url: "/favicon-32x32.png", sizes: "32x32", type: "image/png" },
      { url: "/favicon-16x16.png", sizes: "16x16", type: "image/png" },
      { url: "/assets/favicon_io/favicon.ico" },
      { url: "/assets/favicon_io/favicon-32x32.png", sizes: "32x32", type: "image/png" },
      { url: "/assets/favicon_io/favicon-16x16.png", sizes: "16x16", type: "image/png" },
    ],
    apple: [
      { url: "/apple-touch-icon.png", sizes: "180x180", type: "image/png" },
      { url: "/assets/favicon_io/apple-touch-icon.png", sizes: "180x180", type: "image/png" },
    ],
  },
  manifest: "/site.webmanifest",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html
      lang="en"
      data-theme="dark"
      suppressHydrationWarning
      className={`${geistSans.variable} ${jetbrains.variable} ${editorial.variable} dark h-full antialiased`}
    >
      <head>
        <script dangerouslySetInnerHTML={{ __html: APPEARANCE_PREPAINT_SCRIPT }} />
      </head>
      <body className="min-h-full flex flex-col bg-canvas text-text font-sovereign selection:bg-accent-soft selection:text-text">
        {/* Wave-2 a11y: page.tsx owns the single skip link + <main>
            landmarks; this wrapper stays a plain landmark container. */}
        <h1 className="sr-only">Kubona Sovereign Console</h1>
        <AppearanceSystemWatcher />
        <div id="main-content" tabIndex={-1}><ErrorBoundary>{children}</ErrorBoundary></div>
      </body>
    </html>
  );
}
