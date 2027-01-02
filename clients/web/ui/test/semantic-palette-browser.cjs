'use strict';

// CASE-NERV-1578: Browser regression test verifying unified global semantic color palette
// across desktop (1440px) & mobile (390px) x ko & en x light & dark on 7 core screens:
// /dashboard, /work, /inbox, /companions, /releases, /cost, /settings

const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const demoDir = path.resolve(__dirname, '../build/demo');
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.wasm': 'application/wasm'
};

function startServer() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, res) => {
      const clean = new URL(req.url, 'http://127.0.0.1').pathname.replace(/^\/nerv-demo/, '') || '/';
      let target = path.join(demoDir, clean === '/' ? 'index.html' : clean);
      if (!fs.existsSync(target) || fs.statSync(target).isDirectory()) {
        target = path.join(demoDir, 'index.html');
      }
      const ext = path.extname(target);
      res.writeHead(200, { 'Content-Type': MIME[ext] || 'application/octet-stream' });
      fs.createReadStream(target).pipe(res);
    });
    srv.listen(0, '127.0.0.1', () => resolve({ srv, port: srv.address().port }));
  });
}

function parseRgb(str) {
  const m = String(str || '').match(/rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)/i);
  if (!m) return null;
  return [Number(m[1]), Number(m[2]), Number(m[3])];
}

