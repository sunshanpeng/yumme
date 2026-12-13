import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// Self-hosted fonts (latin subsets only, CSP-safe, zero external requests).
import "@fontsource/ibm-plex-sans/latin-400.css";
import "@fontsource/ibm-plex-sans/latin-500.css";
import "@fontsource/ibm-plex-sans/latin-600.css";
import "@fontsource/ibm-plex-sans/latin-700.css";
import "@fontsource/jetbrains-mono/latin-400.css";
import "@fontsource/jetbrains-mono/latin-500.css";
import "@fontsource/jetbrains-mono/latin-600.css";

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { TransportProvider } from "@connectrpc/connect-query";
import { platform } from "./lib/platform";
import { router } from "./router";
import "./console.css";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: false, staleTime: 15_000 },
    mutations: { retry: false, gcTime: 0 },
  },
});

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <TransportProvider transport={platform.transport}>
        <RouterProvider router={router} />
      </TransportProvider>
    </QueryClientProvider>
  </StrictMode>,
);
