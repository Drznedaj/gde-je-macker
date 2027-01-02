// Two small fake services for the browser tests (story 092). Both run inside the test runner process and listen
// on 127.0.0.1 only.
//
// Fake AI: stands in for the Anthropic Messages API. It answers approve, hold or reject by a marker in the post
// text ("[[hold]]", "[[reject]]", else approve) and records every request it was sent (GET /__requests).
// Fake push service: stands in for FCM. It accepts any Web Push POST with 201 and records it (GET /__pushes).
import http from 'node:http';

const readBody = (req) => new Promise((ok, bad) => {
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', () => ok(Buffer.concat(chunks)));
  req.on('error', bad);
});

const json = (res, status, body) => {
  res.writeHead(status, { 'content-type': 'application/json' });
  res.end(JSON.stringify(body));
};

const listen = (server) => new Promise((ok, bad) => {
  server.once('error', bad);
  server.listen(0, '127.0.0.1', () => ok(server.address().port));
});

export function verdictFor(text) {
  const s = String(text ?? '').toLowerCase();
  if (s.includes('[[reject]]')) return { verdict: 'reject', reason: 'fake AI: reject marker', categories: ['hate'] };
  if (s.includes('[[hold]]')) return { verdict: 'hold', reason: 'fake AI: hold marker', categories: ['other'] };
  return { verdict: 'approve', reason: 'fake AI: ordinary post', categories: ['none'] };
}

export async function startFakeAI() {
  const requests = [];
  let failStatus = 0;
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://x');
    if (req.method === 'GET' && url.pathname === '/__requests') return json(res, 200, requests);
    // Story 104: POST /__fail?status=402 makes every check answer that status (an account problem); POST /__fail (no status) ends it.
    if (req.method === 'POST' && url.pathname === '/__fail') {
      failStatus = Number(url.searchParams.get('status')) || 0;
      return json(res, 200, { failStatus });
    }
    if (req.method === 'POST' && url.pathname === '/v1/messages') {
      if (failStatus) return json(res, failStatus, { type: 'error', error: { type: 'billing_error', message: 'fake AI: account problem' } });
      let body;
      try { body = JSON.parse((await readBody(req)).toString('utf8')); } catch { return json(res, 400, { error: 'bad json' }); }
      const blocks = body.messages?.[0]?.content ?? [];
      const text = blocks.filter((b) => b.type === 'text').map((b) => b.text).join('\n');
      const m = /<post_data>\n([\s\S]*?)\n<\/post_data>/.exec(text);
      let postData = null;
      try { postData = m ? JSON.parse(m[1]) : null; } catch { /* left null */ }
      requests.push({ at: Date.now(), system: body.system ?? '', postData, photos: blocks.filter((b) => b.type === 'image').length, userText: text });
      const v = verdictFor(`${postData?.name ?? ''} ${postData?.description ?? ''}`);
      return json(res, 200, { id: 'msg_fake', type: 'message', role: 'assistant', stop_reason: 'end_turn', content: [{ type: 'text', text: JSON.stringify(v) }] });
    }
    json(res, 404, { error: 'not found' });
  });
  const port = await listen(server);
  return { port, url: `http://127.0.0.1:${port}`, close: () => new Promise((ok) => { server.closeAllConnections?.(); server.close(ok); }) };
}

export async function startFakePush() {
  const pushes = [];
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://x');
    if (req.method === 'GET' && url.pathname === '/__pushes') return json(res, 200, pushes);
    if (req.method === 'POST') {
      const body = await readBody(req);
      pushes.push({
        at: Date.now(), path: url.pathname, topic: req.headers.topic ?? '', urgency: req.headers.urgency ?? '', ttl: req.headers.ttl ?? '',
        encoding: req.headers['content-encoding'] ?? '', authorization: Boolean(req.headers.authorization), body: body.toString('base64'),
      });
      res.writeHead(201, { location: `http://127.0.0.1/${url.pathname}` });
      return res.end();
    }
    json(res, 404, { error: 'not found' });
  });
  const port = await listen(server);
  return { port, addr: `127.0.0.1:${port}`, url: `http://127.0.0.1:${port}`, close: () => new Promise((ok) => { server.closeAllConnections?.(); server.close(ok); }) };
}
