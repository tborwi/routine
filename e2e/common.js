// Shared helpers for the browser checks: find the server binary and a Chrome,
// and run a throwaway Routine server with an empty data folder.
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const ROOT = path.resolve(__dirname, '..');

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// The server to test: ROUTINE_BIN, or ./routine in the repo root
// (go build -o routine ./cmd/routine).
function binary() {
  const bin = process.env.ROUTINE_BIN || path.join(ROOT, 'routine');
  if (!fs.existsSync(bin)) {
    throw new Error(`no server binary at ${bin}: run "go build -o routine ./cmd/routine" in the repo root, or set ROUTINE_BIN`);
  }
  return bin;
}

// A Chrome or Chromium to drive: CHROME, or the usual install places.
function chrome() {
  const tries = [process.env.CHROME, '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'];
  const found = tries.find((p) => p && fs.existsSync(p));
  if (!found) throw new Error('no Chrome or Chromium found: set CHROME to its path');
  return found;
}

// Starts a server on 127.0.0.1:port with an empty data folder.
async function startServer(port, env = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'routine-e2e-'));
  const base = `http://localhost:${port}`;
  const p = spawn(binary(), ['serve'], {
    env: { ...process.env, ROUTINE_ADDR: `127.0.0.1:${port}`, ROUTINE_BASE_URL: base, ROUTINE_DATA_DIR: dir, ...env },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let log = '';
  p.stdout.on('data', (d) => { log += d; });
  p.stderr.on('data', (d) => { log += d; });
  const stop = () => { p.kill(); fs.rmSync(dir, { recursive: true, force: true }); };
  for (let i = 0; i < 100; i++) {
    try {
      if ((await fetch(`${base}/healthz`)).ok) return { base, log: () => log, stop };
    } catch { /* not up yet */ }
    await sleep(100);
  }
  stop();
  throw new Error('server did not start:\n' + log);
}

// A phone-sized browser context (Pixel-like, touch, US English, Chicago time).
function phone(colorScheme = 'light') {
  return {
    viewport: { width: 412, height: 860 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true,
    userAgent: 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36',
    locale: 'en-US', timezoneId: 'America/Chicago', colorScheme,
  };
}

module.exports = { ROOT, sleep, binary, chrome, startServer, phone };
