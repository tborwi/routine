// Makes the phone screenshots in docs/img from a fresh server with the sample day.
// Usage: npm run screenshots
const { chromium } = require('playwright-core');
const path = require('path');
const { ROOT, sleep, chrome, startServer, phone } = require('./common');

const OUT = path.join(ROOT, 'docs', 'img');
const PORT = Number(process.env.PORT || 18096);
const QUIET = '#toast { display: none !important; }';

(async () => {
  const server = await startServer(PORT);
  const browser = await chromium.launch({ executablePath: chrome(), headless: true });
  try {
    const light = await browser.newContext({ ...phone('light'), bypassCSP: true });
    const page = await light.newPage();
    await page.goto(server.base);
    await page.click('text=Create an account');
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    await page.fill('input[name=username]', 'sam');
    await page.fill('input[name=password]', 'screenshots only');
    await page.click('button[type=submit]');
    await page.waitForSelector('#timeline');
    await page.click('text=Start with a sample day');
    await page.waitForFunction(() => document.querySelectorAll('.lane .block, .lane .moment').length === 7);
    await page.addStyleTag({ content: QUIET });
    const at = async (p, minutes) => { await p.evaluate((y) => window.scrollTo(0, y), minutes * 2); await sleep(300); };

    await at(page, 6 * 60);
    await page.screenshot({ path: path.join(OUT, 'phone-day.png') });

    await page.click('.lane .block:has-text("Focus time")');
    await page.waitForSelector('.sheet[role=dialog]');
    await sleep(500);
    await page.screenshot({ path: path.join(OUT, 'phone-editor.png') });
    await page.keyboard.press('Escape');
    await sleep(300);

    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await sleep(500);
    await page.screenshot({ path: path.join(OUT, 'phone-settings.png') });

    const cookies = await light.cookies();
    const dark = await browser.newContext({ ...phone('dark'), bypassCSP: true });
    await dark.addCookies(cookies);
    const night = await dark.newPage();
    await night.goto(server.base);
    await night.waitForSelector('#timeline .lane .block');
    await night.addStyleTag({ content: QUIET });
    await at(night, 8.5 * 60);
    await night.screenshot({ path: path.join(OUT, 'phone-dark.png') });
    console.log('wrote', OUT);
  } finally {
    await browser.close();
    server.stop();
  }
})().catch((e) => { console.error(e); process.exit(1); });
