import { createRequire } from "node:module";
import { defineConfig, searchForWorkspaceRoot, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import reactSwc from "@vitejs/plugin-react-swc";
import { execSync } from "node:child_process";
import { mkdir, readdir, rename, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const devPort = Number(process.env.REASONIX_DESKTOP_VITE_PORT || "5173");
// Test-only opt-in (see transcript-dom-harness): the harness preloads the whole
// markdown graph, and Babel transforming it can exceed vite's transport timeout.
const useSwcTransform = process.env.REASONIX_TEST_TRANSFORM === "swc";
const configDir = dirname(fileURLToPath(import.meta.url));

// Stamps the build commit into the bundle so a minified crash stack can be mapped
// back to the sourcemap of the exact build. Falls back to "dev" off a git checkout.
function buildCommit(): string {
  if (process.env.REASONIX_COMMIT) return process.env.REASONIX_COMMIT;
  try {
    return execSync("git rev-parse --short HEAD", { cwd: configDir }).toString().trim();
  } catch {
    return "dev";
  }
}

function buildChannel(): string {
  return process.env.REASONIX_CHANNEL || "stable";
}

// 493 sourcemap 归档准入（2026-10-05）：sourcemaps/<commit>/ 是崩溃反解历史库，
// 只对「主线内容的构建」入库存量——判据 = 当前 HEAD 是 main-v2-stable 的祖先
// （主仓主线构建、已合并内容的最终构建 ⇒ 归档；worktree 任务分支的未合并内容 ⇒ 跳过，
// map 留在 dist 随该树生命周期自然消亡，从源头止住任务树归档库无限增长，
// 实测 2026-10-05 wt 侧已积 1.9GB）。git 不可用 / 非 git 环境 ⇒ 保守跳过（宁少归档）。
// 显式覆盖：REASONIX_ARCHIVE_SOURCEMAPS=1 强制归档 / =0 强制跳过。
function shouldArchiveSourcemaps(): boolean {
  const forced = process.env.REASONIX_ARCHIVE_SOURCEMAPS;
  if (forced === "1") return true;
  if (forced === "0") return false;
  try {
    execSync("git rev-parse HEAD", { cwd: configDir, stdio: ["ignore", "ignore", "ignore"] });
    execSync("git merge-base --is-ancestor HEAD main-v2-stable", {
      cwd: configDir,
      stdio: ["ignore", "ignore", "ignore"],
    });
    return true;
  } catch {
    return false;
  }
}

// On macOS ≤ 12 (Safari 15 WebKit) a crossorigin module/stylesheet fetched over the
// wails:// scheme is CORS-blocked (no Access-Control-Allow-Origin from the handler),
// so the bundle never loads and the window paints blank; newer WebKit tolerates it.
function stripCrossorigin(): Plugin {
  return {
    name: "strip-crossorigin",
    enforce: "post",
    transformIndexHtml: (html) => html.replace(/\s+crossorigin(?==["']|[\s/>])/g, ""),
  };
}

function archiveHiddenSourcemaps(commit: string): Plugin {
  async function collectMapFiles(dir: string): Promise<string[]> {
    const entries = await readdir(dir, { withFileTypes: true }).catch(() => []);
    const files: string[] = [];
    for (const entry of entries) {
      const p = resolve(dir, entry.name);
      if (entry.isDirectory()) files.push(...(await collectMapFiles(p)));
      else if (entry.isFile() && entry.name.endsWith(".map")) files.push(p);
    }
    return files;
  }

  return {
    name: "archive-hidden-sourcemaps",
    apply: "build",
    closeBundle: async () => {
      // 493：非主线内容的构建跳过归档（见 shouldArchiveSourcemaps 注释）。
      if (!shouldArchiveSourcemaps()) return;
      const distDir = resolve(configDir, "dist");
      const maps = await collectMapFiles(distDir);
      if (!maps.length) return;

      const archiveDir = resolve(configDir, "sourcemaps", commit);
      await mkdir(archiveDir, { recursive: true });
      await Promise.all(
        maps.map(async (mapPath) => {
          const rel = mapPath.slice(distDir.length + 1).replace(/[\\/]+/g, "__");
          await rename(mapPath, resolve(archiveDir, rel));
        }),
      );
      await writeFile(
        resolve(archiveDir, "manifest.json"),
        JSON.stringify({ commit, channel: buildChannel(), archivedAt: new Date().toISOString() }, null, 2) + "\n",
      );
    },
  };
}

// Vite must empty dist before production builds so stale hashed assets disappear.
// Recreate the tracked placeholder afterwards so git status stays clean and
// Go's //go:embed all:frontend/dist still works on a fresh checkout.
function keepDistPlaceholder(): Plugin {
  return {
    name: "keep-dist-placeholder",
    apply: "build",
    closeBundle: async () => {
      const distDir = resolve(configDir, "dist");
      await mkdir(distDir, { recursive: true });
      await writeFile(resolve(distDir, ".gitkeep"), "\n");
    },
  };
}

const commit = buildCommit();
const channel = buildChannel();

// Task 512: Nintendo-owned chime assets stay out of public builds. The Mario
// asset is only imported when this flag is baked in at build time
// (REASONIX_CHIME_LOCAL_ASSETS=1 vite build / dev); every public packaging
// path leaves it unset, so the guarded dynamic import is dead code and the
// wav never reaches dist.
const chimeLocalAssets = process.env.REASONIX_CHIME_LOCAL_ASSETS === "1";

const nodeModulePath = String.raw`[\\/]node_modules[\\/](?:\.pnpm[\\/][^\\/]+[\\/]node_modules[\\/])?`;
const vendorReact = new RegExp(`${nodeModulePath}(?:react|react-dom|scheduler)(?:[\\/]|$)`);
const vendorMarkdown = new RegExp(
  `${nodeModulePath}(?:react-markdown|remark-gfm|remark-math|remark-parse|remark-rehype|rehype-katex|katex|unified|vfile|hast-util-to-jsx-runtime|html-url-attributes)(?:[\\/]|$)`,
);
const vendorHighlight = new RegExp(`${nodeModulePath}highlight\\.js(?:[\\/]|$)`);
// tl2461: mermaid v13 拆成 @mermaid-js/core + diagram-* 独立包，rolldown 按
// 模块名给它的内部 chunk 命名（swimlane/layered/render/registry/flow-parser/
// url-policy/… 通用英语词），check-bundle-budget 的 MERMAID_DOMAIN_RE 按
// 文件名排除 mermaid 域会大量漏排——把它们归进 vendor-mermaid 组后走既有
// `^vendor-` 排除，恢复 tl2115 口径「mermaid 全家桶不在 deferred 线惩罚」
// 的原语义，且对 mermaid 未来内部改名免疫。mermaid dist 自含（v12 时代的
// d3/dagre/cytoscape 外部依赖 v13 已不存在），所以只匹配 mermaid 与
// @mermaid-js 作用域。
const vendorMermaid = new RegExp(`${nodeModulePath}(?:mermaid|@mermaid-js[\\/][^\\/]+)(?:[\\/]|$)`);

// tl2115: KaTeX ships .woff2 + .woff + .ttf for every face; WebView2 (Chromium)
// and modern WebKit both resolve the .woff2 entry of the src list, so the older
// formats only add ~860 KiB of embedded dead weight. This plugin rewrites the
// bundled katex.min.css to keep only the woff2 source of each @font-face.
function stripRedundantKatexFonts(): Plugin {
  return {
    name: "strip-redundant-katex-fonts",
    apply: "build",
    enforce: "pre",
    transform(code, id) {
      if (!/[\\/]katex[\\/]dist[\\/]katex(?:\.min)?\.css(?:\?|$)/.test(id)) return null;
      const rewritten = code
        .replace(/,url\([^)]*\.woff\)\s*format\("woff"\)/g, "")
        .replace(/,url\([^)]*\.ttf\)\s*format\("truetype"\)/g, "");
      if (rewritten === code) return null;
      return { code: rewritten, map: null };
    },
  };
}

// base: "./" so built asset URLs are relative. Wails serves the embedded dist from
// the app root over the wails:// scheme, where absolute "/assets/..." URLs 404.
export default defineConfig({
  // errorRecovery tells lightningcss to skip unparseable rules instead of
  // failing the whole build. Vite 8 + lightningcss 1.32.0 can reject valid
  // @keyframes in concatenated CSS bundles (heartbeat.css + styles.css).
  css: {
    lightningcss: { errorRecovery: true },
  },
  // The DOM harness SSR-transforms the transcript + the preloaded markdown graph;
  // SWC renders that graph fast enough to stay inside vite's transport timeout
  // (module-runner: `transport.timeout ?? 6e4`). Production builds keep Babel
  // so the shipped bundle is byte-for-byte what it was.
  plugins: [
    useSwcTransform ? reactSwc() : react(),
    stripCrossorigin(),
    stripRedundantKatexFonts(),
    archiveHiddenSourcemaps(commit),
    keepDistPlaceholder(),
  ],
  base: "./",
  // tl2115: the inline markdown worker duplicated the whole remark+katex
  // pipeline (IIFE wrapper embeds a second copy of every vendor module).
  // Emitting workers as ES modules lets the worker chunk share module
  // instances with the main graph instead — it imports vendor-markdown
  // rather than embedding a second copy of it.
  worker: { format: "es" },
  define: {
    __BUILD_COMMIT__: JSON.stringify(commit),
    __BUILD_CHANNEL__: JSON.stringify(channel),
    __CHIME_LOCAL_ASSETS__: JSON.stringify(chimeLocalAssets),
  },
  resolve: {
    alias: {
      // decode-named-character-reference (micromark/remark dependency) ships a
      // browser condition (index.dom.js) that calls document.createElement at
      // module scope. That explodes inside markdown.worker.ts (WorkerGlobalScope
      // has no document), killing the off-main-thread parse on first use. The
      // default entry is DOM-free and works in both window and worker, so pin
      // it for every bundle. The package is a direct devDependency so this
      // resolve works under pnpm's non-hoisted layout.
      "decode-named-character-reference": createRequire(import.meta.url).resolve("decode-named-character-reference"),
      // hast-util-from-html-isomorphic (rehype-katex dependency) has the same
      // shape: its browser entry constructs a DOMParser at module scope, which
      // WorkerGlobalScope lacks. Pin the isomorphic default (parse5) entry.
      "hast-util-from-html-isomorphic": createRequire(import.meta.url).resolve("hast-util-from-html-isomorphic"),
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: "hidden",
    target: "es2022",
    // Use terser for smaller output (esbuild is faster to build but produces
    // larger bundles). Disabled for dev builds via the default.
    minify: "terser",
    terserOptions: {
      compress: {
        // Keep warn/error so crash breadcrumbs still capture them; drop the noise.
        drop_console: ["log", "debug", "info", "trace"],
        passes: 2,
      },
      // Preserve names so minified crash stacks stay readable.
      keep_classnames: true,
      keep_fnames: true,
    },
    rolldownOptions: {
      output: {
        // Manual chunk splitting: keep the heavy markdown/math/code pipeline
        // in a separate chunk so it can be cached independently from the
        // app shell. The vendor chunk splits react+react-dom (stable, rarely
        // changes) from the markdown stack (changes more often).
        codeSplitting: {
          groups: [
            { name: "vendor-react", test: vendorReact },
            { name: "vendor-markdown", test: vendorMarkdown },
            { name: "vendor-highlight", test: vendorHighlight },
            // tl2461: rolldown 会把 entry 与 group chunk 共享的微型模块
            // (\0vite/preload-helper.js) 并进相邻 group chunk——实测它被并进
            // vendor-mermaid 后 i18n（initial）静态依赖 vendor-mermaid，
            // 整个 mermaid 全家桶经 modulepreload 变启动可达。显式建组钉住它，
            // 保持独立 chunk 形态与升版前一致。
            { name: "vite-preload-helper", test: (id: string) => id.includes("vite/preload-helper") },
            { name: "vendor-mermaid", test: vendorMermaid },
          ],
        },
      },
    },
    // Raise the warning limit — the markdown vendor chunk is legitimately large
    // (katex alone is ~300KB). The manual split ensures it's cached separately.
    chunkSizeWarningLimit: 600,
  },
  server: {
    // Bind IPv4 — unset host listens on ::1, and the Wails dev proxy's [::1]
    // dial fails on Windows hosts where IPv6 loopback is filtered.
    host: "127.0.0.1",
    port: devPort,
    strictPort: true,
    fs: {
      // Browser-dev theme mocks use the same embedded source assets as Wails.
      // Keep the allow-list narrow while retaining Vite's workspace root.
      allow: [searchForWorkspaceRoot(configDir), resolve(configDir, "../themes/official")],
    },
  },
});
