// 운영 콘솔 빌드 산출물(build/console)을 복사해 GitHub Pages용 정적 데모를 만듭니다.
// 원본 콘솔 소스는 건드리지 않고, 복사본에만 하위 경로 접두어와 가짜 API(demo-mock.js), Go WASM 코어(nerv-core.wasm) 및 캐시 무효화 해시를 주입합니다.
// 사용법: node demo/build-demo.mjs <console-dir> <out-dir> [base-path, 예: /nerv] [version, 예: v0.2.0] [--require-wasm]
import {cpSync, readFileSync, writeFileSync, rmSync, existsSync, readdirSync, statSync} from "node:fs";
import {execFileSync} from "node:child_process";
import {createHash} from "node:crypto";
import {join, dirname, resolve} from "node:path";
import {fileURLToPath} from "node:url";

const rawArgs = process.argv.slice(2);
const requireWasm = rawArgs.includes("--require-wasm");
const posArgs = rawArgs.filter(a => a !== "--require-wasm");
const [src, out, rawBase = "", rawVersion = process.env.DEMO_VERSION || ""] = posArgs;
if (!src || !out) { console.error("usage: build-demo.mjs <console-dir> <out-dir> [base-path] [version] [--require-wasm]"); process.exit(2); }
const base = rawBase.replace(/\/+$/, "");
const demoVersion = String(rawVersion || "").trim().replace(/[^A-Za-z0-9._+-]/g, "");
if (base && !/^\/[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)*$/.test(base)) { console.error(`invalid base path ${rawBase}`); process.exit(2); }
if (!existsSync(join(src, "index.html"))) { console.error(`${src}/index.html not found — run ./gradlew assembleConsole first`); process.exit(1); }
const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, "../../../..");

rmSync(out, {recursive: true, force: true});
cpSync(src, out, {recursive: true, filter: p => !p.endsWith(".devmode.js")});
cpSync(join(here, "demo-mock.js"), join(out, "demo-mock.js"));
cpSync(join(here, "demo.css"), join(out, "demo.css"));

function buildCoreWasm() {
  const wasmPkg = join(repoRoot, "cmd", "nerv-demo-wasm");
  if (!existsSync(wasmPkg)) return {enabled: false, reason: "cmd/nerv-demo-wasm not found"};
  try {
    const goroot = execFileSync("go", ["env", "GOROOT"], {cwd: repoRoot, encoding: "utf8"}).trim();
    const candidates = [
      join(goroot, "lib", "wasm", "wasm_exec.js"),
      join(goroot, "misc", "wasm", "wasm_exec.js"),
    ];
    const wasmExecSrc = candidates.find(p => existsSync(p));
    if (!wasmExecSrc) throw new Error(`wasm_exec.js not found under GOROOT=${goroot}`);
    const wasmOut = resolve(out, "nerv-core.wasm");
    execFileSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./cmd/nerv-demo-wasm"], {
      cwd: repoRoot,
      env: {...process.env, GOOS: "js", GOARCH: "wasm"},
      stdio: "pipe",
    });
    cpSync(wasmExecSrc, join(out, "wasm_exec.js"));
    const bytes = statSync(wasmOut).size;
    return {enabled: true, bytes};
  } catch (err) {
    if (requireWasm) {
      throw new Error(`failed to build nerv-core.wasm (--require-wasm): ${err.message}`);
    }
    console.warn(`warn: skipping nerv-core.wasm build (falling back to JS): ${err.message}`);
    return {enabled: false, reason: err.message};
  }
}

const wasmInfo = buildCoreWasm();

const assetHasher = createHash("sha256");
const hashedAssets = ["console.js", "console.css", "demo-mock.js", "demo.css"];
if (wasmInfo.enabled) hashedAssets.push("wasm_exec.js", "nerv-core.wasm");
for (const rel of hashedAssets) {
  assetHasher.update(readFileSync(join(out, rel)));
}
const ver = assetHasher.digest("hex").slice(0, 10);

// 각 치환은 정확히 expected번 일어나야 합니다. 콘솔 코드가 바뀌면 여기서 실패해 조용히 깨진 데모가 배포되지 않습니다.
function patch(file, rules) {
  let text = readFileSync(file, "utf8");
  for (const [from, to, expected] of rules) {
    const count = text.split(from).length - 1;
    if (count !== expected) throw new Error(`${file}: expected ${expected}× ${JSON.stringify(from)}, found ${count}`);
    text = text.split(from).join(to);
  }
  writeFileSync(file, text);
}

patch(join(out, "console.js"), [
  ['script.src = BASE + "/" + id + "/" + id + ".nocache.js"', `script.src = BASE + "/" + id + "/" + id + ".nocache.js?v=${ver}"`, 1],
]);

const verAttr = demoVersion ? ` data-version="${demoVersion}"` : "";
const wasmExecTag = wasmInfo.enabled ? `<script src="${base}/wasm_exec.js?v=${ver}"></script>` : "";
const wasmAttr = wasmInfo.enabled ? ` data-wasm="${base}/nerv-core.wasm?v=${ver}"` : "";
const mockTag = `${wasmExecTag}<script src="${base}/demo-mock.js?v=${ver}" data-base="${base}"${verAttr}${wasmAttr}></script>`;
patch(join(out, "index.html"), [
  ['href="/favicon.svg"', `href="${base}/favicon.svg?v=${ver}"`, 1],
  ['href="/console.css">', `href="${base}/console.css?v=${ver}"><link rel="stylesheet" href="${base}/demo.css?v=${ver}">`, 1],
  ['src="/vendor/sayaya-ui.js"', `src="${base}/vendor/sayaya-ui.js"`, 1],
  ['src="/vendor/rxjs.umd.min.js"', `src="${base}/vendor/rxjs.umd.min.js"`, 1],
  ['src="/vendor/marked.umd.js"', `src="${base}/vendor/marked.umd.js"`, 1],
  ['<script defer src="/console.js">', `${mockTag}<script defer src="${base}/console.js?v=${ver}">`, 1],
  ['src="/shell/shell.nocache.js"', `src="${base}/shell/shell.nocache.js?v=${ver}"`, 1],
  ["<title>NERV - 운영 콘솔</title>", "<title>NERV - 운영 콘솔 데모</title>", 1],
]);

// GitHub Pages는 모르는 경로에 404.html을 돌려주므로, 깊은 링크(/nerv/cases/…)와 새로고침도 콘솔이 처리하게 합니다.
cpSync(join(out, "index.html"), join(out, "404.html"));
writeFileSync(join(out, ".nojekyll"), "");

let files = 0;
const walk = d => { for (const n of readdirSync(d)) { const p = join(d, n); statSync(p).isDirectory() ? walk(p) : files++; } };
walk(out);
const wasmLabel = wasmInfo.enabled ? `enabled (${Math.round(wasmInfo.bytes / 1024)}KB)` : `disabled`;
console.log(`demo built: ${out} (base="${base || "/"}", ver="${ver}", wasm=${wasmLabel}, ${files} files)`);
