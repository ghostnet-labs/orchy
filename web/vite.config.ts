import { defineConfig } from "vite";
import solid from "vite-plugin-solid";
import themes from "../design/themes.json";

const colours = `:root { ${Object.entries(themes.graphite).map(([k, v]) => `--${k}: ${v};`).join(" ")} }\n`;

// In development, orchyd (go run ./cmd/orchyd --demo) serves the API; Vite
// proxies to it so the page and the WebSocket share an origin. Another one's
// address goes in ORCHY_ADDR.
const orchyd = process.env.ORCHY_ADDR ?? "127.0.0.1:7482";

export default defineConfig({
  plugins: [solid(), { name: "theme", enforce: "pre", transform: (code, id) => (id.endsWith("/src/styles.css") ? colours + code : undefined) }],
  server: {
    port: 5173,
    host: "127.0.0.1",
    proxy: {
      "/ws": { target: `ws://${orchyd}`, ws: true },
      "/api": `http://${orchyd}`,
    },
  },
  build: { target: "es2022", emptyOutDir: true },
});
