// End-to-end check of the Routine web app in headless Chrome, phone-sized:
// sign-up, the day view (drag, resize, tray, editor, undo), settings, the
// watch pairing flow, webhooks, dark mode, sign-in and account deletion.
// Usage: npm test   (needs ../routine built and a Chrome; see common.js)
const { chromium } = require('playwright-core');
const http = require('http');
const fs = require('fs');
const path = require('path');
const { sleep, chrome, startServer, phone } = require('./common');

const SHOTS = process.env.SHOTS || path.join(__dirname, 'shots');
const PORT = Number(process.env.PORT || 18094);
fs.mkdirSync(SHOTS, { recursive: true });

let failures = 0;
const ok = (cond, msg) => { console.log(`${cond ? 'PASS' : 'FAIL'}  ${msg}`); if (!cond) failures++; };

// A tiny webhook receiver, to see test buzzes arrive.
function hookServer() {
  const got = [];
  const srv = http.createServer((req, res) => {
    let body = '';
    req.on('data', (d) => { body += d; });
    req.on('end', () => { got.push({ headers: req.headers, body: JSON.parse(body || '{}') }); res.end('ok'); });
  });
  return new Promise((r) => srv.listen(0, '127.0.0.1', () => r({ srv, got, url: `http://127.0.0.1:${srv.address().port}/hook` })));
}