function contrastRatio(rgbA, rgbB) {
  const lum = (rgb) => {
    const [r, g, b] = rgb.map((v) => {
      const c = v / 255;
      return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const la = lum(rgbA);
  const lb = lum(rgbB);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

const SCREENS = ['/dashboard', '/work', '/inbox', '/companions', '/releases', '/cost', '/settings'];
const MATRIX = [
  { name: '1440px/ko/light', width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'light' },
  { name: '1440px/ko/dark',  width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'dark'  },
  { name: '1440px/en/light', width: 1440, height: 900, mobile: false, lang: 'en', theme: 'light' },
  { name: '1440px/en/dark',  width: 1440, height: 900, mobile: false, lang: 'en', theme: 'dark'  },
  { name: '390px/ko/light',  width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'light' },
  { name: '390px/ko/dark',   width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'dark'  },
  { name: '390px/en/light',  width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'light' },
  { name: '390px/en/dark',   width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'dark'  }
];

(async () => {
  if (!fs.existsSync(path.join(demoDir, 'index.html'))) {
    throw new Error(`Demo bundle missing at ${demoDir}. Build demo first.`);
  }
  const { srv, port } = await startServer();
  const baseUrl = `http://127.0.0.1:${port}/nerv-demo`;
  const browser = await chromium.launch({ headless: true });

  try {
    for (const cfg of MATRIX) {
      const ctx = await browser.newContext({
        viewport: { width: cfg.width, height: cfg.height },
        isMobile: cfg.mobile,
        colorScheme: cfg.theme,
        locale: cfg.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      await ctx.addInitScript(({ lang, theme }) => {
        try {
          localStorage.setItem('nerv.lang', lang);
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.colorTheme', theme);
        } catch (_) {}
        if (document.documentElement) {
          document.documentElement.setAttribute('color-theme', theme);
        }
      }, cfg);

      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', (e) => pageErrors.push(String(e)));

      const overflows = [];
      const alignFailures = [];
      let totalAlignedBlocks = 0;
      let minContrast = Infinity;

      await page.goto(`${baseUrl}/dashboard?ws=nerv`, { waitUntil: 'domcontentloaded', timeout: 25000 });
      const demoBtn = page.getByText(/관리자로 체험|Try as admin|Explore as admin/i).first();
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      } else if (await page.locator('#token input').isVisible({ timeout: 1000 }).catch(() => false)) {
        await page.locator('#token input').fill('test-1578');
        await page.locator('#token input').press('Enter');
      }
      await page.waitForSelector('#workspace:not([hidden])', { timeout: 15000 });
      await page.waitForSelector('#nerv-view', { state: 'visible', timeout: 15000 });

      for (const route of SCREENS) {
        await page.evaluate(({ r, theme }) => {
          document.documentElement.setAttribute('color-theme', theme);
          window.NervConsole?.go?.(r);
        }, { r: route, theme: cfg.theme });
        await page.waitForTimeout(450);

        const check = await page.evaluate(() => {
          const docEl = document.documentElement;
          const vw = window.innerWidth;
          const overflow = Math.max(0, Math.round(docEl.scrollWidth - vw));
          const probe = document.createElement('div');
          probe.style.position = 'fixed';
          probe.style.visibility = 'hidden';
          document.body.appendChild(probe);

          const resolveColor = (cssVar) => {
            probe.style.color = `var(${cssVar})`;
            return getComputedStyle(probe).color;
          };

          const tones = ['info', 'success', 'warn', 'error', 'neutral'];
          const palette = {};
          for (const t of tones) {
            palette[t] = {
              bg: resolveColor(`--nerv-status-${t}-bg`),
              fg: resolveColor(`--nerv-status-${t}-fg`),
              label: resolveColor(`--nerv-status-${t}-label`),
              border: resolveColor(`--nerv-status-${t}-border`),
              accent: resolveColor(`--nerv-status-${t}-accent`)
            };
          }

          let dashMatch = true;
          const dashEl = document.querySelector('.dash');
          if (dashEl) {
            const dcs = getComputedStyle(dashEl);
            for (const t of ['info', 'success', 'warn', 'error']) {
              probe.style.color = dcs.getPropertyValue(`--dash-${t}-accent`).trim();
              const dashAccent = getComputedStyle(probe).color;
              if (dashAccent !== palette[t].accent) dashMatch = false;
            }
          }

          // Layout alignment checks: toolbar, rail/view bounds, and major content blocks
          const alignErrors = [];
          const isVisibleRect = (el) => {
            if (!el) return null;
            const cs = getComputedStyle(el);
            if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) return null;
            const r = el.getBoundingClientRect();
            if (r.width < 1 || r.height < 1) return null;
            return r;
          };

          const tb = document.querySelector('header.toolbar');
          const tbRect = isVisibleRect(tb);
          if (!tbRect) {
            alignErrors.push('toolbar missing/hidden');
          } else {
            if (tbRect.left < -2 || tbRect.right > vw + 2) {
              alignErrors.push(`toolbar bounds [${Math.round(tbRect.left)},${Math.round(tbRect.right)}] exceed vw=${vw}`);
            }
            const tbItems = [...tb.querySelectorAll(':scope > *, .toolbar-controls > *')];
            for (const item of tbItems) {
              const r = isVisibleRect(item);
              if (!r) continue;
              if (r.top < tbRect.top - 4 || r.bottom > tbRect.bottom + 4) {
                alignErrors.push(`toolbar item ${item.id || item.className} vertical misalignment`);
              }
              if (r.right > vw + 2) {
                alignErrors.push(`toolbar item ${item.id || item.className} clips right edge (${Math.round(r.right)}>${vw})`);
              }
            }
          }

          const viewEl = document.getElementById('nerv-view');
          const viewRect = isVisibleRect(viewEl);
          if (!viewRect || viewRect.width < 260) {
            alignErrors.push(`#nerv-view invalid rect (${viewRect ? Math.round(viewRect.width) : 0}px)`);
          } else {
            if (tbRect && viewRect.top < tbRect.bottom - 2) {
              alignErrors.push(`#nerv-view overlaps toolbar (top=${Math.round(viewRect.top)} < tb.bottom=${Math.round(tbRect.bottom)})`);
            }
            if (viewRect.right > vw + 2) {
              alignErrors.push(`#nerv-view exceeds vw (${Math.round(viewRect.right)}>${vw})`);
            }
            if (vw >= 1080) {
              const railRect = isVisibleRect(document.getElementById('rail'));
              if (railRect && railRect.width > 10 && viewRect.left < railRect.right - 2) {
                alignErrors.push(`#nerv-view overlaps #rail (${Math.round(viewRect.left)}<${Math.round(railRect.right)})`);
              }
            }
          }

          const rawBlocks = viewEl
            ? [...viewEl.querySelectorAll('.dash-box, .flow-panel, md-outlined-card, :scope > section, :scope > article')]
            : [];
          // Filter to outermost visible blocks (skip nested blocks inside another matched block)
          const blockSet = new Set(rawBlocks);
          const blocks = [];
          for (const el of rawBlocks) {
            let p = el.parentElement;
            let nested = false;
            while (p && p !== viewEl) {
              if (blockSet.has(p)) { nested = true; break; }
              p = p.parentElement;
            }
            if (nested) continue;
            const r = isVisibleRect(el);
            if (r) blocks.push({ el, r });
          }

          if (blocks.length === 0 && viewRect && viewRect.height < 40) {
            alignErrors.push('no visible content blocks');
          }

          const byParent = new Map();
          for (const b of blocks) {
            if (viewRect && (b.r.left < viewRect.left - 6 || b.r.right > viewRect.right + 6 || b.r.right > vw + 2)) {
              alignErrors.push(`block ${b.el.className || b.el.tagName} out of view bounds [${Math.round(b.r.left)},${Math.round(b.r.right)}]`);
            }
            const key = b.el.parentElement;
            if (!byParent.has(key)) byParent.set(key, []);
            byParent.get(key).push(b);
          }

          // Sibling overlap check within each container
          for (const sibs of byParent.values()) {
            for (let i = 0; i < sibs.length; i++) {
              for (let j = i + 1; j < sibs.length; j++) {
                const a = sibs[i].r;
                const b = sibs[j].r;
                const ovW = Math.min(a.right, b.right) - Math.max(a.left, b.left);
                const ovH = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
                if (ovW > 4 && ovH > 4) {
                  alignErrors.push(`sibling overlap (${Math.round(ovW)}x${Math.round(ovH)}px)`);
                }
              }
            }
          }

          // Mobile single-column left-edge alignment check
          if (vw <= 480 && blocks.length >= 2) {
            const lefts = blocks.map(b => Math.round(b.r.left));
            const spread = Math.max(...lefts) - Math.min(...lefts);
            if (spread > 24) {
              alignErrors.push(`mobile left-edge alignment spread ${spread}px > 24px`);
            }
          }

          probe.remove();
          return { overflow, palette, dashMatch, alignErrors, blockCount: blocks.length };
        });

        if (check.overflow > 1) {
          overflows.push(`${route}=${check.overflow}px`);
        }
        if (check.alignErrors.length > 0) {
          alignFailures.push(`${route}: ${check.alignErrors.join('; ')}`);
        }
        totalAlignedBlocks += check.blockCount;
        if (!check.dashMatch) {
          throw new Error(`[${cfg.name}] ${route}: --dash-* accents diverged from --nerv-status-*`);
        }

        const accents = new Set(['info', 'success', 'warn', 'error', 'neutral'].map(t => check.palette[t].accent));
        if (accents.size !== 5) {
          throw new Error(`[${cfg.name}] ${route}: expected 5 distinct semantic accents, got ${accents.size} (${JSON.stringify(check.palette)})`);
        }

        for (const t of ['info', 'success', 'warn', 'error']) {
          const fg = parseRgb(check.palette[t].fg);
          const bg = parseRgb(check.palette[t].bg);
          if (!fg || !bg) throw new Error(`[${cfg.name}] ${route}: unresolvable color for ${t}`);
          const cr = contrastRatio(fg, bg);
          if (cr < minContrast) minContrast = cr;
          if (cr < 4.5) {
            throw new Error(`[${cfg.name}] ${route}: ${t} contrast ${cr.toFixed(2)}:1 < 4.5:1`);
          }
        }
      }

      if (overflows.length > 0) {
        throw new Error(`[${cfg.name}] horizontal overflow detected: ${overflows.join(', ')}`);
      }
      if (alignFailures.length > 0) {
        throw new Error(`[${cfg.name}] layout alignment failure: ${alignFailures.join(' | ')}`);
      }
      if (pageErrors.length > 0) {
        throw new Error(`[${cfg.name}] pageerror detected: ${pageErrors.join(' | ')}`);
      }

      console.log(`PASS 1578-matrix (${cfg.name}): screens=${SCREENS.length}/7 aligned=${SCREENS.length}/7(toolbar=ok,rail=ok,blocks=${totalAlignedBlocks},overlaps=0) overflow=0 5-tones=distinct minContrast=${minContrast.toFixed(2)}:1 pageerrors=0`);
      await ctx.close();
    }
  } finally {
    await browser.close();
    srv.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
