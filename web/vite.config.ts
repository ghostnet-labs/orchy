import { defineConfig } from "vite";
import solid from "vite-plugin-solid";
import themes from "../design/themes.json";

const colours = `:root { ${Object.entries(themes.graphite).map(([k, v]) => `--${k}: ${v};`).join(" ")} }\n`;

// In development, orchyd (go run ./cmd/orchyd --demo) serves the API; Vite
// proxies to it so the page and the WebSocket share an origin.
export default defineConfig({
  plugins: [solid(), { name: "theme", enforce: "pre", transform: (code, id) => (id.endsWith("/src/styles.css") ? colours + code : undefined) }],
  server: {
    port: 5173,
    host: "127.0.0.1",
    proxy: {
      "/ws": { target: "ws://127.0.0.1:7477", ws: true },
      "/api": "http://127.0.0.1:7477",
    },
  },
  build: { target: "es2022", emptyOutDir: true },
});
