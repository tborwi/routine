// Real Web Push round trip (needs the internet): the browser subscribes through
// its push service (Google's, for Chrome), the server sends a test buzz there,
// and the service worker shows it. Not part of "npm test", because it depends
// on an outside service. Usage: npm run push
const { chromium } = require('playwright-core');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { sleep, chrome, startServer } = require('./common');

const PORT = Number(process.env.PORT || 18095);

(async () => {
  const server = await startServer(PORT);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'routine-chrome-'));
  const ctx = await chromium.launchPersistentContext(profile, {
    executablePath: chrome(), headless: true, viewport: { width: 412, height: 860 }, permissions: ['notifications'],
  });
  let passed = false;
  try {
    const page = await ctx.newPage();
    page.on('pageerror', (e) => console.log('pageerror:', e.message));
    await page.goto(server.base);
    await page.click('text=Create an account');
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    await page.fill('input[name=username]', 'pushy');
    await page.fill('input[name=password]', 'push test password');
    await page.click('button[type=submit]');
    await page.waitForSelector('#timeline');
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await page.click('.card button:text-is("Turn on")');
    // The first subscription in a new browser profile can take ~30 s.
    await page.waitForSelector('.badge.on', { timeout: 70000 });
    console.log('subscribed: "This phone" is on');

    // Headless Chrome does not keep notifications, so watch the service worker call showNotification.
    const sw = ctx.serviceWorkers()[0] || (await ctx.waitForEvent('serviceworker'));
    await sw.evaluate(() => {
      self.__shown = [];
      const orig = self.registration.showNotification.bind(self.registration);
      self.registration.showNotification = (title, opts) => {
        self.__shown.push({ title, vibrate: opts && opts.vibrate, at: Date.now() });
        return orig(title, opts);
      };
    });
    const t0 = Date.now();
    await page.click('text=Send a test buzz');
    let shown = [];
    for (let i = 0; i < 120 && !shown.length; i++) {
      await sleep(500);
      shown = await sw.evaluate(() => self.__shown);
    }
    if (shown.length) {
      passed = true;
      console.log(`PASS  push arrived after ${((shown[0].at - t0) / 1000).toFixed(1)} s: "${shown[0].title}", vibrate ${JSON.stringify(shown[0].vibrate)}`);
    } else {
      console.log('FAIL  no push within 60 s; results:', await page.locator('.results').textContent().catch(() => '?'));
    }
  } catch (e) {
    console.log('FAIL ', e.message);
  } finally {
    await ctx.close();
    fs.rmSync(profile, { recursive: true, force: true });
    server.stop();
    process.exit(passed ? 0 : 1);
  }
})();