(async () => {
  const server = await startServer(PORT);
  const BASE = server.base;
  const hook = await hookServer();
  const browser = await chromium.launch({ executablePath: chrome(), headless: true });
  const context = await browser.newContext(phone());
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push('pageerror: ' + (e.stack || e.message)));
  // A 401 is expected before sign-in and for a wrong password, a 409 for a taken username; anything else is a bug.
  page.on('console', (m) => { if (m.type() === 'error' && !/status of (401|409)/.test(m.text())) errors.push('console: ' + m.text()); });
  page.on('dialog', async (d) => { console.log('      dialog:', d.type(), JSON.stringify(d.message().slice(0, 60))); await d.accept(d.type() === 'prompt' ? 'delete' : undefined); });
  const cdp = await context.newCDPSession(page);
  const shot = (name) => page.screenshot({ path: path.join(SHOTS, `${name}.png`) });
  const blocks = async () => (await page.evaluate(() => fetch('/api/blocks').then((r) => r.json()))).blocks;

  async function touchDrag(x, y, x2, y2, { hold = 400, steps = 12 } = {}) {
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
    await sleep(hold);
    for (let i = 1; i <= steps; i++) {
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: x + ((x2 - x) * i) / steps, y: y + ((y2 - y) * i) / steps }] });
      await sleep(20);
    }
    await sleep(80);
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    await sleep(300);
  }
  async function tap(x, y) {
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
    await sleep(60);
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    await sleep(300);
  }
  const center = async (loc) => { const b = await loc.boundingBox(); return { x: b.x + b.width / 2, y: b.y + b.height / 2, b }; };

  try {
    // ---- sign up: the front page signs in and links to its own Create account page
    const heading = () => page.locator('main.signin h1').textContent();
    const hash = () => new URL(page.url()).hash;
    await page.goto(BASE);
    await page.waitForSelector('main.signin form');
    await shot('01-signin');
    ok(await page.locator('main.signin > p:not(.error)').count() === 0, 'front page: no tagline');
    const logo = await page.evaluate(() => {
      const el = document.querySelector('main.signin .wordmark');
      const st = el && getComputedStyle(el);
      return el && { text: el.textContent, color: st.color, trim: st.webkitTextStrokeColor, images: document.querySelectorAll('main.signin img').length };
    });
    ok(logo && logo.text === 'Routine' && logo.color === 'rgb(19, 41, 75)' && logo.trim === 'rgb(255, 197, 47)' && logo.images === 0,
      `logo: the word Routine, navy with yellow trim (${JSON.stringify(logo)})`);
    ok(await page.locator('main.signin button[type=submit]').textContent() === 'Sign in', 'front page signs in');
    await page.click('text=Create an account');
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    ok(hash() === '#create-account' && await page.title() === 'Create account · Routine', 'Create account is its own page');
    await page.goBack();
    await page.waitForSelector('main.signin h1:text-is("Routine")');
    ok(hash() === '' && await page.title() === 'Routine', 'Back returns to sign in');
    await page.goForward();
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    await page.click('text=I already have an account');
    await page.waitForSelector('main.signin h1:text-is("Routine")');
    ok(hash() === '', '"I already have an account" returns to sign in');
    await page.goto('about:blank');
    await page.goto(BASE + '/#create-account');
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    ok(true, 'a link to /#create-account opens Create account');
    await page.fill('input[name=username]', 'alex');
    await page.fill('input[name=password]', 'correct horse battery');
    await shot('01b-create-account');
    await page.click('button[type=submit]');
    await page.waitForSelector('#timeline');
    ok(hash() === '' && await page.title() === 'Routine', 'signed up and see the day view');
    ok(await page.locator('.top .wordmark').textContent() === 'Routine', 'the day view header shows the logo');
    const me = await page.evaluate(() => fetch('/api/me').then((r) => r.json()));
    ok(me.timezone === 'America/Chicago', `time zone follows the phone (${me.timezone})`);
    ok(me.clock === '12', `clock follows the phone (${me.clock})`);
    await shot('02-empty-day');

    // ---- sample day
    await page.click('text=Start with a sample day');
    await page.waitForFunction(() => document.querySelectorAll('.lane .block, .lane .moment').length === 7);
    ok(true, 'sample day added 7 items');
    await page.evaluate(() => window.scrollTo(0, 6 * 60 * 2));
    await sleep(200);
    await shot('03-sample-day');

    // ---- tap the Big chip: adds in view and opens the editor with the name focused
    const before = (await blocks()).length;
    const chip = await center(page.locator('.tray .chip.big'));
    await tap(chip.x, chip.y);
    await page.waitForSelector('.sheet');
    ok((await blocks()).length === before + 1, 'tapping Big adds a block');
    ok(await page.evaluate(() => document.activeElement && document.activeElement.classList.contains('title')), 'name field is focused');
    await page.keyboard.type('Dentist');
    await sleep(900);
    await shot('04-editor');
    let all = await blocks();
    let dentist = all.find((b) => b.title === 'Dentist');
    ok(!!dentist, 'typed name autosaves');
    ok(dentist && dentist.kind === 'big' && dentist.duration_min === 60, 'new Big is a 60 min appointment');
    // change to Small via the seg control, set time, length, days
    await page.click('.sheet .seg button[data-k=small]');
    await sleep(300);
    dentist = (await blocks()).find((b) => b.id === dentist.id);
    ok(dentist.kind === 'small' && dentist.duration_min === 15, `switch to Small makes it a 15 min task (${dentist.kind} ${dentist.duration_min})`);
    await page.click('.sheet .seg button[data-k=big]');
    await sleep(300);
    await page.fill('.sheet input[type=time]', '10:30');
    await page.dispatchEvent('.sheet input[type=time]', 'change');
    await sleep(300);
    await page.selectOption('.sheet select.pick', '90');
    await sleep(300);
    await page.click('.sheet .presets >> text=Weekdays');
    await sleep(300);
    dentist = (await blocks()).find((b) => b.id === dentist.id);
    ok(dentist.start_min === 630 && dentist.duration_min === 90 && dentist.days === 62, `editor sets time/length/days (${dentist.start_min} ${dentist.duration_min} ${dentist.days})`);
    await page.click('.sheet .dayset button[data-d="1"]'); // Monday off
    await sleep(300);
    dentist = (await blocks()).find((b) => b.id === dentist.id);
    ok(dentist.days === 60, `a day button toggles one day (${dentist.days})`);
    await page.click('.sheet .presets >> text=Every day');
    await sleep(300);
    const selVal = await page.$eval('.sheet select.pick', (s) => s.value);
    ok(selVal === '90', `length picker shows the saved value (${selVal})`);
    // toggle notify off
    await page.click('.sheet .switch');
    await sleep(300);
    dentist = (await blocks()).find((b) => b.id === dentist.id);
    ok(dentist.notify === false, 'Buzz my watch switch turns notify off');
    await page.click('.sheet .switch');
    await sleep(300);
    await page.click('.sheet >> text=Done');
    await sleep(200);
    ok(!(await page.$('.sheet')), 'Done closes the editor');

    // ---- touch: long-press and drag a block down by 60 min
    const today = await page.evaluate(() => new Date().getDay());
    const sel = `.lane .block[data-id="${dentist.id}"]`;
    if (dentist.days & (1 << today)) {
      await page.evaluate((s) => document.querySelector(s).scrollIntoView({ block: 'center' }), sel);
      await sleep(200);
      const c = await center(page.locator(sel));
      await touchDrag(c.x, c.b.y + 20, c.x, c.b.y + 20 + 120); // 120 px = 60 min
      dentist = (await blocks()).find((b) => b.id === dentist.id);
      ok(dentist.start_min === 690, `long-press drag moves it 1 h later (start ${dentist.start_min}, want 690)`);
      ok(!(await page.$('.sheet')), 'a drag does not open the editor');

      // quick swipe on a block scrolls the page instead
      const y0 = await page.evaluate(() => window.scrollY);
      const c2 = await center(page.locator(sel));
      await touchDrag(c2.x, c2.y, c2.x, c2.y - 200, { hold: 0, steps: 8 });
      const y1 = await page.evaluate(() => window.scrollY);
      dentist = (await blocks()).find((b) => b.id === dentist.id);
      ok(dentist.start_min === 690, `a quick swipe does not move the block (start ${dentist.start_min})`);
      console.log(`      swipe scrolled the page by ${y1 - y0}px (synthetic touch may not scroll)`);

      // resize via grip: drag the bottom edge down 30 min
      await page.evaluate((s) => document.querySelector(s).scrollIntoView({ block: 'center' }), sel);
      await sleep(200);
      const g = await center(page.locator(`${sel} .grip`));
      await touchDrag(g.x, g.y, g.x, g.y + 60, { hold: 30 });
      dentist = (await blocks()).find((b) => b.id === dentist.id);
      ok(dentist.duration_min === 120, `grip resize makes it 2 h (got ${dentist.duration_min})`);

      // tap opens the editor
      const c3 = await center(page.locator(sel));
      await tap(c3.x, c3.b.y + 15);
      ok(!!(await page.$('.sheet')), 'tapping a block opens the editor');
      await shot('05-editor-after-drag');
      await page.click('.backdrop', { position: { x: 200, y: 50 } });
      await sleep(200);
      ok(!(await page.$('.sheet')), 'tapping the backdrop closes the editor');

      // mouse drag (desktop)
      await page.evaluate((s) => document.querySelector(s).scrollIntoView({ block: 'center' }), sel);
      await sleep(200);
      const c4 = await center(page.locator(sel));
      await page.mouse.move(c4.x, c4.b.y + 20);
      await page.mouse.down();
      for (let i = 1; i <= 10; i++) { await page.mouse.move(c4.x, c4.b.y + 20 - 6 * i); await sleep(16); }
      await page.mouse.up();
      await sleep(400);
      dentist = (await blocks()).find((b) => b.id === dentist.id);
      ok(dentist.start_min === 660, `mouse drag moves it 30 min earlier (start ${dentist.start_min}, want 660)`);

      // keyboard
      await page.focus(sel);
      await page.keyboard.press('ArrowDown');
      await sleep(300);
      dentist = (await blocks()).find((b) => b.id === dentist.id);
      ok(dentist.start_min === 665, `arrow key nudges 5 min (start ${dentist.start_min})`);
      ok(await page.evaluate((s) => document.activeElement === document.querySelector(s), sel), 'focus stays on the block after a nudge');
    } else {
      console.log('      (weekend: skipping drag checks on the weekday block)');
    }

    // ---- moment drag
    const water = (await blocks()).find((b) => b.title === 'Drink water');
    const msel = `.lane .moment[data-id="${water.id}"]`;
    await page.evaluate((s) => document.querySelector(s).scrollIntoView({ block: 'center' }), msel);
    await sleep(200);
    const mc = await center(page.locator(`${msel} .pill`));
    await touchDrag(mc.x, mc.y, mc.x, mc.y + 30);
    const water2 = (await blocks()).find((b) => b.id === water.id);
    ok(water2.start_min === 915, `moment drags 15 min later (start ${water2.start_min}, want 915)`);

    // ---- drag from the tray onto the day
    await page.evaluate(() => window.scrollTo(0, 7 * 60 * 2));
    await sleep(200);
    const n0 = (await blocks()).length;
    const mchip = await center(page.locator('.tray .chip.moment'));
    const tl = await page.locator('#timeline').boundingBox();
    const targetY = tl.y + (8 * 60) * 2 + 26; // 08:00 (+ lift)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x: mchip.x, y: mchip.y }] });
    for (let i = 1; i <= 15; i++) {
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: mchip.x, y: mchip.y + ((targetY - mchip.y) * i) / 15 }] });
      await sleep(20);
    }
    await shot('06-tray-drag');
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    await sleep(500);
    const after = await blocks();
    const added = after.find((b) => !all.some((x) => x.id === b.id) && b.kind === 'moment');
    ok(after.length === n0 + 1 && added, 'dragging Moment from the tray adds one');
    ok(added && Math.abs(added.start_min - 480) <= 5, `it lands where it was dropped (${added && added.start_min}, want ~480)`);
    ok(!!(await page.$('.sheet')), 'the editor opens for the new moment');
    ok(!(await page.$('.ghost')), 'the drag ghost is gone');
    await page.keyboard.type('Vitamins');
    await page.keyboard.press('Enter');
    await sleep(300);
    await page.keyboard.press('Escape');
    await sleep(200);
    ok(!(await page.$('.sheet')), 'Escape closes the editor');
    ok((await blocks()).some((b) => b.title === 'Vitamins'), 'Enter saves the name');

    // ---- delete with undo
    const vit = (await blocks()).find((b) => b.title === 'Vitamins');
    await page.evaluate((id) => document.querySelector(`[data-id="${id}"]`).scrollIntoView({ block: 'center' }), vit.id);
    const vc = await center(page.locator(`[data-id="${vit.id}"] .pill`));
    await tap(vc.x, vc.y);
    await page.click('.sheet >> text=Delete');
    await sleep(400);
    ok(!(await blocks()).some((b) => b.title === 'Vitamins'), 'Delete removes it');
    await shot('07-undo-toast');
    await page.click('#toast button');
    await sleep(400);
    ok((await blocks()).some((b) => b.title === 'Vitamins'), 'Undo brings it back');

    // ---- other day
    await page.click('.days button:nth-child(1)');
    await sleep(200);
    await page.click('.days button:nth-child(2)');
    await sleep(200);
    ok(await page.$eval('.days button:nth-child(2)', (b) => b.classList.contains('sel')), 'day chips switch the day');

    // ---- settings
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await sleep(300);
    ok(page.url().endsWith('#settings'), 'settings has its own address');
    await shot('08-settings');
    await page.screenshot({ path: path.join(SHOTS, '08b-settings-full.png'), fullPage: false });
    // intensity slider: keyboard
    const inten = page.locator('input[aria-label="Vibration intensity"]');
    await inten.focus();
    for (let i = 0; i < 4; i++) await page.keyboard.press('ArrowLeft');
    await inten.dispatchEvent('change');
    await sleep(400);
    let me2 = await page.evaluate(() => fetch('/api/me').then((r) => r.json()));
    ok(me2.settings.vibe_intensity === 50, `intensity slider saves (${me2.settings.vibe_intensity}, want 50)`);
    const dur = page.locator('input[aria-label="Vibration duration"]');
    await dur.fill('1500');
    await dur.dispatchEvent('change');
    await sleep(400);
    me2 = await page.evaluate(() => fetch('/api/me').then((r) => r.json()));
    ok(me2.settings.vibe_duration_ms === 1500, `duration slider saves (${me2.settings.vibe_duration_ms})`);
    const ivalText = await page.locator('.slider .val').first().textContent();
    ok(/Medium · 50%/.test(ivalText), `intensity label reads "${ivalText}"`);
    await page.locator('label.switch:has(input[aria-label="Show activity name"])').click();
    await sleep(400);
    me2 = await page.evaluate(() => fetch('/api/me').then((r) => r.json()));
    ok(me2.settings.show_name === false, 'show activity name toggle saves');
    const faceTitle = await page.locator('.face .ft').textContent();
    ok(faceTitle === 'Moment' || faceTitle === 'Appointment' || faceTitle === 'Task', `watch preview hides the name ("${faceTitle}")`);
    await shot('09-settings-name-off');

    // test buzz with nothing set up
    await page.click('text=Send a test buzz');
    await sleep(600);
    const r0 = await page.locator('.results').textContent();
    ok(/Nothing to send to yet/.test(r0), `test buzz with no targets explains itself ("${r0.slice(0, 40)}")`);

    // add a webhook channel
    await page.click('text=+ Webhook');
    await sleep(200);
    await page.screenshot({ path: path.join(SHOTS, '10-webhook-form.png') });
    const form = page.locator('.card .form').last();
    await form.locator('input').nth(0).fill('My hook');
    await form.locator('input').nth(1).fill(hook.url);
    await form.locator('input').nth(2).fill('s3cret-signing-key');
    await form.locator('text=Add').click();
    await sleep(600);
    ok(await page.locator('text=My hook').count() > 0, 'webhook channel added');
    await page.click('text=Send a test buzz');
    await sleep(1200);
    const r1 = await page.locator('.results').textContent();
    ok(/✓ My hook/.test(r1), `test buzz reaches the webhook ("${r1}")`);
    ok(hook.got.length === 1 && hook.got[0].body.event === 'test', `webhook got the test (${hook.got.length})`);
    if (hook.got[0]) {
      const v = hook.got[0].body.vibration;
      ok(v && v.intensity === 50 && v.duration_ms === 1500, `webhook carries the vibration settings (${JSON.stringify(v)})`);
      ok(hook.got[0].body.show_name === false, 'webhook says names are hidden');
      ok(!!hook.got[0].headers['x-routine-signature'], 'webhook is signed');
    }
    await shot('11-settings-channel');
    await page.locator('.card.list', { hasText: 'Other apps' }).screenshot({ path: path.join(SHOTS, '11b-channel-card.png') });

    // pair a watch with a code
    const start = await (await fetch(`${BASE}/api/pair/start`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ platform: 'wearos', name: 'Pixel Watch 3' }) })).json();
    ok(/^[A-Z2-9]{3}-[A-Z2-9]{3}$/.test(start.code), `watch gets a code (${start.code})`);
    await page.locator('input[aria-label="Code shown on the watch"]').fill(start.code.toLowerCase().replace('-', ' '));
    await page.click('.card button:text-is("Pair")');
    await sleep(600);
    const poll = await (await fetch(`${BASE}/api/pair/poll`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ poll: start.poll }) })).json();
    ok(poll.status === 'approved' && !!poll.token, `watch poll gets its token (${poll.status})`);
    ok(await page.locator('text=Pixel Watch 3').count() > 0, 'paired watch shows in the list');
    const sched = await (await fetch(`${BASE}/api/watch/schedule?hours=24`, { headers: { Authorization: `Bearer ${poll.token}` } })).json();
    ok(sched.settings.intensity === 50 && sched.settings.duration_ms === 1500 && sched.blocks.length >= 8, `watch schedule has settings + blocks (${JSON.stringify(sched.settings)} ${sched.blocks.length})`);
    ok(sched.pattern.length > 1 && sched.pattern.reduce((a, b) => a + b, 0) <= 1500, `watch schedule has the pulse pattern (${sched.pattern.length} steps)`);
    ok(sched.blocks.every((b) => ['Appointment', 'Task', 'Moment'].includes(b.title)), 'watch schedule hides names when the toggle is off');
    await shot('12-settings-paired');

    // account: 24 h clock
    await page.click('.seg button:text-is("24 h")');
    await sleep(500);
    me2 = await page.evaluate(() => fetch('/api/me').then((r) => r.json()));
    ok(me2.clock === '24', 'clock can be set to 24 h');

    // scroll to the bottom of settings for a screenshot
    await page.evaluate(() => { const p = document.querySelector('.page'); p.scrollTop = p.scrollHeight; });
    await sleep(200);
    await shot('13-settings-account');

    // back closes settings, stays in the app
    await page.click('.page .icon-btn[aria-label=Back]');
    await sleep(400);
    ok(!(await page.$('.page')), 'Back closes settings');
    ok(!page.url().includes('#'), `address is clean again (${page.url()})`);
    ok(page.url().startsWith(BASE), 'still in the app');
    const hourLabel = await page.locator('.hour span').nth(13).textContent();
    ok(hourLabel === '13:00', `timeline uses 24 h clock now (${hourLabel})`);

    // phone back gesture closes settings
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page');
    await page.goBack();
    await sleep(400);
    ok(!(await page.$('.page')), 'browser back closes settings');
    ok(page.url().startsWith(BASE), 'browser back stays in the app');

    // deep link to settings, then Back button
    await page.goto(`${BASE}/#settings`);
    await page.waitForSelector('.page .card');
    await page.click('.page .icon-btn[aria-label=Back]');
    await sleep(400);
    ok(!(await page.$('.page')) && page.url() === `${BASE}/`, `deep-linked settings closes in place (${page.url()})`);

    // ---- dark mode
    await page.emulateMedia({ colorScheme: 'dark' });
    await page.evaluate(() => window.scrollTo(0, 8 * 60 * 2));
    await sleep(200);
    await shot('14-dark-day');
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await sleep(300);
    await shot('15-dark-settings');
    await page.click('.page .icon-btn[aria-label=Back]');
    await page.emulateMedia({ colorScheme: 'light' });

    // ---- export + sign out + sign in
    const exp = await page.evaluate(() => fetch('/api/export').then((r) => r.json()));
    ok(exp.app === 'routine' && exp.blocks.length >= 9, `export has the routine (${exp.blocks.length})`);
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await page.click('text=Sign out');
    await page.waitForSelector('main.signin');
    ok(await heading() === 'Routine', 'sign out shows sign-in');
    await page.click('text=Create an account');
    await page.waitForSelector('main.signin h1:text-is("Create account")');
    await page.fill('input[name=username]', 'alex');
    await page.fill('input[name=password]', 'someone else entirely');
    await page.click('button[type=submit]');
    await page.waitForFunction(() => document.querySelector('.error').textContent.length > 0);
    const taken = await page.locator('.error').textContent();
    ok(/taken/i.test(taken) && hash() === '#create-account', `a taken username shows an error ("${taken}")`);
    await page.click('text=I already have an account');
    await page.waitForSelector('main.signin h1:text-is("Routine")');
    await page.fill('input[name=username]', 'alex');
    await page.fill('input[name=password]', 'wrong password here');
    await page.click('button[type=submit]');
    await sleep(500);
    const errText = await page.locator('.error').textContent();
    ok(errText.length > 0, `wrong password shows an error ("${errText}")`);
    await page.fill('input[name=password]', 'correct horse battery');
    await page.click('button[type=submit]');
    await page.waitForSelector('#timeline');
    ok((await blocks()).length === exp.blocks.length, 'sign in brings the routine back');

    // ---- a wide (desktop) screen
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.evaluate(() => window.scrollTo(0, 8 * 60 * 2));
    await sleep(300);
    await shot('16-desktop');

    // ---- delete account
    await page.setViewportSize({ width: 412, height: 860 });
    await page.click('.top .icon-btn');
    await page.waitForSelector('.page .card');
    await page.click('text=Delete account');
    await page.waitForSelector('main.signin');
    const gone = await page.evaluate(() => fetch('/api/me').then((r) => r.status));
    ok(gone === 401, 'account deleted');

    // ---- sign-up closed: no link on the front page, and /#create-account shows sign-in
    const closed = await startServer(PORT + 1, { ROUTINE_SIGNUP: 'closed' });
    try {
      await page.goto(closed.base + '/#create-account');
      await page.waitForSelector('main.signin form');
      ok(await heading() === 'Routine' && hash() === '', 'sign-up closed: /#create-account shows sign-in');
      ok(await page.locator('text=Create an account').count() === 0, 'sign-up closed: no Create an account link');
    } finally {
      closed.stop();
    }
  } catch (e) {
    failures++;
    console.log('FAIL  exception:', e.message);
    await shot('99-failure').catch(() => {});
  } finally {
    ok(errors.length === 0, `no page errors${errors.length ? ': ' + errors.join(' | ') : ''}`);
    await browser.close();
    hook.srv.close();
    const log = server.log();
    server.stop();
    if (/panic|level=ERROR/.test(log)) { console.log('server log:\n' + log); failures++; }
    console.log(failures ? `\n${failures} FAILED` : '\nALL PASSED');
    process.exit(failures ? 1 : 0);
  }
})();
