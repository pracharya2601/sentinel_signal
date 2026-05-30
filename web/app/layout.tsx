import type { Metadata } from "next";
import { Inter, JetBrains_Mono } from "next/font/google";
import { AppShell } from "@/components/shell/app-shell";
import { api } from "@/lib/api";
import "./globals.css";

const inter = Inter({
  variable: "--font-inter",
  subsets: ["latin"],
  display: "swap",
});

const jetbrainsMono = JetBrains_Mono({
  variable: "--font-jetbrains-mono",
  subsets: ["latin"],
  display: "swap",
});

export const metadata: Metadata = {
  title: "SentinelSignal",
  description: "Account intelligence with human-stewarded AI enrichment.",
};

// Force the layout to recompute the pending count whenever a page is
// requested. Cheap call, lets the sidebar badge stay honest after
// approve/reject.
export const dynamic = "force-dynamic";

async function loadPendingCount(): Promise<number | undefined> {
  try {
    const { proposals } = await api.enrichment.ListProposals();
    return proposals.length;
  } catch {
    // Encore offline during dev — render the shell anyway.
    return undefined;
  }
}

export default async function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  const pendingCount = await loadPendingCount();

  return (
    <html
      lang="en"
      className={`${inter.variable} ${jetbrainsMono.variable} antialiased`}
      data-sidebar="expanded"
    >
      <body className="overflow-hidden">
        <AppShell pendingCount={pendingCount}>{children}</AppShell>
      </body>
    </html>
  );
}
