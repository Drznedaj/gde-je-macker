// Story 091: a shared link opens straight on the post. No browser: the flow is tested with fakes.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { createRouteFlow } from '../js/routeflow.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const POST = { id: 'a1', last_seen_point: { lon: 20.46, lat: 44.8 } };

function deferred() {
  let resolve;
  const promise = new Promise((ok) => { resolve = ok; });
  return { promise, resolve };
}

// A fake world: the map is optional and "ready" only when the test says so.
function setup({ post = () => Promise.resolve(POST), map = null } = {}) {
  const log = [];
  const w = { map, ready: false, bounds: false };
  const fakeMap = { getBounds: () => ({ contains: () => w.bounds }), jumpTo: (v) => log.push(['jumpTo', v]) };
  const flow = createRouteFlow({
    postPage: { open: (id) => { log.push(['open', id]); return post(id); }, hide: () => log.push(['hide']) },
    poster: { open: async (id) => { log.push(['poster', id]); }, hide: () => log.push(['poster-hide']) },
    getMap: () => (w.map ? fakeMap : undefined),
    mapReady: () => w.ready,
    onEnter: (id) => log.push(['enter', id]),
    onLeave: () => log.push(['leave']),
    onOpening: () => log.push(['opening']),
    onShown: (p) => log.push(['shown', p.id]),
    bootDone: () => log.push(['boot-done']),
  });
  return { flow, log, w };
}
const names = (log) => log.map((x) => x[0]);

test('the route starts and the post shows with no map at all', async () => {
  const { flow, log } = setup({ map: null });
  await flow.onRoute({ id: 'a1' });
  assert.deepEqual(names(log), ['enter', 'poster-hide', 'open', 'opening', 'boot-done', 'shown']);
});

test('map fails or never loads: the post still shows, nothing is moved', async () => {
  const { flow, log, w } = setup({ map: true }); // a map object exists but never reports "load"
  await flow.onRoute({ id: 'a1' });
  assert.ok(names(log).includes('shown'));
  assert.ok(!names(log).includes('jumpTo'));
  w.ready = false;
  flow.mapLoaded(); // still the same page open: map is not ready, so it waits and does nothing
  assert.ok(!names(log).includes('jumpTo'));
});

test('post slow, map fast: the map waits for the post, then moves to it once', async () => {
  const slow = deferred();
  const { flow, log, w } = setup({ post: () => slow.promise, map: true });
  const run = flow.onRoute({ id: 'a1' });
  w.ready = true;
  flow.mapLoaded(); // the map is ready first
  assert.ok(!names(log).includes('shown'));
  assert.ok(!names(log).includes('jumpTo'));
  slow.resolve(POST);
  await run;
  assert.equal(log.filter((x) => x[0] === 'jumpTo').length, 1);
  assert.deepEqual(log.find((x) => x[0] === 'jumpTo')[1], { center: [20.46, 44.8], zoom: 15 });
});

test('post fast, map slow: the map moves when it is ready, only if the post is still open', async () => {
  const { flow, log, w } = setup({ map: true });
  await flow.onRoute({ id: 'a1' });
  assert.ok(!names(log).includes('jumpTo'));
  w.ready = true;
  flow.mapLoaded();
  assert.equal(log.filter((x) => x[0] === 'jumpTo').length, 1);
});

test('post inside the view: the map is not moved', async () => {
  const { flow, log, w } = setup({ map: true });
  w.ready = true;
  w.bounds = true;
  await flow.onRoute({ id: 'a1' });
  assert.ok(!names(log).includes('jumpTo'));
});

test('post 404: no page content, no tracking, the home is released, map not moved', async () => {
  const { flow, log, w } = setup({ post: () => Promise.resolve(null), map: true });
  w.ready = true;
  await flow.onRoute({ id: 'gone' });
  assert.ok(names(log).includes('boot-done'));
  assert.ok(!names(log).includes('shown'));
  assert.ok(!names(log).includes('jumpTo'));
  assert.equal(flow.isOpen(), true); // the "not available" page is open until the visitor goes back
});

test('leaving the post before the map is ready does not reopen it', async () => {
  const { flow, log, w } = setup({ map: true });
  await flow.onRoute({ id: 'a1' });
  await flow.onRoute(null); // "Nazad"
  assert.equal(flow.isOpen(), false);
  const opens = log.filter((x) => x[0] === 'open').length;
  w.ready = true;
  flow.mapLoaded();
  assert.equal(log.filter((x) => x[0] === 'open').length, opens);
  assert.ok(!names(log).includes('jumpTo'));
  assert.ok(names(log).includes('leave'));
});

test('leaving before a slow post arrives: the late post is not shown or tracked', async () => {
  const slow = deferred();
  const { flow, log } = setup({ post: () => slow.promise });
  const run = flow.onRoute({ id: 'a1' });
  await flow.onRoute(null);
  slow.resolve(POST);
  await run;
  assert.ok(!names(log).includes('shown'));
  assert.ok(!names(log).includes('jumpTo'));
});

test('a path to the home that is not a post page never calls leave', async () => {
  const { flow, log } = setup();
  await flow.onRoute(null);
  assert.ok(!names(log).includes('leave'));
  assert.ok(names(log).includes('boot-done'));
});

