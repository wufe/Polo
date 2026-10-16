import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from 'tailwindcss';
import autoprefixer from 'autoprefixer';
import { writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const here = path.dirname(fileURLToPath(import.meta.url));
const client = path.resolve(here, 'client');
const outDir = path.resolve(here, 'pkg/services/static');

// Emptying the output folder removes .gitkeep: //go:embed static/* needs a file on a fresh clone
const keepGitkeep = (): Plugin => ({
    name: 'polo-keep-gitkeep',
    apply: 'build',
    closeBundle() {
        writeFileSync(path.join(outDir, '.gitkeep'), '');
    },
});

// The session helper is a fragment Polo puts right after <body>: Vite puts its tags first,
// the helper element goes back in front (as in v1)
const helperFragment = (): Plugin => ({
    name: 'polo-helper-fragment',
    transformIndexHtml: {
        order: 'post',
        handler(html, { filename }) {
            if (!filename.endsWith('session-helper.html')) return html;
            const element = html.match(/<div[^>]*id="polo-session-helper"[^>]*><\/div>\s*/);
            return element ? element[0] + html.replace(element[0], '') : html;
        },
    },
});

/**
 * One project, two pages: the manager (manager.html) and the session helper
 * (session-helper.html, a fragment Polo injects into the pages of the sessions).
 *
 * In development Polo starts this server itself (GO_ENV=development) and proxies
 * /_polo_/public/* to it, the HMR socket included; in production the build is
 * embedded in the binary.
 */
export default defineConfig({
    root: client,
    base: '/_polo_/public/',
    publicDir: false,
    plugins: [react(), helperFragment(), keepGitkeep()],
    resolve: {
        alias: {
            '@polo/common': path.resolve(client, 'common'),
            '@polo/manager': path.resolve(client, 'manager'),
            '@': path.resolve(client, 'manager/src'),
        },
    },
    css: {
        postcss: {
            plugins: [tailwindcss(path.resolve(client, 'tailwind.config.cjs')), autoprefixer()],
        },
    },
    build: {
        outDir,
        emptyOutDir: true,
        chunkSizeWarningLimit: 1024,
        rollupOptions: {
            input: {
                manager: path.resolve(client, 'manager.html'),
                'session-helper': path.resolve(client, 'session-helper.html'),
            },
        },
    },
    server: {
        // Only Polo talks to it
        host: '127.0.0.1',
        port: Number(process.env.POLO_VITE_PORT) || 5173,
        strictPort: false,
        // Requests come through Polo, with its Host header
        allowedHosts: true,
    },
});
