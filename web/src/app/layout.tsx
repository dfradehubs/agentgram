import type { Metadata } from "next";
import { IBM_Plex_Sans, IBM_Plex_Mono } from "next/font/google";
import "./globals.css";
import { AgentProvider } from "@/contexts/AgentContext";
import { SessionProvider } from "@/contexts/SessionContext";
import { UserProvider } from "@/contexts/UserContext";
import { PreferencesProvider } from "@/contexts/PreferencesContext";
import { ConfigProvider } from "@/contexts/ConfigContext";
import { MCPProvider } from "@/contexts/MCPContext";
import { BackgroundStreamProvider } from "@/contexts/BackgroundStreamContext";
import { ReadStateProvider } from "@/contexts/ReadStateContext";
import { Toaster } from "sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import { ShellProvider } from "@/contexts/ShellContext";
import { CommandPalette } from "@/components/layout/CommandPalette";

const plexSans = IBM_Plex_Sans({
  variable: "--font-plex-sans",
  subsets: ["latin"],
  weight: ["400", "500", "600", "700"],
});

const plexMono = IBM_Plex_Mono({
  variable: "--font-plex-mono",
  subsets: ["latin"],
  weight: ["400", "500"],
});

export const metadata: Metadata = {
  title: "Agentgram — MCP & agent gateway",
  description: "Self-hosted gateway for MCP servers and AI agents",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />
        <link rel="icon" href="/agentgram-logo.svg" type="image/svg+xml" />
        {/* SECURITY: Safe — static string literal, no user input. Do not add dynamic data here. */}
        <script
          dangerouslySetInnerHTML={{
            __html: `(function(){try{var s=localStorage.getItem('agentgram-preferences');var p=s?JSON.parse(s):{};var t=p.theme||'system';if(t==='dark'||(t==='system'&&matchMedia('(prefers-color-scheme:dark)').matches))document.documentElement.classList.add('dark');document.documentElement.lang=p.locale||'en'}catch(e){if(matchMedia('(prefers-color-scheme:dark)').matches)document.documentElement.classList.add('dark')}})()`,
          }}
        />
      </head>
      <body
        className={`${plexSans.variable} ${plexMono.variable} antialiased`}
      >
        <PreferencesProvider>
          <ConfigProvider>
            <UserProvider>
              <AgentProvider>
                <MCPProvider>
                  <SessionProvider>
                    <ReadStateProvider>
                      <BackgroundStreamProvider>
                        <TooltipProvider>
                          <ShellProvider>
                            {children}
                            <CommandPalette />
                          </ShellProvider>
                        </TooltipProvider>
                      </BackgroundStreamProvider>
                    </ReadStateProvider>
                  </SessionProvider>
                  <Toaster position="bottom-right" richColors closeButton />
                </MCPProvider>
              </AgentProvider>
            </UserProvider>
          </ConfigProvider>
        </PreferencesProvider>
      </body>
    </html>
  );
}