test('poster on top of the same post keeps the page', async () => {
  const { flow, log } = setup();
  await flow.onRoute({ id: 'a1' });
  await flow.onRoute({ id: 'a1', poster: true });
  assert.equal(log.filter((x) => x[0] === 'open').length, 1);
  assert.equal(log.filter((x) => x[0] === 'poster').length, 1);
});

// ---- boot.js: decides before the first paint (run in a fake page) ----
function runBoot(hash, search) {
  const classes = new Set();
  let timer = null;
  const ctx = {
    document: { documentElement: { classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c) } }, getElementById: () => null },
    location: { hash, search },
    setTimeout: (f) => { timer = f; return 1; },
  };
  vm.runInNewContext(read('../js/boot.js'), ctx);
  return { classes, timer };
}

test('boot.js marks a post address before the first paint, and only that', () => {
  assert.ok(runBoot('#/p/abc-1', '').classes.has('boot-post'));
  assert.ok(runBoot('#/p/abc-1/plakat', '?utm_source=viber').classes.has('boot-post'));
  assert.ok(runBoot('', '?p=abc-1').classes.has('boot-post'));
  assert.ok(!runBoot('', '').classes.has('boot-post'));
  assert.ok(!runBoot('#manage=xyz', '').classes.has('boot-post'));
  assert.ok(!runBoot('#/p/abc-1', '').classes.has('x'));
  assert.ok(!runBoot('', '?p=bad id').classes.has('boot-post'));
  assert.ok(!runBoot('#/p/', '').classes.has('boot-post'));
});

test('boot.js lets go by itself if the app never starts', () => {
  const r = runBoot('#/p/abc', '');
  assert.ok(r.classes.has('boot-post'));
  r.timer();
  assert.ok(!r.classes.has('boot-post'));
});

// ---- wiring: structure the browser relies on ----
test('index.html: boot.js in the head, the skeleton first in the body, no blocking map scripts, no inline script', () => {
  const html = read('../index.html');
  const head = html.slice(0, html.indexOf('</head>'));
  assert.match(head, /<script src="js\/boot\.js"><\/script>/);
  assert.ok(html.indexOf('id="boot-skel"') > html.indexOf('<body>') && html.indexOf('id="boot-skel"') < html.indexOf('class="skip"'));
  assert.ok(!/<script src="vendor\/(maplibre-gl|pmtiles)\.js"/.test(html));
  assert.ok(!/<script(?![^>]*\bsrc=)[^>]*>(?!\s*<\/script>)[\s\S]*?<\/script>/.test(html.replace(/<script type="application\/ld\+json">[\s\S]*?<\/script>/, '')));
});

test('skeleton and the home hiding exist in the stylesheet; the skeleton is off by default', () => {
  const css = read('../css/style.css');
  assert.match(css, /#boot-skel\{display:none\}/);
  assert.match(css, /html\.boot-post #boot-skel\{display:flex\}/);
  assert.match(css, /html\.boot-post #sheet,html\.boot-post \.actions/);
});

test('main.js: the router starts without waiting for the map; the map code loads in parallel', () => {
  const m = read('../js/main.js');
  assert.match(m, /initRouter\(onRoute\);/);
  assert.ok(!/initMap\(\)\.then\(\(\) => \{[^}]*initRouter/.test(m));
  assert.ok(!/map\.once\('load'/.test(m), 'no more waiting for the map load (or a 3 s timer) before the post');
  assert.match(m, /loadScript\('vendor\/maplibre-gl\.js'\)/);
  assert.match(m, /startEarlyFetch\(\);\s*await initI18n\(\)/, 'the post is asked for before the dictionaries are read');
});

test('the post page paints a skeleton at once and fetches the cities with the post, not after it', () => {
  const p = read('../js/post.js');
  assert.match(p, /page\.append\(skeleton\(/);
  assert.match(p, /Promise\.all\(\[[^\]]*ctx\.find\(id\)[^\]]*loadCities\(\)/);
});

test('location: nothing is asked on a post link; the question waits for the home', () => {
  const l = read('../js/location.js');
  const init = l.slice(l.indexOf('export async function initLocation'));
  const ask = init.indexOf('askDevice()');
  assert.ok(ask > init.indexOf('whenHome('), 'askDevice() is only called inside whenHome()');
  assert.match(l, /gjm:route/);
  assert.match(read('../js/router.js'), /dispatchEvent\(new Event\('gjm:route'\)\)/);
});

test('share card: hidden for JavaScript users only on pages that carry share-open.js, shown again after 2 s', () => {
  const css = read('../css/share.css');
  assert.match(css, /@media \(scripting:enabled\)\{\s*html:has\(script\[src\$="share-open\.js"\]\) body\.share\{visibility:hidden;animation:share-show 0s 2s forwards\}/);
  assert.match(css, /@keyframes share-show\{to\{visibility:visible\}\}/);
});

test('no manage token anywhere in the new files', () => {
  for (const f of ['../js/routeflow.js', '../js/boot.js']) assert.ok(!/token/i.test(read(f)), f);
});
